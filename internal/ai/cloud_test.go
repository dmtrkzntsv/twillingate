package ai

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/config"
	"github.com/golang-jwt/jwt/v5"
)

// ---- a fake cloud issuer and proxy, as strict as twillingate-cloud's ----

type fakeGrant struct {
	id, sub, clientID, refresh string
	spent                      []string
	revoked                    bool
}

type fakeIssuer struct {
	*httptest.Server
	t   *testing.T
	key *ecdsa.PrivateKey
	mux *http.ServeMux

	mu     sync.Mutex
	grants []*fakeGrant
	// handoffs are the codes a console sign-in carries, to the account
	// that signed in.
	handoffs map[string]string
	// noClientID leaves client_id out of the handoff's answer.
	noClientID bool
	n          int

	// tokenErr, when set, is the OAuth error every token request answers.
	tokenErr string
	// tokenHook runs at the start of every token request (before the error
	// above), for races.
	tokenHook func(grantType string)
	// claims edits an access token's claims before it is signed.
	claims func(jwt.MapClaims)
	// signKey, when set, signs in place of the published key; hmac signs
	// with HS256.
	signKey *ecdsa.PrivateKey
	hmac    bool
	// redirectAll answers every request but the JWKS with a 302.
	redirectAll bool
	// proxy answers the AI proxy's chat completions.
	proxy func(w http.ResponseWriter, auth string)
	// override, when set, answers every request.
	override http.HandlerFunc

	tokenRequests, revokes, elsewhere atomic.Int32
}

const (
	testOrigin   = "https://acme.cloud.example"
	testInstance = "acme"
)

