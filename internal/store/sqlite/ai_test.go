package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

var aiNow = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)

func aiConn(account, refresh string) store.AIConnection {
	at := aiNow
	return store.AIConnection{Issuer: "https://cloud.example", Instance: "acme", ClientID: "client-1",
		Account: account, RefreshToken: refresh, ConnectedAt: &at, RefreshedAt: &at}
}

func readConn(t *testing.T, db *DB) store.AIConnection {
	t.Helper()
	c, err := db.AIConnection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func install(t *testing.T, db *DB, gen int64, c store.AIConnection) (store.AIConnection, bool) {
	t.Helper()
	prev, ok, err := db.InstallAIConnection(context.Background(), gen, c)
	if err != nil {
		t.Fatal(err)
	}
	return prev, ok
}

func aiNotifications(t *testing.T, db *DB) []store.Notification {
	t.Helper()
	var out []store.Notification
	for _, n := range listNotifications(t, db, store.NotificationFilter{}) {
		if n.Type == store.NotifyAIDisconnected {
			out = append(out, n)
		}
	}
	return out
}

func TestAIConnectionAbsentIsZero(t *testing.T) {
	db := newTestDB(t)
	if c := readConn(t, db); c.Generation != 0 || c.RefreshToken != "" || c.Issuer != "" {
		t.Errorf("no row: %+v, want the zero value", c)
	}
}

func TestInstallAIConnectionIsConditionalOnGeneration(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	prev, ok := install(t, db, 0, aiConn("acct-1", "rt-1"))
	if !ok || prev.RefreshToken != "" {
		t.Fatalf("first install: ok=%v prev=%+v", ok, prev)
	}
	c := readConn(t, db)
	if c.Generation != 1 || c.RefreshToken != "rt-1" || c.Account != "acct-1" || c.Issuer != "https://cloud.example" ||
		c.Instance != "acme" || c.ClientID != "client-1" || c.ConnectedAt == nil || !c.ConnectedAt.Equal(aiNow) {
		t.Fatalf("after install: %+v", c)
	}
	// A second install from the same starting generation lost the race.
	if _, ok := install(t, db, 0, aiConn("acct-2", "rt-2")); ok {
		t.Fatal("install at a moved generation went through")
	}
	if c := readConn(t, db); c.RefreshToken != "rt-1" || c.Generation != 1 {
		t.Fatalf("a lost install changed the row: %+v", c)
	}
	// Broken, then replaced: the new one is not broken and the previous comes back.
	if _, err := db.BreakAIConnection(ctx, 1, "refused", aiNow); err != nil {
		t.Fatal(err)
	}
	prev, ok = install(t, db, 1, aiConn("acct-2", "rt-2"))
	if !ok || prev.RefreshToken != "rt-1" || prev.ClientID != "client-1" || prev.Generation != 1 {
		t.Fatalf("replace: ok=%v prev=%+v", ok, prev)
	}
	if c := readConn(t, db); c.Generation != 2 || c.BrokenAt != nil || c.LastError != "" || c.RefreshToken != "rt-2" {
		t.Fatalf("after replace: %+v", c)
	}
}

func TestRotateAIRefreshIsConditional(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	install(t, db, 0, aiConn("acct", "rt-1"))
	if err := db.SetAIError(ctx, 1, "temporarily unavailable"); err != nil {
		t.Fatal(err)
	}
	later := aiNow.Add(time.Hour)
	if ok, err := db.RotateAIRefresh(ctx, 1, "rt-2", "", later); err != nil || !ok {
		t.Fatalf("rotate: ok=%v err=%v", ok, err)
	}
	c := readConn(t, db)
	if c.RefreshToken != "rt-2" || c.RefreshedAt == nil || !c.RefreshedAt.Equal(later) || c.LastError != "" {
		t.Fatalf("after rotate: %+v", c)
	}
	// A stale generation lands nowhere.
	if ok, _ := db.RotateAIRefresh(ctx, 0, "rt-stale", "", later); ok {
		t.Error("rotate at a stale generation went through")
	}
	// Nor on a broken or a disconnected connection.
	db.BreakAIConnection(ctx, 1, "refused", later)
	if ok, _ := db.RotateAIRefresh(ctx, 1, "rt-3", "", later); ok {
		t.Error("rotate on a broken connection went through")
	}
	if _, err := db.DisconnectAI(ctx); err != nil {
		t.Fatal(err)
	}
	if ok, _ := db.RotateAIRefresh(ctx, 2, "rt-4", "", later); ok {
		t.Error("rotate on a disconnected connection went through")
	}
	if c := readConn(t, db); c.RefreshToken != "" {
		t.Errorf("refresh token after the refused rotations: %q", c.RefreshToken)
	}
}

func TestBreakAIConnectionNotifiesOnceAndOnlyAtItsGeneration(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	install(t, db, 0, aiConn("acct", "rt-1"))
	// A stale generation changes nothing.
	if ok, err := db.BreakAIConnection(ctx, 0, "stale", aiNow); err != nil || ok {
		t.Fatalf("stale break: ok=%v err=%v", ok, err)
	}
	if c := readConn(t, db); c.BrokenAt != nil || c.LastError != "" {
		t.Fatalf("a stale break marked the row: %+v", c)
	}
	if ns := aiNotifications(t, db); len(ns) != 0 {
		t.Fatalf("stale break notified: %v", ns)
	}
	if ok, err := db.BreakAIConnection(ctx, 1, "the grant was revoked", aiNow); err != nil || !ok {
		t.Fatalf("break: ok=%v err=%v", ok, err)
	}
	if ok, err := db.BreakAIConnection(ctx, 1, "again", aiNow.Add(time.Minute)); err != nil || ok {
		t.Fatalf("second break: ok=%v err=%v", ok, err)
	}
	c := readConn(t, db)
	if c.BrokenAt == nil || !c.BrokenAt.Equal(aiNow) || c.LastError != "the grant was revoked" {
		t.Fatalf("after break: %+v", c)
	}
	ns := aiNotifications(t, db)
	if len(ns) != 1 || ns[0].ProjectID != 0 || ns[0].Fields["reason"] != "the grant was revoked" || !ns[0].CreatedAt.Equal(aiNow) {
		t.Fatalf("notifications: %+v, want one with the reason", ns)
	}
	// A reconnect then a break again notifies again.
	install(t, db, 1, aiConn("acct", "rt-2"))
	if ok, _ := db.BreakAIConnection(ctx, 2, "expired", aiNow); !ok {
		t.Fatal("break after a reconnect did not transition")
	}
	if ns := aiNotifications(t, db); len(ns) != 2 {
		t.Fatalf("notifications after a second break: %d, want 2", len(ns))
	}
	// Nothing to break when never connected.
	db2 := newTestDB(t)
	if ok, err := db2.BreakAIConnection(ctx, 0, "x", aiNow); err != nil || ok {
		t.Fatalf("break with no row: ok=%v err=%v", ok, err)
	}
}

func TestSetAIErrorOnlyAtItsGeneration(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	install(t, db, 0, aiConn("acct", "rt-1"))
	if err := db.SetAIError(ctx, 0, "stale"); err != nil {
		t.Fatal(err)
	}
	if c := readConn(t, db); c.LastError != "" {
		t.Fatalf("stale error recorded: %q", c.LastError)
	}
	if err := db.SetAIError(ctx, 1, "HTTP 503"); err != nil {
		t.Fatal(err)
	}
	if c := readConn(t, db); c.LastError != "HTTP 503" || c.BrokenAt != nil {
		t.Fatalf("error: %+v", c)
	}
	// A broken connection keeps the reason it broke.
	db.BreakAIConnection(ctx, 1, "revoked", aiNow)
	if err := db.SetAIError(ctx, 1, "HTTP 502"); err != nil {
		t.Fatal(err)
	}
	if c := readConn(t, db); c.LastError != "revoked" {
		t.Fatalf("a broken connection's reason was overwritten: %q", c.LastError)
	}
}

func TestDisconnectAIClearsAndBumps(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	// Disconnecting a never-connected instance makes the row.
	prev, err := db.DisconnectAI(ctx)
	if err != nil || prev.RefreshToken != "" {
		t.Fatalf("first disconnect: prev=%+v err=%v", prev, err)
	}
	if c := readConn(t, db); c.Generation != 1 {
		t.Fatalf("generation after the first disconnect: %d", c.Generation)
	}
	install(t, db, 1, aiConn("acct", "rt-1"))
	db.SetAIError(ctx, 2, "boom")
	db.AddAIAttempt(ctx, store.AIAttempt{State: "s1", Verifier: "v", Sub: "acct", Issuer: "i", ClientID: "c",
		Generation: 2, ReturnTo: "/", ExpiresAt: aiNow.Add(time.Minute)}, aiNow)
	prev, err = db.DisconnectAI(ctx)
	if err != nil || prev.RefreshToken != "rt-1" || prev.ClientID != "client-1" || prev.Issuer != "https://cloud.example" {
		t.Fatalf("disconnect: prev=%+v err=%v", prev, err)
	}
	c := readConn(t, db)
	if c.Generation != 3 || c.RefreshToken != "" || c.Account != "" || c.ConnectedAt != nil || c.BrokenAt != nil || c.LastError != "" {
		t.Fatalf("after disconnect: %+v", c)
	}
	if _, ok, _ := db.TakeAIAttempt(ctx, "s1", "acct", aiNow); ok {
		t.Error("an attempt survived the disconnect")
	}
}

func TestTakeAIAttemptIsSingleUseForItsCallerUntilExpiry(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	a := store.AIAttempt{State: "s1", Verifier: "verifier", Sub: "alice", Issuer: "https://cloud.example",
		ClientID: "client-1", Generation: 4, ReturnTo: "/projects/1/settings", ExpiresAt: aiNow.Add(10 * time.Minute)}
	if err := db.AddAIAttempt(ctx, a, aiNow); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := db.TakeAIAttempt(ctx, "s1", "mallory", aiNow); err != nil || ok {
		t.Fatalf("another caller took it: ok=%v err=%v", ok, err)
	}
	got, ok, err := db.TakeAIAttempt(ctx, "s1", "alice", aiNow)
	if err != nil || !ok || got != a {
		t.Fatalf("take: %+v ok=%v err=%v, want %+v", got, ok, err, a)
	}
	if _, ok, _ := db.TakeAIAttempt(ctx, "s1", "alice", aiNow); ok {
		t.Error("an attempt was taken twice")
	}
	if _, ok, _ := db.TakeAIAttempt(ctx, "unknown", "alice", aiNow); ok {
		t.Error("an unknown state was taken")
	}
	// Expired: not taken, and the next add or the daily pass deletes it.
	b := a
	b.State, b.ExpiresAt = "s2", aiNow.Add(time.Minute)
	db.AddAIAttempt(ctx, b, aiNow)
	if _, ok, _ := db.TakeAIAttempt(ctx, "s2", "alice", aiNow.Add(time.Minute)); ok {
		t.Error("an attempt was taken at its expiry")
	}
	c := a
	c.State, c.ExpiresAt = "s3", aiNow.Add(time.Minute)
	db.AddAIAttempt(ctx, c, aiNow)
	if n, err := db.DeleteExpiredAIAttempts(ctx, aiNow.Add(2*time.Minute)); err != nil || n != 2 {
		t.Fatalf("delete expired: %d, %v; want 2", n, err)
	}
	d := a
	d.State = "s4"
	db.AddAIAttempt(ctx, d, aiNow)
	db.AddAIAttempt(ctx, store.AIAttempt{State: "s5", Sub: "alice", ExpiresAt: aiNow.Add(time.Hour)}, aiNow.Add(10*time.Minute))
	if _, ok, _ := db.TakeAIAttempt(ctx, "s4", "alice", aiNow); ok {
		t.Error("an add did not delete the attempts expired at its time")
	}
}

// Every write reports a failing database rather than claiming success.
func TestAIConnectionErrors(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	install(t, db, 0, aiConn("acct", "rt"))
	// A time that does not read.
	if _, err := db.db.Exec(`UPDATE ai_connection SET broken_at='yesterday'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AIConnection(ctx); err == nil {
		t.Error("an unreadable time read")
	}
	if _, _, err := db.InstallAIConnection(ctx, 1, aiConn("a", "b")); err == nil {
		t.Error("install over an unreadable row succeeded")
	}
	if _, err := db.DisconnectAI(ctx); err == nil {
		t.Error("disconnect of an unreadable row succeeded")
	}
	db.db.Exec(`INSERT INTO ai_connect_attempts VALUES ('s', 'v', 'u', 'i', 'c', 1, '/', 'soon')`)
	if _, _, err := db.TakeAIAttempt(ctx, "s", "u", aiNow); err == nil {
		t.Error("an attempt with an unreadable expiry was taken")
	}
	db.db.Close()
	if err := db.AddAIAttempt(ctx, store.AIAttempt{State: "x"}, aiNow); err == nil {
		t.Error("add on a closed database")
	}
	if _, _, err := db.TakeAIAttempt(ctx, "x", "u", aiNow); err == nil {
		t.Error("take on a closed database")
	}
	if _, err := db.DeleteExpiredAIAttempts(ctx, aiNow); err == nil {
		t.Error("delete on a closed database")
	}
	if _, err := db.RotateAIRefresh(ctx, 1, "r", "", aiNow); err == nil {
		t.Error("rotate on a closed database")
	}
	if _, err := db.BreakAIConnection(ctx, 1, "r", aiNow); err == nil {
		t.Error("break on a closed database")
	}
	if _, err := db.DisconnectAI(ctx); err == nil {
		t.Error("disconnect on a closed database")
	}
}

// The grant id (the access token's grant claim) is stored by an install
// and kept or replaced by a rotation: an empty one keeps it.
func TestAIGrantIDIsStored(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	c := aiConn("acct", "rt-1")
	c.GrantID = "grant-1"
	install(t, db, 0, c)
	if got := readConn(t, db); got.GrantID != "grant-1" {
		t.Fatalf("after install: %+v", got)
	}
	if ok, err := db.RotateAIRefresh(ctx, 1, "rt-2", "", aiNow); err != nil || !ok {
		t.Fatalf("rotate: %v %v", ok, err)
	}
	if got := readConn(t, db); got.GrantID != "grant-1" || got.RefreshToken != "rt-2" {
		t.Fatalf("a rotation with no grant: %+v", got)
	}
	if ok, err := db.RotateAIRefresh(ctx, 1, "rt-3", "grant-2", aiNow); err != nil || !ok {
		t.Fatalf("rotate: %v %v", ok, err)
	}
	if got := readConn(t, db); got.GrantID != "grant-2" {
		t.Fatalf("a rotation with a grant: %+v", got)
	}
}

// The redeem lease: one holder at a time until it expires, written even
// when there is no row yet (which still reads as not connected, at
// generation 0), released only by its own holder.
func TestLeaseAIRedeem(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	until := aiNow.Add(30 * time.Second)
	if ok, err := db.LeaseAIRedeem(ctx, aiNow, until); err != nil || !ok {
		t.Fatalf("first lease: %v %v", ok, err)
	}
	if c := readConn(t, db); c.Generation != 0 || c.RefreshToken != "" || c.Account != "" {
		t.Fatalf("a lease alone: %+v, want not connected at generation 0", c)
	}
	if ok, err := db.LeaseAIRedeem(ctx, aiNow.Add(time.Second), aiNow.Add(31*time.Second)); err != nil || ok {
		t.Fatalf("a lease while held: %v %v", ok, err)
	}
	// Another holder's release leaves it held.
	if err := db.ReleaseAIRedeem(ctx, aiNow.Add(31*time.Second)); err != nil {
		t.Fatal(err)
	}
	if ok, _ := db.LeaseAIRedeem(ctx, aiNow.Add(2*time.Second), aiNow.Add(32*time.Second)); ok {
		t.Fatal("another holder's release freed the lease")
	}
	// The first install at generation 0 still lands on the lease's row.
	c := aiConn("acct", "rt-1")
	c.GrantID = "grant-1"
	if _, ok := install(t, db, 0, c); !ok {
		t.Fatal("install over a lease-only row lost")
	}
	if err := db.ReleaseAIRedeem(ctx, until); err != nil {
		t.Fatal(err)
	}
	if ok, err := db.LeaseAIRedeem(ctx, aiNow.Add(3*time.Second), aiNow.Add(33*time.Second)); err != nil || !ok {
		t.Fatalf("a lease after its release: %v %v", ok, err)
	}
	// An expired lease is taken over; the connection is untouched by leases.
	if ok, err := db.LeaseAIRedeem(ctx, aiNow.Add(34*time.Second), aiNow.Add(64*time.Second)); err != nil || !ok {
		t.Fatalf("a lease after the last expired: %v %v", ok, err)
	}
	if got := readConn(t, db); got.Generation != 1 || got.RefreshToken != "rt-1" || got.GrantID != "grant-1" {
		t.Fatalf("the connection after leases: %+v", got)
	}
	db.db.Close()
	if _, err := db.LeaseAIRedeem(ctx, aiNow, until); err == nil {
		t.Error("lease on a closed database")
	}
	if err := db.ReleaseAIRedeem(ctx, until); err == nil {
		t.Error("release on a closed database")
	}
}
