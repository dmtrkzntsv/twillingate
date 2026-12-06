package ai

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// handoff redeems a fresh code for sub, as the console's sign-in posts it.
func handoff(t *testing.T, cs *CloudSource, f *fakeIssuer, sub, liveGrant string) (bool, error) {
	t.Helper()
	return cs.Handoff(context.Background(), sub, f.handoff(sub), liveGrant)
}

// A handoff is redeemed (exactly grant_type, code and resource), its
// access token checked, and the grant installed with the client the
// answer names; the access token is kept for use.
func TestHandoffRedeemsAndInstalls(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	installed, err := handoff(t, cs, f, "alice", "")
	if err != nil || !installed {
		t.Fatalf("handoff = %v, %v", installed, err)
	}
	c := st.get()
	ids := f.grantIDs()
	if c.Generation != 1 || c.Issuer != f.URL || c.Instance != testInstance || c.ClientID != fakeAIClient ||
		c.Account != "alice" || c.RefreshToken == "" || len(ids) != 1 || c.GrantID != ids[0] || c.RefreshedAt == nil {
		t.Fatalf("connection: %+v (grants %v)", c, ids)
	}
	if st.lease() != (time.Time{}) {
		t.Error("the redeem lease was not released")
	}
	n := f.tokenRequests.Load()
	if tok, err := cs.Token(context.Background()); err != nil || tok == "" || f.tokenRequests.Load() != n {
		t.Fatalf("the redeemed access token was not kept: %q %v", tok, err)
	}
	if s, err := cs.Status(context.Background()); err != nil || !s.Connected || s.Account != "alice" {
		t.Fatalf("status: %+v %v", s, err)
	}
	// The refreshed token's grant keeps the stored id.
	cs.drop()
	st.mu.Lock()
	st.conn.GrantID = ""
	st.mu.Unlock()
	if _, err := cs.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := st.get().GrantID; got != ids[0] {
		t.Fatalf("grant id after a refresh = %q, want %q", got, ids[0])
	}
}

// The handoff is declined only when the connection is usable and holds
// the grant the cloud says is live; otherwise (another live grant, none,
// broken) it is redeemed and replaces the connection.
func TestHandoffDeclinesOnlyTheLiveGrant(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if _, err := handoff(t, cs, f, "alice", ""); err != nil {
		t.Fatal(err)
	}
	live := st.get().GrantID
	n := f.tokenRequests.Load()
	if installed, err := handoff(t, cs, f, "alice", live); err != nil || installed || f.tokenRequests.Load() != n {
		t.Fatalf("handoff with the live grant = %v, %v (requests %d → %d), want declined", installed, err, n, f.tokenRequests.Load())
	}
	// The cloud's live grant is another one (replaced elsewhere): redeem.
	if installed, err := handoff(t, cs, f, "alice", "grant-elsewhere"); err != nil || !installed {
		t.Fatalf("handoff with another live grant = %v, %v", installed, err)
	}
	if c := st.get(); c.Generation != 2 || c.GrantID == live {
		t.Fatalf("connection: %+v", c)
	}
	if l := f.live(); len(l) != 2 || l[0] || !l[1] {
		t.Fatalf("grants live: %v, want the cloud to have revoked the first", l)
	}
	// None live at the cloud (revoked): redeem.
	if installed, err := handoff(t, cs, f, "alice", ""); err != nil || !installed {
		t.Fatalf("handoff with no live grant = %v, %v", installed, err)
	}
	// Broken, even with the same grant id: redeem.
	live = st.get().GrantID
	now := time.Now()
	st.mu.Lock()
	st.conn.BrokenAt = &now
	st.mu.Unlock()
	if installed, err := handoff(t, cs, f, "alice", live); err != nil || !installed {
		t.Fatalf("handoff over a broken connection = %v, %v", installed, err)
	}
	if c := st.get(); c.BrokenAt != nil || c.Generation != 4 {
		t.Fatalf("connection: %+v", c)
	}
	// A usable connection with no grant id recorded never declines an
	// empty live grant.
	st.mu.Lock()
	st.conn.GrantID = ""
	st.mu.Unlock()
	if installed, err := handoff(t, cs, f, "alice", ""); err != nil || !installed {
		t.Fatalf("handoff with no grant id on either side = %v, %v", installed, err)
	}
}