func newFakeIssuer(t *testing.T) *fakeIssuer {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeIssuer{t: t, key: key, handoffs: map[string]string{}}
	mux := http.NewServeMux()
	f.mux = mux
	mux.HandleFunc("GET /.well-known/jwks.json", f.jwks)
	mux.HandleFunc("POST /oauth/token", f.token)
	mux.HandleFunc("POST /oauth/revoke", f.revoke)
	mux.HandleFunc("POST /ai/v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		proxy := f.proxy
		f.mu.Unlock()
		if proxy != nil {
			proxy(w, r.Header.Get("Authorization"))
			return
		}
		w.Write([]byte(`{"model":"m","choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	})
	mux.HandleFunc("/elsewhere", func(w http.ResponseWriter, r *http.Request) { f.elsewhere.Add(1) })
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		redirectAll, override := f.redirectAll, f.override
		f.mu.Unlock()
		if override != nil {
			override(w, r)
			return
		}
		if redirectAll && r.URL.Path != "/.well-known/jwks.json" && r.URL.Path != "/elsewhere" {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeIssuer) jwks(w http.ResponseWriter, _ *http.Request) {
	b := func(n []byte) string { return base64.RawURLEncoding.EncodeToString(n) }
	pub := f.key.PublicKey
	json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
		"kty": "EC", "crv": "P-256", "kid": "k1", "alg": "ES256", "use": "sig",
		"x": b(pub.X.FillBytes(make([]byte, 32))), "y": b(pub.Y.FillBytes(make([]byte, 32))),
	}}})
}

func oauthErr(w http.ResponseWriter, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	json.NewEncoder(w).Encode(map[string]string{"error": code})
}

// form reads a form body the way the cloud does: form-encoded, no
// parameter twice, nothing from the query.
func (f *fakeIssuer) form(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/x-www-form-urlencoded" {
		oauthErr(w, "invalid_request")
		return nil, false
	}
	if r.URL.RawQuery != "" {
		f.t.Errorf("%s carried a query string", r.URL.Path)
	}
	if err := r.ParseForm(); err != nil {
		oauthErr(w, "invalid_request")
		return nil, false
	}
	for _, v := range r.PostForm {
		if len(v) > 1 {
			oauthErr(w, "invalid_request")
			return nil, false
		}
	}
	return r.PostForm, true
}

// fakeAIClient is the cloud's own AI client for the instance, made on the
// first redemption and reused.
const fakeAIClient = "ai-client-acme"

// handoff mints the ai_handoff code a console sign-in by sub carries.
func (f *fakeIssuer) handoff(sub string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.n++
	code := fmt.Sprintf("handoff-%d", f.n)
	f.handoffs[code] = sub
	return code
}

// grantIDs lists the grants' ids, in creation order.
func (f *fakeIssuer) grantIDs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, g := range f.grants {
		out = append(out, g.id)
	}
	return out
}

func (f *fakeIssuer) token(w http.ResponseWriter, r *http.Request) {
	f.tokenRequests.Add(1)
	v, ok := f.form(w, r)
	if !ok {
		return
	}
	f.mu.Lock()
	hook := f.tokenHook
	f.mu.Unlock()
	if hook != nil {
		hook(v.Get("grant_type"))
	}
	// The instance sends its origin as the resource on every redemption and
	// refresh; the cloud would read a missing one as no instance at all.
	if v.Get("resource") != testOrigin {
		oauthErr(w, "invalid_target")
		return
	}
	f.mu.Lock()
	if f.tokenErr != "" {
		e := f.tokenErr
		f.mu.Unlock()
		oauthErr(w, e)
		return
	}
	var g *fakeGrant
	handoff := false
	switch v.Get("grant_type") {
	case "urn:twillingate:params:oauth:grant-type:ai-handoff":
		// Exactly grant_type, code and resource: no client, no verifier.
		sub, found := f.handoffs[v.Get("code")]
		delete(f.handoffs, v.Get("code"))
		if len(v) != 3 || !found {
			f.mu.Unlock()
			oauthErr(w, "invalid_grant")
			return
		}
		// One transaction at the cloud: every other live ai grant for the
		// instance is revoked, the new one made.
		for _, x := range f.grants {
			if x.clientID == fakeAIClient {
				x.revoked = true
			}
		}
		f.n++
		g = &fakeGrant{id: fmt.Sprintf("grant-%d", f.n), sub: sub, clientID: fakeAIClient}
		f.grants = append(f.grants, g)
		handoff = true
	case "refresh_token":
		for _, x := range f.grants {
			if x.refresh == v.Get("refresh_token") {
				g = x
			}
		}
		if g == nil || g.revoked || g.clientID != v.Get("client_id") {
			f.mu.Unlock()
			oauthErr(w, "invalid_grant")
			return
		}
		g.spent = append(g.spent, g.refresh)
	default:
		f.mu.Unlock()
		oauthErr(w, "unsupported_grant_type")
		return
	}
	f.n++
	g.refresh = fmt.Sprintf("rt-%d", f.n)
	refresh, sub, gid, client := g.refresh, g.sub, g.id, g.clientID
	noClientID := f.noClientID
	f.mu.Unlock()
	reply := map[string]any{"access_token": f.sign(sub, gid), "token_type": "Bearer",
		"expires_in": 3600, "refresh_token": refresh}
	if handoff && !noClientID {
		reply["client_id"] = client
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(reply)
}

func (f *fakeIssuer) sign(sub, grant string) string {
	claims := jwt.MapClaims{"iss": f.URL, "sub": sub, "aud": []string{f.URL + "/ai"}, "instance": testInstance,
		"scope": "ai", "grant": grant, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(), "jti": grant + "-" + sub}
	f.mu.Lock()
	edit, key, hmac := f.claims, f.key, f.hmac
	if f.signKey != nil {
		key = f.signKey
	}
	f.mu.Unlock()
	if edit != nil {
		edit(claims)
	}
	if hmac {
		tok := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
		tok.Header["kid"] = "k1"
		s, _ := tok.SignedString([]byte("secret"))
		return s
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodES256, claims)
	tok.Header["kid"] = "k1"
	s, err := tok.SignedString(key)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fakeIssuer) revoke(w http.ResponseWriter, r *http.Request) {
	f.revokes.Add(1)
	v, ok := f.form(w, r)
	if !ok {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, g := range f.grants {
		if g.clientID != v.Get("client_id") {
			continue
		}
		if g.refresh == v.Get("token") || contains(g.spent, v.Get("token")) {
			g.revoked = true
		}
	}
	w.WriteHeader(http.StatusOK)
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

// live reports, per grant, whether it is still live, in creation order.
func (f *fakeIssuer) live() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]bool, len(f.grants))
	for i, g := range f.grants {
		out[i] = !g.revoked
	}
	return out
}

// The knobs are set under mu: the server's goroutines read them.
func (f *fakeIssuer) setTokenErr(e string)             { f.mu.Lock(); f.tokenErr = e; f.mu.Unlock() }
func (f *fakeIssuer) setHook(fn func(string))          { f.mu.Lock(); f.tokenHook = fn; f.mu.Unlock() }
func (f *fakeIssuer) setClaims(fn func(jwt.MapClaims)) { f.mu.Lock(); f.claims = fn; f.mu.Unlock() }
func (f *fakeIssuer) setRedirectAll(b bool)            { f.mu.Lock(); f.redirectAll = b; f.mu.Unlock() }
func (f *fakeIssuer) setOverride(h http.HandlerFunc)   { f.mu.Lock(); f.override = h; f.mu.Unlock() }
func (f *fakeIssuer) setProxy(fn func(http.ResponseWriter, string)) {
	f.mu.Lock()
	f.proxy = fn
	f.mu.Unlock()
}

func (f *fakeIssuer) setSign(key *ecdsa.PrivateKey, hmac bool) {
	f.mu.Lock()
	f.signKey, f.hmac = key, hmac
	f.mu.Unlock()
}

// ---- an in-memory ConnStore with the sqlite store's semantics ----

type memStore struct {
	mu        sync.Mutex
	conn      Connection
	notified  int
	rotateErr error
	// rotateFails fails that many rotate writes before they succeed.
	rotateFails int
	// readErr fails every AIConnection read.
	readErr error
	// beforeRotate runs once, at the start of the next rotate write;
	// beforeInstall at the start of the next install. Both writes then
	// fail on a context that is done, as the sqlite store's would.
	beforeRotate, beforeInstall func()
	// beforeLease runs once, under mu, at the start of the next lease.
	beforeLease func()
	// leaseUntil is the redeem lease's end, zero when none is held.
	leaseUntil time.Time
	leases     int // leases taken
}

func (m *memStore) LeaseAIRedeem(_ context.Context, now, until time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if hook := m.beforeLease; hook != nil {
		m.beforeLease = nil
		hook()
	}
	if !m.leaseUntil.IsZero() && m.leaseUntil.After(now) {
		return false, nil
	}
	m.leaseUntil = until
	m.leases++
	return true, nil
}

func (m *memStore) ReleaseAIRedeem(_ context.Context, until time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.leaseUntil.Equal(until) {
		m.leaseUntil = time.Time{}
	}
	return nil
}

func (m *memStore) lease() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.leaseUntil
}

func newMemStore() *memStore { return &memStore{} }

func (m *memStore) AIConnection(context.Context) (Connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readErr != nil {
		return Connection{}, m.readErr
	}
	return m.conn, nil
}

func (m *memStore) InstallAIConnection(ctx context.Context, gen int64, c Connection) (int64, bool, error) {
	m.mu.Lock()
	if hook := m.beforeInstall; hook != nil {
		m.beforeInstall = nil
		m.mu.Unlock()
		hook()
		m.mu.Lock()
	}
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	if m.conn.Generation != gen {
		return 0, false, nil
	}
	c.Generation, c.BrokenAt, c.LastError = gen+1, nil, ""
	m.conn = c
	return c.Generation, true, nil
}

func (m *memStore) RotateAIRefresh(ctx context.Context, gen int64, refresh, grant string, now time.Time) (bool, error) {
	m.mu.Lock()
	if hook := m.beforeRotate; hook != nil {
		m.beforeRotate = nil
		m.mu.Unlock()
		hook()
		m.mu.Lock()
	}
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if m.rotateErr != nil {
		return false, m.rotateErr
	}
	if m.rotateFails > 0 {
		m.rotateFails--
		return false, errors.New("database is locked")
	}
	if m.conn.Generation != gen || m.conn.RefreshToken == "" || m.conn.BrokenAt != nil {
		return false, nil
	}
	m.conn.RefreshToken, m.conn.RefreshedAt, m.conn.LastError = refresh, &now, ""
	if grant != "" {
		m.conn.GrantID = grant
	}
	return true, nil
}

func (m *memStore) BreakAIConnection(_ context.Context, gen int64, reason string, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn.Generation != gen || m.conn.RefreshToken == "" || m.conn.BrokenAt != nil {
		return false, nil
	}
	m.conn.BrokenAt, m.conn.LastError = &now, reason
	m.notified++
	return true, nil
}

func (m *memStore) SetAIError(_ context.Context, gen int64, msg string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn.Generation == gen && m.conn.BrokenAt == nil {
		m.conn.LastError = msg
	}
	return nil
}

func (m *memStore) notifications() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.notified
}

func (m *memStore) get() Connection {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.conn
}

// ---- helpers ----

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

func newCloud(t *testing.T, f *fakeIssuer, st ConnStore) (*CloudSource, *clock) {
	t.Helper()
	cs := NewCloud(CloudConfig{Issuer: f.URL, Origin: testOrigin, Instance: testInstance, Insecure: true}, st, nil, nil)
	clk := &clock{t: time.Now()}
	cs.now = clk.now
	return cs, clk
}

// connect redeems a handoff for sub's sign-in, as the console process
// would: the access token it got is dropped, so the token source's own
// refresh is what these tests see.
func connect(t *testing.T, cs *CloudSource, f *fakeIssuer, sub string) error {
	t.Helper()
	_, err := cs.Handoff(context.Background(), sub, f.handoff(sub), "")
	cs.drop()
	return err
}

// ---- tests ----

func TestRefreshRotationPersistsBeforeUse(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	// A write that fails once is tried again.
	st.rotateFails = 1
	if _, err := cs.Token(context.Background()); err != nil {
		t.Fatalf("a rotate write that failed once: %v", err)
	}
	first := st.get().RefreshToken
	// The rotated token cannot be stored: the access token is not handed
	// out, and the unreachable grant is revoked and the connection broken.
	cs.drop()
	st.rotateErr = errors.New("disk full")
	if tok, err := cs.Token(context.Background()); err == nil || tok != "" {
		t.Fatalf("token with an unstored rotation: %q, %v", tok, err)
	}
	st.rotateErr = nil
	if c := st.get(); c.RefreshToken != first || c.BrokenAt == nil || st.notifications() != 1 {
		t.Fatalf("after an unstored rotation: %+v (notified %d)", c, st.notifications())
	}
	if live := f.live(); live[0] {
		t.Fatal("the grant whose rotation was lost is still live")
	}

	// A fresh connection: the rotation is in the store by the time the token is out.
	f2 := newFakeIssuer(t)
	st2 := newMemStore()
	cs2, _ := newCloud(t, f2, st2)
	if err := connect(t, cs2, f2, "alice"); err != nil {
		t.Fatal(err)
	}
	before := st2.get().RefreshToken
	tok, err := cs2.Token(context.Background())
	if err != nil || tok == "" {
		t.Fatal(err)
	}
	f2.mu.Lock()
	current := f2.grants[0].refresh
	f2.mu.Unlock()
	if got := st2.get().RefreshToken; got == before || got != current {
		t.Fatalf("stored refresh %q, cloud's current %q (was %q)", got, current, before)
	}
	// Cached while more than 2 minutes are left.
	n := f2.tokenRequests.Load()
	if tok2, _ := cs2.Token(context.Background()); tok2 != tok || f2.tokenRequests.Load() != n {
		t.Fatal("a fresh access token was not reused")
	}
}

// A refresh whose answer came late still has the time to store the
// rotated token: the write does not share the token request's deadline,
// so a slow but successful refresh never loses the grant.
func TestSlowRefreshStillStoresTheRotation(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	cs.callTimeout = 100 * time.Millisecond
	// The answer takes most of the request's time, and the write blocks
	// until past the request's deadline.
	f.setHook(func(string) { time.Sleep(60 * time.Millisecond) })
	st.beforeRotate = func() { time.Sleep(150 * time.Millisecond) }
	before := st.get().RefreshToken
	tok, err := cs.Token(context.Background())
	if err != nil || tok == "" {
		t.Fatalf("a slow refresh: %q, %v", tok, err)
	}
	f.mu.Lock()
	current := f.grants[0].refresh
	f.mu.Unlock()
	if c := st.get(); c.RefreshToken == before || c.RefreshToken != current || c.BrokenAt != nil || st.notifications() != 0 {
		t.Fatalf("after a slow refresh: %+v (notified %d), cloud's current %q", c, st.notifications(), current)
	}
	if live := f.live(); !live[0] {
		t.Fatal("the slowly refreshed grant was revoked")
	}
}

func TestStaleRefreshCannotOverwriteNewGeneration(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	// After the cloud answered the refresh and before its rotation is
	// stored, the owner's sign-in installs a new connection.
	console, _ := newCloud(t, f, st)
	st.mu.Lock()
	st.beforeRotate = func() {
		if err := connect(t, console, f, "bob"); err != nil {
			t.Error(err)
		}
	}
	st.mu.Unlock()
	if tok, err := cs.Token(context.Background()); err == nil || tok != "" {
		t.Fatalf("stale refresh handed out %q, %v", tok, err)
	}
	c := st.get()
	if c.Account != "bob" || c.Generation != 2 {
		t.Fatalf("connection after a stale refresh: %+v", c)
	}
	// alice's grant, rotated by the stale refresh, is revoked as an orphan; bob's is live.
	if live := f.live(); len(live) != 2 || live[0] || !live[1] || f.revokes.Load() != 1 {
		t.Fatalf("grants live: %v (revokes %d)", live, f.revokes.Load())
	}
	// The new generation works.
	if _, err := cs.Token(context.Background()); err != nil {
		t.Fatal(err)
	}

	// A stale invalid_grant cannot break the newer connection either.
	f.setHook(func(gt string) {
		if gt == "refresh_token" {
			f.setHook(nil)
			if err := connect(t, console, f, "carol"); err != nil {
				t.Error(err)
			}
			f.setTokenErr("invalid_grant")
		}
	})
	cs.drop()
	if _, err := cs.Token(context.Background()); err == nil {
		t.Fatal("refresh refused by the cloud succeeded")
	}
	if c := st.get(); c.BrokenAt != nil || c.Account != "carol" || st.notifications() != 0 {
		t.Fatalf("a stale refusal broke the new connection: %+v (notified %d)", c, st.notifications())
	}
}

func TestInvalidGrantBreaksOnceAndNotifiesOnce(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	f.mu.Lock()
	f.grants[0].revoked = true // revoked from Connected apps
	f.mu.Unlock()
	if _, err := cs.Token(context.Background()); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("err = %v, want ErrNotConnected", err)
	}
	n := f.tokenRequests.Load()
	for range 3 {
		if _, err := cs.Token(context.Background()); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("after the break: %v", err)
		}
	}
	if f.tokenRequests.Load() != n {
		t.Error("a broken connection kept asking the cloud")
	}
	if st.notifications() != 1 {
		t.Errorf("notified %d times, want 1", st.notifications())
	}
	c := st.get()
	if c.BrokenAt == nil || c.LastError == "" || strings.Contains(c.LastError, c.RefreshToken) {
		t.Errorf("connection: %+v", c)
	}
	if cs.Available() {
		t.Error("available after a break")
	}
	if st, err := cs.Status(context.Background()); err != nil || st.Connected || st.Paused || st.Account != "alice" || st.LastError == "" {
		t.Errorf("status: %+v %v", st, err)
	}
	// Reconnecting heals it.
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	if !cs.Available() {
		t.Error("not available after a reconnect")
	}
}

func TestProxy503DoesNotBreak(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	cl := New(config.AIConfig{Mode: config.AIModeCloud, ChatURL: f.URL + "/ai/v1/chat/completions", Model: "m", Insecure: true}, cs, nil)
	for _, body := range []struct {
		status int
		typ    string
	}{{503, "instance_unavailable"}, {503, ""}, {502, ""}, {500, "server_error"}, {401, "unauthorized"}} {
		f.setProxy(func(w http.ResponseWriter, _ string) {
			w.WriteHeader(body.status)
			fmt.Fprintf(w, `{"error":{"message":"x","type":%q}}`, body.typ)
		})
		if _, err := cl.Complete(context.Background(), ChatRequest{User: "hi"}); err == nil {
			t.Fatalf("%d: no error", body.status)
		}
		if c := st.get(); c.BrokenAt != nil {
			t.Fatalf("%d %s broke the connection", body.status, body.typ)
		}
	}
	if !cs.Available() {
		t.Fatal("not available after temporary failures")
	}

	// 401 invalid_token for the current token breaks it, once.
	f.setProxy(func(w http.ResponseWriter, _ string) {
		w.WriteHeader(401)
		fmt.Fprint(w, `{"error":{"message":"x","type":"invalid_token"}}`)
	})
	if _, err := cl.Complete(context.Background(), ChatRequest{User: "hi"}); !IsUnauthorized(err) {
		t.Fatalf("err = %v, want a 401", err)
	}
	if c := st.get(); c.BrokenAt == nil || st.notifications() != 1 {
		t.Fatalf("401 invalid_token did not break: %+v", c)
	}
}

func TestProxy401ForAnOldTokenDoesNotBreakANewConnection(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	old, err := cs.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	console, _ := newCloud(t, f, st)
	if err := connect(t, console, f, "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.Token(context.Background()); err != nil { // the new generation's token
		t.Fatal(err)
	}
	cs.rejected(old, &HTTPError{Status: 401, Type: "invalid_token"})
	if c := st.get(); c.BrokenAt != nil || st.notifications() != 0 {
		t.Fatalf("a 401 for the old token broke the new connection: %+v", c)
	}
}

func TestTemporarilyUnavailableDoesNotBreak(t *testing.T) {
	for _, why := range []string{"temporarily_unavailable", "slow_down", "server"} {
		t.Run(why, func(t *testing.T) {
			f := newFakeIssuer(t)
			st := newMemStore()
			cs, clk := newCloud(t, f, st)
			if err := connect(t, cs, f, "alice"); err != nil {
				t.Fatal(err)
			}
			if why == "server" {
				f.setOverride(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(502) }))
			} else {
				f.setTokenErr(why)
			}
			_, err := cs.Token(context.Background())
			var he *HTTPError
			if !errors.As(err, &he) || he.Status != http.StatusServiceUnavailable {
				t.Fatalf("err = %v, want a 503 the checker pauses on", err)
			}
			c := st.get()
			if c.BrokenAt != nil || st.notifications() != 0 || c.LastError == "" {
				t.Fatalf("connection: %+v (notified %d)", c, st.notifications())
			}
			if cs.Available() {
				t.Fatal("available during the backoff with no token")
			}
			// Not asked again for a while.
			n := f.tokenRequests.Load()
			cs.Token(context.Background())
			if f.tokenRequests.Load() != n {
				t.Error("asked the cloud again at once")
			}
			if why == "server" {
				return
			}
			f.setTokenErr("")
			clk.add(31 * time.Second)
			if _, err := cs.Token(context.Background()); err != nil {
				t.Fatalf("after the cloud is back: %v", err)
			}
			if c := st.get(); c.LastError != "" {
				t.Errorf("last error kept after a refresh: %q", c.LastError)
			}
		})
	}
}

// The token endpoint's refusals that never heal (the grant, the client or
// the instance gone) break the connection, with one notification.
func TestRefreshRefusalsBreak(t *testing.T) {
	for _, code := range []string{"invalid_grant", "invalid_client", "invalid_target"} {
		t.Run(code, func(t *testing.T) {
			f := newFakeIssuer(t)
			st := newMemStore()
			cs, _ := newCloud(t, f, st)
			if err := connect(t, cs, f, "alice"); err != nil {
				t.Fatal(err)
			}
			f.setTokenErr(code)
			for range 2 {
				if _, err := cs.Token(context.Background()); !errors.Is(err, ErrNotConnected) {
					t.Fatalf("err = %v, want ErrNotConnected", err)
				}
			}
			c := st.get()
			if c.BrokenAt == nil || !strings.Contains(c.LastError, code) || st.notifications() != 1 {
				t.Fatalf("connection: %+v (notified %d)", c, st.notifications())
			}
		})
	}
}

func TestConnectionIgnoredWhenIssuerChanged(t *testing.T) {
	f := newFakeIssuer(t)
	for name, c := range map[string]Connection{
		"issuer":   {Generation: 3, Issuer: "https://old-cloud.example", Instance: testInstance, ClientID: "c", Account: "alice", RefreshToken: "rt"},
		"instance": {Generation: 3, Issuer: f.URL, Instance: "other", ClientID: "c", Account: "alice", RefreshToken: "rt"},
		"client":   {Generation: 3, Issuer: f.URL, Instance: testInstance, Account: "alice", RefreshToken: "rt"},
	} {
		t.Run(name, func(t *testing.T) {
			st := newMemStore()
			st.conn = c
			cs, _ := newCloud(t, f, st)
			before := f.tokenRequests.Load() + f.revokes.Load()
			if _, err := cs.Token(context.Background()); !errors.Is(err, ErrNotConnected) {
				t.Fatalf("err = %v, want ErrNotConnected", err)
			}
			if cs.Available() {
				t.Error("available")
			}
			if st, err := cs.Status(context.Background()); err != nil || st.Connected || st.Paused {
				t.Errorf("status: %+v %v", st, err)
			}
			cs.RefreshDaily(context.Background())
			if name == "issuer" || name == "instance" {
				if after := f.tokenRequests.Load() + f.revokes.Load(); after != before {
					t.Error("a credential stored for another configuration was sent")
				}
			}
			// The owner's next sign-in replaces it.
			if installed, err := cs.Handoff(context.Background(), "alice", f.handoff("alice"), "grant-x"); err != nil || !installed {
				t.Fatalf("handoff over it = %v, %v", installed, err)
			}
			if got := st.get(); got.Issuer != f.URL || got.Instance != testInstance || got.Generation != 4 {
				t.Errorf("after the handoff: %+v", got)
			}
		})
	}
}

func TestNoRedirectsFollowed(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	f.setRedirectAll(true)
	cs.drop()
	if _, err := cs.Token(context.Background()); err == nil {
		t.Fatal("a redirected refresh succeeded")
	}
	if n := f.elsewhere.Load(); n != 0 {
		t.Fatalf("a redirect was followed %d times", n)
	}
	// A handoff's redemption, too.
	cs2, _ := newCloud(t, f, newMemStore())
	if _, err := cs2.Handoff(context.Background(), "alice", f.handoff("alice"), ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a redirected redemption: err = %v, want ErrUnavailable", err)
	}
	if n := f.elsewhere.Load(); n != 0 {
		t.Fatalf("a redirect was followed %d times", n)
	}
}

func TestPlainHTTPRefusedOffLoopback(t *testing.T) {
	cs := NewCloud(CloudConfig{Issuer: "http://cloud.example", Origin: testOrigin, Instance: testInstance}, newMemStore(), nil, nil)
	if _, err := cs.Handoff(context.Background(), "alice", "code", ""); err == nil || errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want a refusal of plain http", err)
	}
}

func TestRefreshDailyRefreshesAFreshToken(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	n, before := f.tokenRequests.Load(), st.get().RefreshToken
	cs.RefreshDaily(context.Background())
	if f.tokenRequests.Load() != n+1 || st.get().RefreshToken == before {
		t.Fatal("the daily pass did not refresh")
	}
}

func TestCloudConfigFrom(t *testing.T) {
	var cfg config.Config
	cfg.Console.Issuer = "https://twillingate.cloud"
	cfg.Console.ResourceURL = "https://Acme.twillingate.cloud"
	got := CloudConfigFrom(&cfg)
	if got.Issuer != "https://twillingate.cloud" || got.Origin != "https://Acme.twillingate.cloud" || got.Instance != "acme" || got.Insecure {
		t.Fatalf("%+v", got)
	}
}

func TestCloudKeysSkipWhatTheyCannotUse(t *testing.T) {
	k := &cloudKeys{url: "x", get: func(context.Context, string) (int, []byte, error) {
		return 200, []byte(`{"keys":[{"kty":"RSA","kid":"r"},{"kty":"EC","crv":"P-384","kid":"p"},` +
			`{"kty":"EC","crv":"P-256","kid":"bad","x":"!!","y":"!!"},{"kty":"EC","crv":"P-256","kid":"off","x":"AQ","y":"AQ"}]}`), nil
	}}
	for _, kid := range []string{"r", "p", "bad", "off"} {
		if _, err := k.key(context.Background(), kid); err == nil {
			t.Errorf("key %q was usable", kid)
		}
	}
	k = &cloudKeys{url: "x", get: func(context.Context, string) (int, []byte, error) { return 200, []byte(`not json`), nil }}
	if _, err := k.key(context.Background(), "k"); err == nil {
		t.Error("an unparsable JWKS gave a key")
	}
	k = &cloudKeys{url: "x", get: func(context.Context, string) (int, []byte, error) { return 0, nil, errors.New("down") }}
	if _, err := k.key(context.Background(), "k"); err == nil {
		t.Error("an unreachable JWKS gave a key")
	}
}

// The cached token's life is the answer's expires_in on this clock, not
// its exp claim: a cloud clock ahead of ours must not keep it past its end.
func TestAccessTokenLifeComesFromExpiresIn(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, clk := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	f.setClaims(func(c jwt.MapClaims) { c["exp"] = time.Now().Add(5 * time.Hour).Unix() })
	tok, err := cs.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	clk.add(57 * time.Minute)
	if again, _ := cs.Token(context.Background()); again != tok {
		t.Fatal("a token with 3 minutes left was not reused")
	}
	n := f.tokenRequests.Load()
	clk.add(2 * time.Minute)
	if _, err := cs.Token(context.Background()); err != nil || f.tokenRequests.Load() != n+1 {
		t.Fatalf("a token with a minute left by expires_in was not refreshed: %v", err)
	}
}

// A daily refresh that fails for now keeps the access token the checks use.
func TestFailedDailyRefreshKeepsTheCachedToken(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	tok, err := cs.Token(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	f.setTokenErr("temporarily_unavailable")
	cs.RefreshDaily(context.Background())
	if c := st.get(); c.LastError == "" || c.BrokenAt != nil {
		t.Fatalf("connection: %+v", c)
	}
	if again, err := cs.Token(context.Background()); err != nil || again != tok {
		t.Fatalf("after a failed daily refresh: %q, %v; want the cached token", again, err)
	}
}

// While the cloud is in a temporary-failure backoff and no access token is
// still good, AI is unavailable (a submission is released, not held); a
// good cached token keeps it available, and a refresh that works ends it.
func TestAvailableDuringTemporaryBackoff(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	if !cs.Available() {
		t.Fatal("not available when connected")
	}
	cs.drop()
	f.setTokenErr("temporarily_unavailable")
	_, err := cs.Token(context.Background())
	if !IsTemporary(err) {
		t.Fatalf("err = %v, want a temporary failure", err)
	}
	if strings.Count(err.Error(), "HTTP") > 1 || strings.Contains(err.Error(), "ai: ai:") {
		t.Errorf("error repeats itself: %v", err)
	}
	if cs.Available() {
		t.Error("available during the backoff with no access token")
	}
	// The console says so: still connected, but paused.
	if st, err := cs.Status(context.Background()); err != nil || !st.Connected || !st.Paused || st.Account != "alice" {
		t.Errorf("status during the backoff: %+v %v", st, err)
	}
	f.setTokenErr("")
	now := time.Now()
	cs.now = func() time.Time { return now.Add(retryAfter + time.Second) }
	if !cs.Available() {
		t.Error("not available after the backoff ends")
	}
	if st, err := cs.Status(context.Background()); err != nil || !st.Connected || st.Paused {
		t.Errorf("status after the backoff: %+v %v", st, err)
	}
	if _, err := cs.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !cs.Available() {
		t.Error("not available after a refresh succeeded")
	}
}

func TestAvailableKeepsACachedTokenThroughBackoff(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.Token(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.setTokenErr("temporarily_unavailable")
	cs.RefreshDaily(context.Background())
	if !cs.Available() {
		t.Error("a good cached token was not enough to be available")
	}
	if st, err := cs.Status(context.Background()); err != nil || !st.Connected || st.Paused {
		t.Errorf("paused with a good cached token: %+v %v", st, err)
	}
}

// A connection that cannot be read is an error, not "not connected".
func TestStatusReadErrorIsAnError(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	boom := errors.New("disk I/O error")
	st.mu.Lock()
	st.readErr = boom
	st.mu.Unlock()
	if got, err := cs.Status(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("status = %+v, %v; want %v", got, err, boom)
	}
}
