package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dmtrkzntsv/twillingate/internal/config"
	"github.com/dmtrkzntsv/twillingate/internal/shared/notify"
)

// With NOTIFY_PUBLIC_ONLY on, a NOTIFY_URL on this machine is refused at the
// send, for good, and nothing reaches it; off, it is sent to.
func TestNotifySenderPublicOnly(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	url := "generic+http://" + strings.TrimPrefix(srv.URL, "http://") + "/x"

	s, err := notifySender(config.NotifyConfig{URL: url, PublicOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	err = s.Send(context.Background(), notify.Message{Title: "x"})
	if !errors.Is(err, notify.ErrPermanent) || notify.Classify(err).Category != notify.CategoryBlocked {
		t.Errorf("public only: err = %v, want permanent blocked_destination", err)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("public only: the server got %d requests", n)
	}

	s, err = notifySender(config.NotifyConfig{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Send(context.Background(), notify.Message{Title: "x"}); err != nil {
		t.Errorf("off: err = %v", err)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("off: the server got %d requests, want 1", n)
	}

	if s, err := notifySender(config.NotifyConfig{PublicOnly: true}); s != nil || err != nil {
		t.Errorf("no URL: %v, %v; want no sender", s, err)
	}
	if _, err := notifySender(config.NotifyConfig{URL: "bogus://secret-token@x"}); err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("bad URL: err = %v", err)
	}
}
