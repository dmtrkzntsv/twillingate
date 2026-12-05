package app

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/ai"
	"github.com/dmtrkzntsv/twillingate/internal/store/storetest"
)

// The adapter carries every field both ways through the real store.
func TestAIConnStoreCarriesTheRows(t *testing.T) {
	ctx := context.Background()
	a := aiConnStore{storetest.Open(t, filepath.Join(t.TempDir(), "twillingate.db"))}
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	att := ai.Attempt{State: "s", Verifier: "v", Sub: "alice", Issuer: "https://cloud.example", ClientID: "c",
		ReturnTo: "/", ExpiresAt: now.Add(time.Minute)}
	if err := a.AddAIAttempt(ctx, att, now); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := a.TakeAIAttempt(ctx, "s", "alice", now); err != nil || !ok || got != att {
		t.Fatalf("take: %+v %v %v", got, ok, err)
	}
	conn := ai.Connection{Issuer: "https://cloud.example", Instance: "acme", ClientID: "c", Account: "alice",
		RefreshToken: "rt", ConnectedAt: &now, RefreshedAt: &now}
	if _, ok, err := a.InstallAIConnection(ctx, 0, conn); err != nil || !ok {
		t.Fatalf("install: %v %v", ok, err)
	}
	if ok, err := a.RotateAIRefresh(ctx, 1, "rt2", now); err != nil || !ok {
		t.Fatalf("rotate: %v %v", ok, err)
	}
	if err := a.SetAIError(ctx, 1, "x"); err != nil {
		t.Fatal(err)
	}
	if ok, err := a.BreakAIConnection(ctx, 1, "gone", now); err != nil || !ok {
		t.Fatalf("break: %v %v", ok, err)
	}
	got, err := a.AIConnection(ctx)
	if err != nil || got.Generation != 1 || got.RefreshToken != "rt2" || got.Account != "alice" || got.BrokenAt == nil || got.LastError != "gone" {
		t.Fatalf("connection: %+v %v", got, err)
	}
	prev, err := a.DisconnectAI(ctx, now)
	if err != nil || prev.RefreshToken != "rt2" {
		t.Fatalf("disconnect: %+v %v", prev, err)
	}
	if n, err := a.DeleteExpiredAIAttempts(ctx, now); err != nil || n != 0 {
		t.Fatalf("delete: %d %v", n, err)
	}
}