// The caller must be an account, and the access token must be its: a
// token for another account is refused and its new grant revoked.
func TestHandoffRefusesAnotherAccount(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if _, err := cs.Handoff(context.Background(), "", f.handoff("alice"), ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no caller: err = %v, want ErrInvalid", err)
	}
	if _, err := cs.Handoff(context.Background(), "alice", "", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no code: err = %v, want ErrInvalid", err)
	}
	if f.tokenRequests.Load() != 0 {
		t.Fatal("a refused handoff was redeemed")
	}
	if _, err := cs.Handoff(context.Background(), "bob", f.handoff("alice"), ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("alice's code by bob: err = %v, want ErrInvalid", err)
	}
	if l := f.live(); len(l) != 1 || l[0] {
		t.Fatalf("grants live: %v, want the refused one revoked", l)
	}
	if c := st.get(); c.RefreshToken != "" {
		t.Fatalf("installed: %+v", c)
	}
	if st.lease() != (time.Time{}) {
		t.Error("the redeem lease was not released")
	}
}

// The access token's checks: any failure refuses the grant and revokes it.
func TestHandoffChecksTheToken(t *testing.T) {
	for name, edit := range map[string]func(jwt.MapClaims){
		"aud":      func(c jwt.MapClaims) { c["aud"] = []string{testOrigin} },
		"scope":    func(c jwt.MapClaims) { c["scope"] = "mcp" },
		"instance": func(c jwt.MapClaims) { c["instance"] = "other" },
		"iss":      func(c jwt.MapClaims) { c["iss"] = "https://evil.example" },
		"grant":    func(c jwt.MapClaims) { delete(c, "grant") },
		"expired":  func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-10 * time.Minute).Unix() },
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeIssuer(t)
			st := newMemStore()
			cs, _ := newCloud(t, f, st)
			f.setClaims(edit)
			if _, err := handoff(t, cs, f, "alice", ""); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
			if l := f.live(); len(l) != 1 || l[0] {
				t.Errorf("grants live: %v, want the refused one revoked", l)
			}
			if c := st.get(); c.RefreshToken != "" {
				t.Errorf("installed: %+v", c)
			}
		})
	}
	t.Run("no client_id", func(t *testing.T) {
		f := newFakeIssuer(t)
		st := newMemStore()
		cs, _ := newCloud(t, f, st)
		f.mu.Lock()
		f.noClientID = true
		f.mu.Unlock()
		if _, err := handoff(t, cs, f, "alice", ""); !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v, want ErrInvalid", err)
		}
		if c := st.get(); c.RefreshToken != "" {
			t.Errorf("installed: %+v", c)
		}
	})
	t.Run("unknown code", func(t *testing.T) {
		f := newFakeIssuer(t)
		cs, _ := newCloud(t, f, newMemStore())
		if _, err := cs.Handoff(context.Background(), "alice", "never-minted", ""); !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v, want ErrInvalid", err)
		}
	})
}

// A cloud that cannot answer now is a temporary refusal, and not
// remembered: the console's retry of the same code redeems it.
func TestHandoffWhenTheCloudIsDown(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	code := f.handoff("alice")
	f.setOverride(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	if _, err := cs.Handoff(context.Background(), "alice", code, ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	f.setOverride(nil)
	if installed, err := cs.Handoff(context.Background(), "alice", code, ""); err != nil || !installed {
		t.Fatalf("the retry = %v, %v", installed, err)
	}
	// Signing keys that cannot be read verify nothing. The code is spent by
	// then, so this is final: the owner's next sign-in tries again; the
	// unchecked grant is revoked.
	f.setOverride(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/jwks.json" {
			w.WriteHeader(500)
			return
		}
		f.mux.ServeHTTP(w, r)
	}))
	cs2, _ := newCloud(t, f, newMemStore())
	if _, err := handoff(t, cs2, f, "alice", ""); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "next sign-in") {
		t.Fatalf("unreadable JWKS: err = %v, want ErrInvalid saying the next sign-in retries", err)
	}
	if l := f.live(); l[len(l)-1] {
		t.Fatal("the unchecked grant is live")
	}
}

