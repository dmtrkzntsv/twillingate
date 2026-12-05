package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/ai"
	"github.com/dmtrkzntsv/twillingate/internal/api"
	"github.com/dmtrkzntsv/twillingate/internal/store/storetest"
)

// The adapter carries every field both ways through the real store.
func TestAIConnStoreCarriesTheRows(t *testing.T) {
	ctx := context.Background()
	a := aiConnStore{storetest.Open(t, filepath.Join(t.TempDir(), "twillingate.db"))}
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	until := now.Add(30 * time.Second)
	if ok, err := a.LeaseAIRedeem(ctx, now, until); err != nil || !ok {
		t.Fatalf("lease: %v %v", ok, err)
	}
	if ok, err := a.LeaseAIRedeem(ctx, now, until); err != nil || ok {
		t.Fatalf("a second lease: %v %v", ok, err)
	}
	if err := a.ReleaseAIRedeem(ctx, until); err != nil {
		t.Fatal(err)
	}
	conn := ai.Connection{Issuer: "https://cloud.example", Instance: "acme", ClientID: "c", Account: "alice",
		RefreshToken: "rt", GrantID: "g1", ConnectedAt: &now, RefreshedAt: &now}
	if _, ok, err := a.InstallAIConnection(ctx, 0, conn); err != nil || !ok {
		t.Fatalf("install: %v %v", ok, err)
	}
	if ok, err := a.RotateAIRefresh(ctx, 1, "rt2", "g2", now); err != nil || !ok {
		t.Fatalf("rotate: %v %v", ok, err)
	}
	if err := a.SetAIError(ctx, 1, "x"); err != nil {
		t.Fatal(err)
	}
	if ok, err := a.BreakAIConnection(ctx, 1, "gone", now); err != nil || !ok {
		t.Fatalf("break: %v %v", ok, err)
	}
	got, err := a.AIConnection(ctx)
	if err != nil || got.Generation != 1 || got.RefreshToken != "rt2" || got.GrantID != "g2" || got.Account != "alice" || got.BrokenAt == nil || got.LastError != "gone" {
		t.Fatalf("connection: %+v %v", got, err)
	}
}

type fakeCloudStatus struct{ s ai.CloudStatus }

func (f fakeCloudStatus) Status(context.Context) (ai.CloudStatus, error) { return f.s, nil }

type fakeCheckerErrors struct {
	err string
	at  time.Time
}

func (f *fakeCheckerErrors) LastError() string { return f.err }
func (f *fakeCheckerErrors) ClearLastErrorBefore(t time.Time) {
	if f.at.Before(t) {
		f.err = ""
	}
}

// The checker's last error shows while the connection has not been
// installed or refreshed since; a repair after it clears it, so the
// console does not report a stale 401 once the grant is back. The
// connection's own error comes first.
func TestAIStatusClearsAStaleCheckerError(t *testing.T) {
	ctx := context.Background()
	failed := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	before, after := failed.Add(-time.Minute), failed.Add(time.Minute)
	ck := &fakeCheckerErrors{err: "ai: HTTP 401 (invalid_token)", at: failed}

	s, err := aiStatusOf(ctx, api.AIStatus{}, fakeCloudStatus{ai.CloudStatus{Connected: true, RefreshedAt: &before}}, ck)
	if err != nil || s.LastError != ck.err || !s.Connected {
		t.Fatalf("before a repair: %+v %v", s, err)
	}
	s, err = aiStatusOf(ctx, api.AIStatus{}, fakeCloudStatus{ai.CloudStatus{LastError: "broken"}}, ck)
	if err != nil || s.LastError != "broken" {
		t.Fatalf("broken: %+v %v", s, err)
	}
	s, err = aiStatusOf(ctx, api.AIStatus{}, fakeCloudStatus{ai.CloudStatus{Connected: true, RefreshedAt: &after}}, ck)
	if err != nil || s.LastError != "" || ck.err != "" {
		t.Fatalf("after a repair: %+v %v (checker %q)", s, err, ck.err)
	}
	// Without the cloud (OpenRouter) the checker's error shows as it is.
	ck.err = "ai: HTTP 429"
	if s, _ := aiStatusOf(ctx, api.AIStatus{}, nil, ck); s.LastError != ck.err {
		t.Fatalf("no cloud: %+v", s)
	}
}
