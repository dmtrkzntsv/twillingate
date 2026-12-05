package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/config/configtest"
	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// With AI_DSN set and SPAM_FILTER=on, a form submission is held, checked
// by the model in the background and settled: spam to the spam view, a
// genuine one released. With SPAM_FILTER off nothing is held or sent.
func TestServeChecksFormSubmissionsForSpam(t *testing.T) {
	t.Run("on", func(t *testing.T) { serveSpamCheck(t, "on") })
	t.Run("off", func(t *testing.T) { serveSpamCheck(t, "") })
}

func serveSpamCheck(t *testing.T, spamFilter string) {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		p := "0.05"
		if strings.Contains(string(body), "CHEAP PILLS") {
			p = "0.97"
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"model":"m","choices":[{"message":{"content":"{\"spam_probability\":`+p+`}"}}]}`)
	}))
	defer model.Close()

	dbPath := filepath.Join(t.TempDir(), "spam.db")
	addr := freePort(t)
	testConfig(t, addr, dbPath) // seeds the project and its key
	cfg := configtest.Load(t, map[string]string{
		"INGEST_ADDR":  addr,
		"DATABASE_DSN": "sqlite://" + dbPath,
		"AI_DSN":       "openrouter://k@" + strings.TrimPrefix(model.URL, "http://") + "?model=m",
		"SPAM_FILTER":  spamFilter,
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, cfg, slog.New(slog.DiscardHandler), true, false) }()
	base := "http://" + addr
	waitHealthy(t, base)

	submit := func(message string) string {
		t.Helper()
		req, _ := http.NewRequest("POST", base+"/ingest/forms/contact",
			strings.NewReader(`{"key":"ak_test","fields":{"email":"a@b.c","message":"`+message+`"}}`))
		req.Header.Set("Origin", "https://app.com")
		req.Header.Set("User-Agent", chromeUA)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct{ ID string }
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusCreated {
			t.Fatalf("submit: %d %v", resp.StatusCode, err)
		}
		return out.ID
	}
	spam, genuine := submit("CHEAP PILLS here"), submit("Do you ship to Norway?")

	st, err := store.Open("sqlite://" + dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	settled := func(id string) store.SpamInfo {
		t.Helper()
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			s, err := st.GetSubmission(context.Background(), 1, "contact", id)
			if err != nil {
				t.Fatal(err)
			}
			if s.Spam.Check != "pending" {
				return s.Spam
			}
		}
		t.Fatalf("submission %s still pending", id)
		return store.SpamInfo{}
	}
	if spamFilter == "" {
		for _, id := range []string{spam, genuine} {
			if s := settled(id); s.At != nil || s.Check != "" {
				t.Errorf("submission with SPAM_FILTER off = %+v, want never held", s)
			}
		}
		if n := calls.Load(); n != 0 {
			t.Errorf("%d model calls with SPAM_FILTER off, want none", n)
		}
	} else {
		if s := settled(spam); s.At == nil || s.By != "ai" || s.Check != "done" {
			t.Errorf("spam submission = %+v, want marked by ai", s)
		}
		if s := settled(genuine); s.At != nil || s.Check != "done" {
			t.Errorf("genuine submission = %+v, want released, done", s)
		}
		if n := calls.Load(); n != 2 {
			t.Errorf("%d model calls, want 2", n)
		}
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not shut down")
	}
}