// Once the code is redeemed, the token's check (a JWKS fetch) and the
// install have a budget of their own: a cloud slow to answer the
// redemption cannot make the grant just redeemed fail for want of time.
func TestSlowHandoffStillInstalls(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	cs.callTimeout = 150 * time.Millisecond
	f.setHook(func(string) { time.Sleep(100 * time.Millisecond) })
	f.setOverride(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/jwks.json" {
			time.Sleep(100 * time.Millisecond)
		}
		f.mux.ServeHTTP(w, r)
	}))
	st.beforeInstall = func() { time.Sleep(100 * time.Millisecond) }
	installed, err := handoff(t, cs, f, "alice", "")
	if err != nil || !installed {
		t.Fatalf("a slow handoff = %v, %v", installed, err)
	}
	if c := st.get(); c.RefreshToken == "" || c.Account != "alice" {
		t.Fatalf("connection: %+v", c)
	}
	if l := f.live(); len(l) != 1 || !l[0] {
		t.Fatalf("grants live: %v, want the redeemed one live", l)
	}
}

// One code is redeemed once by this process: a second post of it, during
// or after the first, answers as the first did; another account's post
// of it is refused.
func TestHandoffSameCodeRedeemsOnce(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	code := f.handoff("alice")
	entered, release := make(chan struct{}), make(chan struct{})
	f.setHook(func(string) {
		f.setHook(nil)
		close(entered)
		<-release
	})
	var wg sync.WaitGroup
	results := make([]error, 2)
	installs := make([]bool, 2)
	wg.Add(1)
	go func() { defer wg.Done(); installs[0], results[0] = cs.Handoff(context.Background(), "alice", code, "") }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the first post never reached the cloud")
	}
	wg.Add(1)
	go func() { defer wg.Done(); installs[1], results[1] = cs.Handoff(context.Background(), "alice", code, "") }()
	time.Sleep(50 * time.Millisecond) // the second joins the first
	close(release)
	wg.Wait()
	for i := range results {
		if results[i] != nil || !installs[i] {
			t.Fatalf("post %d = %v, %v", i, installs[i], results[i])
		}
	}
	if n := f.tokenRequests.Load(); n != 1 {
		t.Fatalf("%d token requests, want one", n)
	}
	if installed, err := cs.Handoff(context.Background(), "alice", code, ""); err != nil || !installed || f.tokenRequests.Load() != 1 {
		t.Fatalf("a later post = %v, %v", installed, err)
	}
	if _, err := cs.Handoff(context.Background(), "bob", code, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bob posting alice's code: err = %v, want ErrInvalid", err)
	}
	if c := st.get(); c.Generation != 1 || c.Account != "alice" {
		t.Fatalf("connection: %+v", c)
	}
	// A refusal is remembered too: the same unknown code is not sent again.
	if _, err := cs.Handoff(context.Background(), "alice", "never-minted", ""); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	n := f.tokenRequests.Load()
	if _, err := cs.Handoff(context.Background(), "alice", "never-minted", ""); !errors.Is(err, ErrInvalid) || f.tokenRequests.Load() != n {
		t.Fatalf("a refused code was sent again: %v", err)
	}
}

