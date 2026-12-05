package ai

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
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

type fakeCode struct {
	clientID, redirect, challenge, sub string
}

type fakeIssuer struct {
	*httptest.Server
	t   *testing.T
	key *ecdsa.PrivateKey
	mux *http.ServeMux

	mu      sync.Mutex
	clients map[string][]string // client id -> redirect URIs
	codes   map[string]fakeCode
	grants  []*fakeGrant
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
	f := &fakeIssuer{t: t, key: key, clients: map[string][]string{}, codes: map[string]fakeCode{}, handoffs: map[string]string{}}
	mux := http.NewServeMux()
	f.mux = mux
	mux.HandleFunc("GET /.well-known/jwks.json", f.jwks)
	mux.HandleFunc("POST /oauth/register", f.register)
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

func (f *fakeIssuer) register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ClientName              string   `json:"client_name"`
		RedirectURIs            []string `json:"redirect_uris"`
		GrantTypes              []string `json:"grant_types"`
		ResponseTypes           []string `json:"response_types"`
		TokenEndpointAuthMethod string   `json:"token_endpoint_auth_method"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TokenEndpointAuthMethod != "none" ||
		len(req.RedirectURIs) != 1 || req.ClientName != "Twillingate AI" {
		w.WriteHeader(http.StatusBadRequest)
		fmt.Fprint(w, `{"error":"invalid_client_metadata"}`)
		return
	}
	f.mu.Lock()
	f.n++
	id := fmt.Sprintf("client-%d", f.n)
	f.clients[id] = req.RedirectURIs
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]any{"client_id": id, "redirect_uris": req.RedirectURIs,
		"token_endpoint_auth_method": "none"})
}

// approve plays the browser and the cloud's consent: it reads the
// authorize URL Start returned and mints a code for sub.
func (f *fakeIssuer) approve(authorizeURL, sub string) (code, state string) {
	f.t.Helper()
	u, err := url.Parse(authorizeURL)
	if err != nil || u.Scheme+"://"+u.Host != f.URL || u.Path != "/oauth/authorize" {
		f.t.Fatalf("authorize URL %q", authorizeURL)
	}
	q := u.Query()
	f.mu.Lock()
	defer f.mu.Unlock()
	redirects := f.clients[q.Get("client_id")]
	if q.Get("response_type") != "code" || q.Get("scope") != "ai" || q.Get("resource") != testOrigin ||
		q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" || q.Get("state") == "" ||
		len(redirects) != 1 || redirects[0] != q.Get("redirect_uri") || q.Get("redirect_uri") != testOrigin+"/app/ai/callback" {
		f.t.Fatalf("authorize request refused: %v (client redirects %v)", q, redirects)
	}
	f.n++
	code = fmt.Sprintf("code-%d", f.n)
	f.codes[code] = fakeCode{clientID: q.Get("client_id"), redirect: q.Get("redirect_uri"), challenge: q.Get("code_challenge"), sub: sub}
	return code, q.Get("state")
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
	// The instance sends its origin as the resource on every exchange and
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
	case "authorization_code":
		c, found := f.codes[v.Get("code")]
		delete(f.codes, v.Get("code"))
		ver := v.Get("code_verifier")
		sum := sha256.Sum256([]byte(ver))
		if !found || c.clientID != v.Get("client_id") || c.redirect != v.Get("redirect_uri") ||
			len(ver) < 43 || len(ver) > 128 || base64.RawURLEncoding.EncodeToString(sum[:]) != c.challenge {
			f.mu.Unlock()
			oauthErr(w, "invalid_grant")
			return
		}
		f.n++
		g = &fakeGrant{id: fmt.Sprintf("grant-%d", f.n), sub: c.sub, clientID: c.clientID}
		f.grants = append(f.grants, g)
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
	attempts  map[string]Attempt
	notified  int
	rotateErr error
	// rotateFails fails that many rotate writes before they succeed.
	rotateFails int
	// readErr fails every AIConnection read.
	readErr error
	// leaseUntil is the redeem lease's end, zero when none is held.
	leaseUntil time.Time
	leases     int // leases taken
}

func (m *memStore) LeaseAIRedeem(_ context.Context, now, until time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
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

func newMemStore() *memStore { return &memStore{attempts: map[string]Attempt{}} }

func (m *memStore) AIConnection(context.Context) (Connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.readErr != nil {
		return Connection{}, m.readErr
	}
	return m.conn, nil
}

func (m *memStore) AddAIAttempt(_ context.Context, a Attempt, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, x := range m.attempts {
		if !now.Before(x.ExpiresAt) {
			delete(m.attempts, k)
		}
	}
	m.attempts[a.State] = a
	return nil
}

func (m *memStore) TakeAIAttempt(_ context.Context, state, sub string, now time.Time) (Attempt, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a, ok := m.attempts[state]
	if !ok || a.Sub != sub || !now.Before(a.ExpiresAt) {
		return Attempt{}, false, nil
	}
	delete(m.attempts, state)
	return a, true, nil
}

func (m *memStore) InstallAIConnection(_ context.Context, gen int64, c Connection) (Connection, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn.Generation != gen {
		return Connection{}, false, nil
	}
	prev := m.conn
	c.Generation, c.BrokenAt, c.LastError = gen+1, nil, ""
	m.conn = c
	return prev, true, nil
}

func (m *memStore) RotateAIRefresh(_ context.Context, gen int64, refresh, grant string, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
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

func (m *memStore) DisconnectAI(context.Context) (Connection, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prev := m.conn
	m.conn = Connection{Generation: prev.Generation + 1, Issuer: prev.Issuer, Instance: prev.Instance, ClientID: prev.ClientID}
	m.attempts = map[string]Attempt{}
	return prev, nil
}

func (m *memStore) DeleteExpiredAIAttempts(_ context.Context, now time.Time) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for k, x := range m.attempts {
		if !now.Before(x.ExpiresAt) {
			delete(m.attempts, k)
			n++
		}
	}
	return n, nil
}

func (m *memStore) notifications() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.notified
}

func (m *memStore) attempt(state string) Attempt {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.attempts[state]
}

func (m *memStore) allAttempts() []Attempt {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Attempt
	for _, a := range m.attempts {
		out = append(out, a)
	}
	return out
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

// connect runs Start, the cloud's consent and Finish for sub.
func connect(t *testing.T, cs *CloudSource, f *fakeIssuer, sub string) error {
	t.Helper()
	u, err := cs.Start(context.Background(), sub, "/projects/1/settings")
	if err != nil {
		t.Fatal(err)
	}
	code, state := f.approve(u, sub)
	_, err = cs.Finish(context.Background(), sub, code, state, f.URL)
	return err
}

// ---- tests ----

func TestStartBuildsTheAuthorizeURL(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	for _, bad := range []string{"", "projects", "//evil.example/x", "https://evil.example/", "/\\evil", "/a\nb"} {
		if _, err := cs.Start(context.Background(), "alice", bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("return_to %q: err = %v, want ErrInvalid", bad, err)
		}
	}
	if _, err := cs.Start(context.Background(), "", "/"); !errors.Is(err, ErrInvalid) {
		t.Errorf("no caller: err = %v, want ErrInvalid", err)
	}
	u, err := cs.Start(context.Background(), "alice", "/projects/1/settings?x=1")
	if err != nil {
		t.Fatal(err)
	}
	f.approve(u, "alice") // checks every parameter
	attempts := st.allAttempts()
	if len(attempts) != 1 {
		t.Fatalf("attempts: %d", len(attempts))
	}
	for _, a := range attempts {
		if a.Sub != "alice" || a.Issuer != f.URL || a.ClientID == "" || a.ReturnTo != "/projects/1/settings?x=1" || len(a.Verifier) < 43 {
			t.Errorf("attempt: %+v", a)
		}
	}
}

func TestFinishRejectsOtherCallerSub(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	u, err := cs.Start(context.Background(), "alice", "/")
	if err != nil {
		t.Fatal(err)
	}
	code, state := f.approve(u, "alice")
	if _, err := cs.Finish(context.Background(), "bob", code, state, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bob finishing alice's attempt: err = %v, want ErrInvalid", err)
	}
	if f.tokenRequests.Load() != 0 {
		t.Error("the code was exchanged for another caller")
	}
	// Bob did not spend it: alice still can.
	ret, err := cs.Finish(context.Background(), "alice", code, state, "")
	if err != nil || ret != "/" {
		t.Fatalf("alice: %q, %v", ret, err)
	}
	if c := st.get(); c.Account != "alice" || c.RefreshToken == "" {
		t.Fatalf("connection: %+v", c)
	}
	// A token whose sub is not the caller's is refused too.
	f.setClaims(func(c jwt.MapClaims) { c["sub"] = "mallory" })
	if err := connect(t, cs, f, "alice"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("token for another account: err = %v, want ErrInvalid", err)
	}
}

func TestFinishRejectsExpiredOrUsedAttempt(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, clk := newCloud(t, f, st)
	u, _ := cs.Start(context.Background(), "alice", "/")
	code, state := f.approve(u, "alice")
	clk.add(AttemptTTL + time.Second)
	if _, err := cs.Finish(context.Background(), "alice", code, state, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expired: err = %v, want ErrInvalid", err)
	}
	u, _ = cs.Start(context.Background(), "alice", "/")
	code, state = f.approve(u, "alice")
	if _, err := cs.Finish(context.Background(), "alice", code, state, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.Finish(context.Background(), "alice", code, state, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("used twice: err = %v, want ErrInvalid", err)
	}
	if _, err := cs.Finish(context.Background(), "alice", "code", "never-started", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("unknown state: err = %v, want ErrInvalid", err)
	}
	// A callback from another issuer is refused (and spends the attempt).
	u, _ = cs.Start(context.Background(), "alice", "/")
	code, state = f.approve(u, "alice")
	if _, err := cs.Finish(context.Background(), "alice", code, state, "https://other.example"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("other iss: err = %v, want ErrInvalid", err)
	}
}

func TestFinishAfterDisconnectIsConflictAndRevokes(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	// Disconnect while the code is being exchanged: the generation moved.
	f.setHook(func(gt string) {
		if gt == "authorization_code" {
			if err := cs.Disconnect(context.Background()); err != nil {
				t.Error(err)
			}
		}
	})
	if err := connect(t, cs, f, "alice"); !errors.Is(err, ErrConflict) {
		t.Fatalf("finish after disconnect: err = %v, want ErrConflict", err)
	}
	if live := f.live(); len(live) != 1 || live[0] {
		t.Fatalf("grants live: %v, want the new one revoked", live)
	}
	if c := st.get(); c.RefreshToken != "" {
		t.Fatalf("a connection was installed: %+v", c)
	}
	// A disconnect before the callback deletes the attempt.
	f.setHook(nil)
	u, _ := cs.Start(context.Background(), "alice", "/")
	code, state := f.approve(u, "alice")
	cs.Disconnect(context.Background())
	if _, err := cs.Finish(context.Background(), "alice", code, state, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("finish of a deleted attempt: err = %v, want ErrInvalid", err)
	}
}

func TestFinishChecksAudScopeInstanceSub(t *testing.T) {
	cases := map[string]func(jwt.MapClaims){
		"aud":      func(c jwt.MapClaims) { c["aud"] = []string{testOrigin} },
		"scope":    func(c jwt.MapClaims) { delete(c, "scope") },
		"scope2":   func(c jwt.MapClaims) { c["scope"] = "mcp" },
		"instance": func(c jwt.MapClaims) { c["instance"] = "other" },
		"sub":      func(c jwt.MapClaims) { c["sub"] = "bob" },
		"iss":      func(c jwt.MapClaims) { c["iss"] = "https://evil.example" },
		"grant":    func(c jwt.MapClaims) { delete(c, "grant") },
		"exp":      func(c jwt.MapClaims) { delete(c, "exp") },
		"expired":  func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-10 * time.Minute).Unix() },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFakeIssuer(t)
			st := newMemStore()
			cs, _ := newCloud(t, f, st)
			f.setClaims(edit)
			if err := connect(t, cs, f, "alice"); !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
			if live := f.live(); len(live) != 1 || live[0] {
				t.Errorf("grants live: %v, want the refused one revoked", live)
			}
			if c := st.get(); c.RefreshToken != "" {
				t.Errorf("installed: %+v", c)
			}
		})
	}
	t.Run("signature", func(t *testing.T) {
		f := newFakeIssuer(t)
		st := newMemStore()
		cs, _ := newCloud(t, f, st)
		other, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		f.setSign(other, false) // a key the JWKS does not hold
		if err := connect(t, cs, f, "alice"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v, want ErrInvalid", err)
		}
		if c := st.get(); c.RefreshToken != "" {
			t.Errorf("installed: %+v", c)
		}
	})
	t.Run("hs256", func(t *testing.T) {
		f := newFakeIssuer(t)
		cs, _ := newCloud(t, f, newMemStore())
		f.setSign(nil, true)
		if err := connect(t, cs, f, "alice"); !errors.Is(err, ErrInvalid) {
			t.Fatalf("err = %v, want ErrInvalid", err)
		}
	})
	t.Run("ok", func(t *testing.T) {
		f := newFakeIssuer(t)
		st := newMemStore()
		cs, _ := newCloud(t, f, st)
		if err := connect(t, cs, f, "alice"); err != nil {
			t.Fatal(err)
		}
		c := st.get()
		if c.Generation != 1 || c.Issuer != f.URL || c.Instance != testInstance || c.ClientID == "" || c.Account != "alice" {
			t.Fatalf("connection: %+v", c)
		}
		if st, err := cs.Status(context.Background()); err != nil || !st.Connected || st.Paused || st.Account != "alice" {
			t.Fatalf("status: %+v %v", st, err)
		}
	})
}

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

func TestStaleRefreshCannotOverwriteNewGeneration(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	// While the refresh is at the cloud, the console installs a new
	// connection (its revoke of alice's grant not yet arrived).
	console, _ := newCloud(t, f, st)
	f.setHook(func(gt string) {
		if gt == "refresh_token" {
			f.setHook(nil)
			u, _ := console.Start(context.Background(), "bob", "/")
			code, state := f.approve(u, "bob")
			// Exchange and install as Finish does, without the predecessor's
			// revoke, then let the refresh go on.
			tr, err := console.tokenRequest(context.Background(), url.Values{"grant_type": {"authorization_code"}, "code": {code},
				"redirect_uri": {console.redirectURI()}, "client_id": {st.attempt(state).ClientID},
				"code_verifier": {st.attempt(state).Verifier}, "resource": {testOrigin}})
			if err != nil {
				t.Error(err)
				return
			}
			att, _, _ := st.TakeAIAttempt(context.Background(), state, "bob", time.Now())
			if _, ok, _ := st.InstallAIConnection(context.Background(), att.Generation, Connection{Issuer: f.URL, Instance: testInstance,
				ClientID: att.ClientID, Account: "bob", RefreshToken: tr.RefreshToken}); !ok {
				t.Error("install lost")
			}
		}
	})
	if tok, err := cs.Token(context.Background()); err == nil || tok != "" {
		t.Fatalf("stale refresh handed out %q, %v", tok, err)
	}
	c := st.get()
	if c.Account != "bob" || c.Generation != 2 {
		t.Fatalf("connection after a stale refresh: %+v", c)
	}
	// alice's grant, rotated by the stale refresh, is revoked as an orphan; bob's is live.
	if live := f.live(); len(live) != 2 || live[0] || !live[1] {
		t.Fatalf("grants live: %v", live)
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

func TestSuccessfulInstallRevokesPredecessor(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	if err := connect(t, cs, f, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := connect(t, cs, f, "bob"); err != nil {
		t.Fatal(err)
	}
	if live := f.live(); len(live) != 2 || live[0] || !live[1] {
		t.Fatalf("grants live: %v, want the predecessor revoked", live)
	}
	if c := st.get(); c.Account != "bob" || c.Generation != 2 {
		t.Fatalf("connection: %+v", c)
	}
	// Disconnect revokes the current one.
	if err := cs.Disconnect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if live := f.live(); live[1] {
		t.Fatal("disconnect left the grant live")
	}
	if c := st.get(); c.RefreshToken != "" || c.Generation != 3 {
		t.Fatalf("after disconnect: %+v", c)
	}
	// A revoke the cloud fails is best effort: the local connection is cleared anyway.
	if err := connect(t, cs, f, "bob"); err != nil {
		t.Fatal(err)
	}
	f.setOverride(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) }))
	if err := cs.Disconnect(context.Background()); err != nil {
		t.Fatalf("disconnect with a failing revoke: %v", err)
	}
	if c := st.get(); c.RefreshToken != "" {
		t.Fatalf("after a failed revoke: %+v", c)
	}
}

func TestTwoFinishesWinnerCanRefresh(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	u1, _ := cs.Start(context.Background(), "alice", "/")
	u2, _ := cs.Start(context.Background(), "alice", "/")
	c1, s1 := f.approve(u1, "alice")
	c2, s2 := f.approve(u2, "alice")
	if _, err := cs.Finish(context.Background(), "alice", c1, s1, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.Finish(context.Background(), "alice", c2, s2, ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("second finish: err = %v, want ErrConflict", err)
	}
	if live := f.live(); len(live) != 2 || !live[0] || live[1] {
		t.Fatalf("grants live: %v, want the winner's alone", live)
	}
	if _, err := cs.Token(context.Background()); err != nil {
		t.Fatalf("the winner cannot refresh: %v", err)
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
			if err := cs.Disconnect(context.Background()); err != nil {
				t.Fatal(err)
			}
			if name == "issuer" || name == "instance" {
				if after := f.tokenRequests.Load() + f.revokes.Load(); after != before {
					t.Error("a credential stored for another configuration was sent")
				}
			}
			if got := st.get(); got.RefreshToken != "" || got.Generation != 4 {
				t.Errorf("after disconnect: %+v", got)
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
	st.conn.RefreshToken = "rt-x"
	st.conn.BrokenAt = nil
	cs.Disconnect(context.Background())
	if n := f.elsewhere.Load(); n != 0 {
		t.Fatalf("a redirect was followed %d times", n)
	}
	// Registration, too.
	st2 := newMemStore()
	cs2, _ := newCloud(t, f, st2)
	if _, err := cs2.Start(context.Background(), "alice", "/"); err == nil {
		t.Fatal("a redirected registration succeeded")
	}
	if n := f.elsewhere.Load(); n != 0 {
		t.Fatalf("a redirect was followed %d times", n)
	}
}

func TestPlainHTTPRefusedOffLoopback(t *testing.T) {
	cs := NewCloud(CloudConfig{Issuer: "http://cloud.example", Origin: testOrigin, Instance: testInstance}, newMemStore(), nil, nil)
	if _, err := cs.Start(context.Background(), "alice", "/"); err == nil || errors.Is(err, ErrInvalid) {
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

// A cloud that cannot be reached at Finish is a temporary refusal; a JWKS
// that cannot be read verifies nothing.
func TestFinishWhenTheCloudIsDown(t *testing.T) {
	f := newFakeIssuer(t)
	st := newMemStore()
	cs, _ := newCloud(t, f, st)
	u, _ := cs.Start(context.Background(), "alice", "/")
	code, state := f.approve(u, "alice")
	f.setTokenErr("temporarily_unavailable")
	if _, err := cs.Finish(context.Background(), "alice", code, state, ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	f.setTokenErr("")
	u, _ = cs.Start(context.Background(), "alice", "/")
	code, state = f.approve(u, "alice")
	f.setOverride(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/jwks.json" {
			w.WriteHeader(500)
			return
		}
		f.mux.ServeHTTP(w, r)
	}))
	if _, err := cs.Finish(context.Background(), "alice", code, state, ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unreadable JWKS: err = %v, want ErrUnavailable", err)
	}
	if live := f.live(); len(live) != 1 || live[0] {
		t.Fatalf("grants live: %v, want the unchecked one revoked", live)
	}
	f.setOverride(nil)
	if (&oauthError{Status: 400, Code: "invalid_grant"}).Error() != "HTTP 400 (invalid_grant)" {
		t.Error("oauthError text")
	}
	f.Close()
	if _, err := cs.Start(context.Background(), "bob", "/"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("start with the cloud gone: err = %v, want ErrUnavailable", err)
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