// A second handoff while one is being redeemed (here or in another
// process) is a conflict, sent nowhere.
func TestHandoffWhileTheLeaseIsHeldIsAConflict(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, clk := newCloud(t, f, st)
	seconds := make(chan error, 1)
	f.setHook(func(string) {
		f.setHook(nil)
		_, err := cs.Handoff(context.Background(), "alice", f.handoff("alice"), "")
		seconds <- err
	})
	if installed, err := handoff(t, cs, f, "alice", ""); err != nil || !installed {
		t.Fatalf("the first = %v, %v", installed, err)
	}
	if second := <-seconds; !errors.Is(second, ErrConflict) {
		t.Fatalf("the second: err = %v, want ErrConflict", second)
	}
	if n := f.tokenRequests.Load(); n != 1 {
		t.Fatalf("%d token requests, want the first alone", n)
	}
	// Another process's lease.
	if ok, _ := st.LeaseAIRedeem(context.Background(), clk.now(), clk.now().Add(30*time.Second)); !ok {
		t.Fatal("lease")
	}
	if _, err := handoff(t, cs, f, "alice", ""); !errors.Is(err, ErrConflict) || f.tokenRequests.Load() != 1 {
		t.Fatalf("under another's lease: err = %v", err)
	}
	// It expires.
	clk.add(31 * time.Second)
	if installed, err := handoff(t, cs, f, "alice", ""); err != nil || !installed {
		t.Fatalf("after the lease expired = %v, %v", installed, err)
	}
}

// An install that loses to another (the generation moved meanwhile) is a
// conflict, and its grant is left to the cloud: no revoke is sent.
func TestHandoffLostRaceIsAConflict(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	f.setHook(func(string) {
		f.setHook(nil)
		if _, ok, _ := st.InstallAIConnection(context.Background(), 0, Connection{Issuer: f.URL, Instance: testInstance,
			ClientID: fakeAIClient, Account: "carol", RefreshToken: "rt-carol", GrantID: "grant-carol"}); !ok {
			t.Error("install")
		}
	})
	if _, err := handoff(t, cs, f, "alice", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("err = %v, want ErrConflict", err)
	}
	if c := st.get(); c.Account != "carol" || c.Generation != 1 {
		t.Fatalf("connection: %+v", c)
	}
	if n := f.revokes.Load(); n != 0 {
		t.Fatalf("%d revokes after a lost race, want none", n)
	}
	if st.lease() != (time.Time{}) {
		t.Error("the redeem lease was not released")
	}
}

// Another process installed the live grant while this one waited for the
// lease: re-read under the lease, it is declined, and nothing is sent.
func TestHandoffDeclinesWhatAnotherInstalledMeanwhile(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if _, err := handoff(t, cs, f, "alice", ""); err != nil {
		t.Fatal(err)
	}
	live := st.get().GrantID
	// A connection holding another grant at the first read, replaced by
	// the live one just before the lease is taken.
	st.mu.Lock()
	st.conn.GrantID = "grant-old"
	st.beforeLease = func() {
		st.conn.GrantID = live
	}
	st.mu.Unlock()
	n := f.tokenRequests.Load()
	if installed, err := handoff(t, cs, f, "alice", live); err != nil || installed || f.tokenRequests.Load() != n {
		t.Fatalf("handoff = %v, %v (requests %d → %d), want declined", installed, err, n, f.tokenRequests.Load())
	}
	if st.lease() != (time.Time{}) {
		t.Error("the redeem lease was not released")
	}
}

// A 409 for a held lease is not remembered: the same code is redeemed once
// the lease is free.
func TestHandoffRetriesACodeOnceTheLeaseFrees(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, clk := newCloud(t, f, st)
	if ok, _ := st.LeaseAIRedeem(context.Background(), clk.now(), clk.now().Add(30*time.Second)); !ok {
		t.Fatal("lease")
	}
	code := f.handoff("alice")
	if _, err := cs.Handoff(context.Background(), "alice", code, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("under the lease: err = %v, want ErrConflict", err)
	}
	clk.add(31 * time.Second)
	if installed, err := cs.Handoff(context.Background(), "alice", code, ""); err != nil || !installed {
		t.Fatalf("the same code once the lease freed = %v, %v", installed, err)
	}
}
