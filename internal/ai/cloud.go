package ai

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/config"
	"github.com/golang-jwt/jwt/v5"
)

// The cloud connection (spec §6): a user's grant to the twillingate
// cloud's AI proxy, made from the console with a PKCE authorization code
// and kept as a rotating refresh token in the database. The console
// process starts and finishes connects and disconnects; the process that
// runs the checker refreshes and holds the access token, in memory only.
// Every write two processes could race on is conditional on the
// connection's generation (ConnStore).

// Connection is the stored connection; see store.AIConnection.
type Connection struct {
	Generation   int64
	Issuer       string
	Instance     string
	ClientID     string
	Account      string
	RefreshToken string
	ConnectedAt  *time.Time
	RefreshedAt  *time.Time
	BrokenAt     *time.Time
	LastError    string
}

// Attempt is one Connect in flight; see store.AIAttempt.
type Attempt struct {
	State      string
	Verifier   string
	Sub        string
	Issuer     string
	ClientID   string
	Generation int64
	ReturnTo   string
	ExpiresAt  time.Time
}

// ConnStore is the slice of the store the connection uses; the methods
// are store.Store's, over this package's types.
type ConnStore interface {
	AIConnection(ctx context.Context) (Connection, error)
	AddAIAttempt(ctx context.Context, a Attempt, now time.Time) error
	TakeAIAttempt(ctx context.Context, state, sub string, now time.Time) (Attempt, bool, error)
	InstallAIConnection(ctx context.Context, gen int64, c Connection) (Connection, bool, error)
	RotateAIRefresh(ctx context.Context, gen int64, refresh string, now time.Time) (bool, error)
	BreakAIConnection(ctx context.Context, gen int64, reason string, now time.Time) (bool, error)
	SetAIError(ctx context.Context, gen int64, msg string) error
	DisconnectAI(ctx context.Context, now time.Time) (Connection, error)
	DeleteExpiredAIAttempts(ctx context.Context, now time.Time) (int, error)
}

// Refusals of the connect flow, matched with errors.Is; the API answers
// them 400, 409 and 504.
var (
	// ErrInvalid: a bad request or attempt (unknown, expired, used, another
	// caller's), or a grant the cloud refused or that failed its checks.
	ErrInvalid = errors.New("invalid")
	// ErrConflict: the connection changed (a disconnect or another connect)
	// while this one was being finished; its grant was revoked.
	ErrConflict = errors.New("the AI connection changed meanwhile")
	// ErrUnavailable: the cloud could not be reached or answered with a
	// temporary error; try again.
	ErrUnavailable = errors.New("twillingate cloud is unavailable")
	// ErrNotConnected: no usable connection (none, broken, or made for
	// another issuer, instance or client).
	ErrNotConnected = errors.New("ai: not connected to twillingate cloud")
)

// refusal is an error matched with errors.Is against its kind whose text
// is the sentence alone, without the kind's words.
type refusal struct {
	kind error
	msg  string
}

func (e *refusal) Error() string { return e.msg }
func (e *refusal) Unwrap() error { return e.kind }

func refuse(kind error, format string, args ...any) error {
	return &refusal{kind: kind, msg: fmt.Sprintf(format, args...)}
}

// Timing and naming of the connection.
const (
	clientName = "Twillingate AI"
	// callbackPath is the SPA route the cloud sends the browser back to.
	callbackPath = "/app/ai/callback"
	// tokenMinLeft: an access token with less left is refreshed.
	tokenMinLeft = 2 * time.Minute
	// retryAfter: after a temporary refresh failure, Token answers the same
	// failure for this long without asking the cloud again.
	retryAfter = 30 * time.Second
	// cloudTimeout bounds every request to the cloud, a refresh's write
	// to the store included.
	cloudTimeout = 15 * time.Second
	// maxCloudBody bounds what the cloud's answers can make us buffer.
	maxCloudBody = 64 << 10
	// rotateTries and rotateBackoff: a rotated refresh token's write is
	// tried this often, this far apart, before the grant is given up.
	rotateTries   = 3
	rotateBackoff = 200 * time.Millisecond
)

// CloudConfig is what the connection is for: the cloud (CONSOLE_AUTH_DSN's
// issuer), this instance's console origin and its name at the cloud.
type CloudConfig struct {
	Issuer   string // https://<cloud>, no trailing slash
	Origin   string // the console origin: the resource, and where the callback lives
	Instance string // the origin's first host label, as the cloud names instances
	Insecure bool   // plain http to the issuer is allowed (oauth+insecure)
}

// CloudConfigFrom derives the connection's configuration from
// CONSOLE_AUTH_DSN=oauth:// (its issuer and resource).
func CloudConfigFrom(cfg *config.Config) CloudConfig {
	c := CloudConfig{Issuer: cfg.Console.Issuer, Origin: cfg.Console.ResourceURL,
		Insecure: strings.HasPrefix(cfg.Console.Issuer, "http://")}
	if u, err := url.Parse(cfg.Console.ResourceURL); err == nil {
		c.Instance, _, _ = strings.Cut(strings.ToLower(u.Hostname()), ".")
	}
	return c
}

// CloudSource is the cloud connection: the TokenSource the AI client
// sends with, and the console's Connect, Finish, Disconnect and Status.
// Safe for concurrent use.
type CloudSource struct {
	cfg    CloudConfig
	st     ConnStore
	http   *http.Client
	logger *slog.Logger
	now    func() time.Time
	keys   *cloudKeys

	// sem lets one refresh run at a time; waiters give up with their ctx.
	sem chan struct{}

	mu       sync.Mutex
	tok      cachedToken
	retryGen int64
	retryAt  time.Time
	retryErr error
}

type cachedToken struct {
	value string
	gen   int64
	exp   time.Time
}

// NewCloud builds the connection for cfg over st. hc nil means a default
// client; either way no redirect is followed. logger nil discards.
func NewCloud(cfg CloudConfig, st ConnStore, hc *http.Client, logger *slog.Logger) *CloudSource {
	c := http.Client{Timeout: cloudTimeout}
	if hc != nil {
		c = *hc
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	s := &CloudSource{cfg: cfg, st: st, http: &c, logger: logger, now: time.Now, sem: make(chan struct{}, 1)}
	s.keys = &cloudKeys{url: cfg.Issuer + "/.well-known/jwks.json", get: s.get}
	return s
}

func (s *CloudSource) redirectURI() string { return s.cfg.Origin + callbackPath }

// usable reports whether c can be used under the current configuration:
// connected, not broken, and made for this issuer, instance and client.
func (s *CloudSource) usable(c Connection) bool {
	return c.RefreshToken != "" && c.BrokenAt == nil && c.ClientID != "" &&
		c.Issuer == s.cfg.Issuer && c.Instance == s.cfg.Instance
}

// sameCloud reports whether c's credential may be sent to the configured
// issuer at all (to revoke it).
func (s *CloudSource) sameCloud(c Connection) bool {
	return c.RefreshToken != "" && c.ClientID != "" && c.Issuer == s.cfg.Issuer && c.Instance == s.cfg.Instance
}

// ---- console: Start, Finish, Disconnect, Status ----

// Start begins a Connect for the caller sub, who comes back to returnTo
// (an app path, as /projects/3/settings): it registers a public client
// unless the live connection has one, stores the attempt and returns the
// cloud's authorize URL.
func (s *CloudSource) Start(ctx context.Context, sub, returnTo string) (string, error) {
	if sub == "" {
		return "", refuse(ErrInvalid, "connecting needs a signed-in caller")
	}
	if !appPath(returnTo) {
		return "", refuse(ErrInvalid, "return_to must be a path of the app, starting with one /")
	}
	conn, err := s.st.AIConnection(ctx)
	if err != nil {
		return "", err
	}
	clientID := conn.ClientID
	// A client with no live grant may have been purged by the cloud (30
	// days unused), so one is registered for each connect made while not
	// connected; a live connection's client is kept.
	if !s.usable(conn) {
		if clientID, err = s.register(ctx); err != nil {
			return "", err
		}
	}
	state, verifier := randomToken(), randomToken()
	now := s.now()
	if err := s.st.AddAIAttempt(ctx, Attempt{State: state, Verifier: verifier, Sub: sub, Issuer: s.cfg.Issuer,
		ClientID: clientID, Generation: conn.Generation, ReturnTo: returnTo, ExpiresAt: now.Add(10 * time.Minute)}, now); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {s.redirectURI()},
		"scope":                 {"ai"},
		"resource":              {s.cfg.Origin},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"state":                 {state},
	}
	return s.cfg.Issuer + "/oauth/authorize?" + q.Encode(), nil
}

// appPath admits an app-relative path: one leading slash, then no slash
// or backslash, and no control character, so it cannot leave the console.
func appPath(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.HasPrefix(p, "/\\") || len(p) > 2048 {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// Finish completes the attempt named state for the caller sub with the
// code the cloud sent back (and iss, when the callback carried one): it
// exchanges the code, checks the access token and installs the grant,
// conditional on the generation the attempt saw. It returns the page to
// go back to.
func (s *CloudSource) Finish(ctx context.Context, sub, code, state, iss string) (string, error) {
	if sub == "" || code == "" || state == "" {
		return "", refuse(ErrInvalid, "code and state are required")
	}
	now := s.now()
	att, ok, err := s.st.TakeAIAttempt(ctx, state, sub, now)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", refuse(ErrInvalid, "this connect attempt is unknown, expired, already used or someone else's; connect again")
	}
	if (iss != "" && iss != s.cfg.Issuer) || att.Issuer != s.cfg.Issuer {
		return "", refuse(ErrInvalid, "the answer came from another issuer than this instance's")
	}
	// From here on the cloud holds a grant: finish it whatever the caller
	// does, and revoke it on every way out but the install.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cloudTimeout)
	defer cancel()
	tr, err := s.tokenRequest(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {s.redirectURI()},
		"client_id":     {att.ClientID},
		"code_verifier": {att.Verifier},
		"resource":      {s.cfg.Origin},
	})
	if err != nil {
		var oe *oauthError
		if errors.As(err, &oe) && !oe.temporary() {
			return "", refuse(ErrInvalid, "twillingate cloud refused the code (%s); connect again", oe.Code)
		}
		return "", refuse(ErrUnavailable, "twillingate cloud did not complete the connect, try again: %v", err)
	}
	revokeNew := func() { s.revoke(ctx, att.ClientID, tr.RefreshToken) }
	if _, err := s.verify(ctx, tr.AccessToken, sub); err != nil {
		revokeNew()
		return "", refuse(ErrInvalid, "%v", err)
	}
	prev, ok, err := s.st.InstallAIConnection(ctx, att.Generation, Connection{Issuer: s.cfg.Issuer, Instance: s.cfg.Instance,
		ClientID: att.ClientID, Account: sub, RefreshToken: tr.RefreshToken, ConnectedAt: &now, RefreshedAt: &now})
	if err != nil {
		revokeNew()
		return "", err
	}
	if !ok {
		revokeNew()
		return "", refuse(ErrConflict, "it was disconnected or connected again while this connect was finishing; its grant was revoked")
	}
	s.logger.Info("ai connected to twillingate cloud", "generation", att.Generation+1, "account", sub)
	if s.sameCloud(prev) {
		s.revoke(ctx, prev.ClientID, prev.RefreshToken)
	}
	return att.ReturnTo, nil
}

// Disconnect clears the connection (a new generation, no credential, no
// attempts) and asks the cloud to revoke its grant, best effort: a
// credential made for another issuer is never sent.
func (s *CloudSource) Disconnect(ctx context.Context) error {
	prev, err := s.st.DisconnectAI(ctx, s.now())
	if err != nil {
		return err
	}
	s.drop()
	if s.sameCloud(prev) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cloudTimeout)
		defer cancel()
		s.revoke(ctx, prev.ClientID, prev.RefreshToken)
	}
	s.logger.Info("ai disconnected from twillingate cloud", "generation", prev.Generation+1)
	return nil
}

// Status is the connection's state: whether it can be used, the account
// that granted it (also while broken) and its last error.
func (s *CloudSource) Status(ctx context.Context) (connected bool, account, lastError string) {
	c, err := s.st.AIConnection(ctx)
	if err != nil {
		return false, "", "the AI connection could not be read"
	}
	if c.RefreshToken == "" || c.Issuer != s.cfg.Issuer || c.Instance != s.cfg.Instance {
		return false, "", c.LastError
	}
	return s.usable(c), c.Account, c.LastError
}

// Available reports whether AI can be used now: a usable connection, as
// the database has it (the console may have changed it).
func (s *CloudSource) Available() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := s.st.AIConnection(ctx)
	return err == nil && s.usable(c)
}

// RefreshDaily refreshes a usable connection once, whatever its access
// token's age, so a quiet instance stays inside the cloud's idle limit,
// and deletes expired attempts.
func (s *CloudSource) RefreshDaily(ctx context.Context) {
	if _, err := s.st.DeleteExpiredAIAttempts(ctx, s.now()); err != nil {
		s.logger.Error("ai: deleting expired connect attempts", "error", err)
	}
	if _, err := s.token(ctx, true); err != nil && !errors.Is(err, ErrNotConnected) {
		s.logger.Warn("ai: daily refresh failed", "error", err)
	}
}

// ---- checker process: the token source ----

// Token is the access token to send: the cached one while more than two
// minutes are left on it for the current generation, else a refreshed one.
func (s *CloudSource) Token(ctx context.Context) (string, error) { return s.token(ctx, false) }

func (s *CloudSource) token(ctx context.Context, force bool) (string, error) {
	conn, err := s.st.AIConnection(ctx)
	if err != nil {
		return "", fmt.Errorf("ai: reading the connection: %w", err)
	}
	if !s.usable(conn) {
		s.drop()
		return "", ErrNotConnected
	}
	if !force {
		if tok, err, ok := s.cached(conn.Generation); ok {
			return tok, err
		}
	}
	select {
	case s.sem <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	defer func() { <-s.sem }()
	// Re-read: another refresh may have run while this one waited, or the
	// console may have changed the connection.
	if conn, err = s.st.AIConnection(ctx); err != nil {
		return "", fmt.Errorf("ai: reading the connection: %w", err)
	}
	if !s.usable(conn) {
		s.drop()
		return "", ErrNotConnected
	}
	if !force {
		if tok, err, ok := s.cached(conn.Generation); ok {
			return tok, err
		}
	}
	// The refresh and the write of its rotated token ride their own
	// context: cut short in between, the grant would be lost.
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cloudTimeout)
	defer cancel()
	return s.refresh(rctx, conn)
}

// cached answers from memory: the access token for gen while fresh, or
// the last temporary failure while its retry time has not come.
func (s *CloudSource) cached(gen int64) (string, error, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.tok.value != "" && s.tok.gen == gen && s.tok.exp.Sub(now) > tokenMinLeft {
		return s.tok.value, nil, true
	}
	if s.retryErr != nil && s.retryGen == gen && now.Before(s.retryAt) {
		return "", s.retryErr, true
	}
	return "", nil, false
}

// drop forgets the access token and any remembered failure.
func (s *CloudSource) drop() {
	s.mu.Lock()
	s.tok, s.retryErr = cachedToken{}, nil
	s.mu.Unlock()
}

// refresh rotates conn's refresh token, stores the new one (conditional on
// conn's generation) before the access token is used, and caches that.
func (s *CloudSource) refresh(ctx context.Context, conn Connection) (string, error) {
	gen := conn.Generation
	tr, err := s.tokenRequest(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {conn.RefreshToken},
		"client_id":     {conn.ClientID},
		"resource":      {s.cfg.Origin},
	})
	var oe *oauthError
	switch {
	case errors.As(err, &oe) && oe.Code == "invalid_grant":
		reason := "twillingate cloud refused the grant (invalid_grant): it was revoked, expired, replayed, or the account is no longer a member"
		s.breakAt(ctx, gen, reason)
		return "", ErrNotConnected
	case err != nil:
		return "", s.temporary(ctx, gen, fmt.Sprintf("refreshing the AI connection: %v", err))
	}
	ok, err := s.rotate(ctx, gen, tr.RefreshToken)
	if err != nil {
		// The cloud has rotated and the new token cannot be kept: the
		// stored one is spent, so the grant is lost. Revoke it rather than
		// leave it live and unreachable, and say so.
		s.revoke(ctx, conn.ClientID, tr.RefreshToken)
		s.breakAt(ctx, gen, "the rotated refresh token could not be stored, so the grant was given up")
		return "", fmt.Errorf("ai: storing the rotated refresh token: %w", err)
	}
	if !ok {
		// The connection moved on meanwhile: this grant is no longer it.
		s.revoke(ctx, conn.ClientID, tr.RefreshToken)
		return "", ErrNotConnected
	}
	exp, err := s.verify(ctx, tr.AccessToken, conn.Account)
	if err != nil {
		return "", s.temporary(ctx, gen, fmt.Sprintf("the refreshed access token failed its checks: %v", err))
	}
	s.mu.Lock()
	s.tok, s.retryErr = cachedToken{value: tr.AccessToken, gen: gen, exp: exp}, nil
	s.mu.Unlock()
	return tr.AccessToken, nil
}

// rotate stores a rotated refresh token, trying a failed write again a
// few times (the write is idempotent): losing it loses the grant.
func (s *CloudSource) rotate(ctx context.Context, gen int64, refresh string) (bool, error) {
	var err error
	for try := range rotateTries {
		var ok bool
		if ok, err = s.st.RotateAIRefresh(ctx, gen, refresh, s.now()); err == nil {
			return ok, nil
		}
		if try < rotateTries-1 {
			select {
			case <-time.After(rotateBackoff):
			case <-ctx.Done():
				return false, err
			}
		}
	}
	return false, err
}

// temporary records a failure that does not break the connection: the
// last error, and a 503 Token answers for retryAfter, which the checker
// pauses on.
func (s *CloudSource) temporary(ctx context.Context, gen int64, msg string) error {
	if err := s.st.SetAIError(ctx, gen, msg); err != nil {
		s.logger.Error("ai: recording the connection's error", "error", err)
	}
	s.logger.Warn("ai: cloud connection unavailable for now", "generation", gen, "error", msg)
	err := fmt.Errorf("ai: %s: %w", msg, &HTTPError{Status: http.StatusServiceUnavailable, Type: "temporarily_unavailable"})
	s.mu.Lock()
	s.tok, s.retryGen, s.retryAt, s.retryErr = cachedToken{}, gen, s.now().Add(retryAfter), err
	s.mu.Unlock()
	return err
}

// breakAt marks the connection at gen broken (one notification, on the
// transition).
func (s *CloudSource) breakAt(ctx context.Context, gen int64, reason string) {
	s.drop()
	broke, err := s.st.BreakAIConnection(ctx, gen, reason, s.now())
	switch {
	case err != nil:
		s.logger.Error("ai: marking the connection broken", "error", err)
	case broke:
		s.logger.Warn("ai: cloud connection broken; AI is off until someone connects again", "generation", gen, "reason", reason)
	}
}

// rejected is told by the client of a 401 the proxy answered to token: an
// invalid_token for the access token this source holds breaks its
// generation; any other (a token since replaced, another error type) is
// not a credential failure of the current connection.
func (s *CloudSource) rejected(token string, he *HTTPError) {
	if he.Status != http.StatusUnauthorized || he.Type != "invalid_token" {
		return
	}
	s.mu.Lock()
	match, gen := token != "" && s.tok.value == token, s.tok.gen
	s.mu.Unlock()
	if !match {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cloudTimeout)
	defer cancel()
	s.breakAt(ctx, gen, "twillingate cloud refused the access token (invalid_token): the grant was revoked or the account is no longer a member")
}

// ---- OAuth requests ----

type tokenReply struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

// oauthError is the cloud's RFC 6749 error answer; only the code is kept.
type oauthError struct {
	Status int
	Code   string
}

func (e *oauthError) Error() string { return fmt.Sprintf("HTTP %d (%s)", e.Status, e.Code) }

// temporary: worth trying again later, not the code or grant's fault.
func (e *oauthError) temporary() bool {
	return e.Code == "temporarily_unavailable" || e.Code == "" || e.Status == http.StatusTooManyRequests || e.Status >= 500
}

// tokenRequest posts form to the token endpoint and reads the tokens.
func (s *CloudSource) tokenRequest(ctx context.Context, form url.Values) (tokenReply, error) {
	status, body, err := s.post(ctx, "/oauth/token", "application/x-www-form-urlencoded", []byte(form.Encode()))
	if err != nil {
		return tokenReply{}, err
	}
	if status != http.StatusOK {
		return tokenReply{}, readOAuthError(status, body)
	}
	var tr tokenReply
	if json.Unmarshal(body, &tr) != nil || tr.AccessToken == "" || tr.RefreshToken == "" {
		return tokenReply{}, fmt.Errorf("the token answer holds no access and refresh token")
	}
	return tr, nil
}

func readOAuthError(status int, body []byte) error {
	var b struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &b)
	oe := &oauthError{Status: status}
	if errTypeToken.MatchString(b.Error) {
		oe.Code = b.Error
	}
	return oe
}

// register registers the instance's public client and returns its id.
func (s *CloudSource) register(ctx context.Context) (string, error) {
	body, _ := json.Marshal(map[string]any{
		"client_name":                clientName,
		"redirect_uris":              []string{s.redirectURI()},
		"grant_types":                []string{"authorization_code", "refresh_token"},
		"response_types":             []string{"code"},
		"token_endpoint_auth_method": "none",
	})
	status, raw, err := s.post(ctx, "/oauth/register", "application/json", body)
	if err != nil {
		return "", refuse(ErrUnavailable, "registering with twillingate cloud: %v", err)
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return "", refuse(ErrUnavailable, "registering with twillingate cloud: %v", readOAuthError(status, raw))
	}
	var out struct {
		ClientID string `json:"client_id"`
	}
	if json.Unmarshal(raw, &out) != nil || out.ClientID == "" {
		return "", refuse(ErrUnavailable, "registering with twillingate cloud: no client_id in the answer")
	}
	return out.ClientID, nil
}

// revoke asks the cloud to revoke the grant refresh belongs to. Best
// effort: a failure is logged (its status only) and nothing else.
func (s *CloudSource) revoke(ctx context.Context, clientID, refresh string) {
	if refresh == "" || clientID == "" {
		return
	}
	form := url.Values{"token": {refresh}, "client_id": {clientID}}
	status, _, err := s.post(ctx, "/oauth/revoke", "application/x-www-form-urlencoded", []byte(form.Encode()))
	switch {
	case err != nil:
		s.logger.Warn("ai: revoking a cloud grant failed; it can be revoked from the cloud's Connected apps", "error", err)
	case status != http.StatusOK:
		s.logger.Warn("ai: revoking a cloud grant failed; it can be revoked from the cloud's Connected apps", "status", status)
	}
}

// post sends one request to the issuer at path. A 3xx comes back as its
// status: no redirect is followed. Errors never carry the body sent.
func (s *CloudSource) post(ctx context.Context, path, contentType string, body []byte) (int, []byte, error) {
	if err := s.checkIssuer(); err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.Issuer+path, bytes.NewReader(body))
	if err != nil {
		return 0, nil, fmt.Errorf("building the request to %s", path)
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	return s.do(req)
}

func (s *CloudSource) get(ctx context.Context, rawURL string) (int, []byte, error) {
	if err := s.checkIssuer(); err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("building the request")
	}
	req.Header.Set("Accept", "application/json")
	return s.do(req)
}

func (s *CloudSource) do(req *http.Request) (int, []byte, error) {
	resp, err := s.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL holds nothing secret, but the cause is enough
		}
		return 0, nil, fmt.Errorf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxCloudBody))
	if err != nil {
		return 0, nil, fmt.Errorf("%s %s: reading the answer: %v", req.Method, req.URL.Path, err)
	}
	return resp.StatusCode, raw, nil
}

// checkIssuer admits an https issuer, and plain http only on a loopback
// host or with Insecure (oauth+insecure).
func (s *CloudSource) checkIssuer() error {
	u, err := url.Parse(s.cfg.Issuer)
	if err != nil || u.Host == "" {
		return fmt.Errorf("ai: the cloud issuer URL does not parse")
	}
	switch {
	case u.Scheme == "https":
		return nil
	case u.Scheme == "http" && (s.cfg.Insecure || config.IsLoopbackHost(u.Hostname())):
		return nil
	}
	return fmt.Errorf("ai: refusing plain http to a non-loopback cloud issuer")
}

// ---- the AI access token ----

// verify checks an AI access token: ES256 under a key from the issuer's
// pinned JWKS, iss the issuer, aud holding <issuer>/ai, exp, the instance
// claim naming this instance, scope holding ai, a grant, and sub the
// expected account. It returns the expiry. Errors name the failed check,
// never the token.
func (s *CloudSource) verify(ctx context.Context, raw, sub string) (time.Time, error) {
	tok, err := jwt.Parse(raw, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return s.keys.key(ctx, kid)
	},
		jwt.WithValidMethods([]string{"ES256"}),
		jwt.WithIssuer(s.cfg.Issuer),
		jwt.WithAudience(s.cfg.Issuer+"/ai"),
		jwt.WithExpirationRequired(),
		jwt.WithTimeFunc(s.now),
	)
	if err != nil {
		return time.Time{}, fmt.Errorf("the access token does not verify: %s", jwtReason(err))
	}
	claims, _ := tok.Claims.(jwt.MapClaims)
	if inst, _ := claims["instance"].(string); inst != s.cfg.Instance {
		return time.Time{}, fmt.Errorf("the access token is for another instance")
	}
	scope, _ := claims["scope"].(string)
	if !containsField(scope, "ai") {
		return time.Time{}, fmt.Errorf("the access token has no ai scope")
	}
	if g, _ := claims["grant"].(string); g == "" {
		return time.Time{}, fmt.Errorf("the access token names no grant")
	}
	if got, _ := claims.GetSubject(); got != sub {
		return time.Time{}, fmt.Errorf("the access token is for another account than the one connecting")
	}
	exp, _ := claims.GetExpirationTime()
	return exp.Time, nil
}

func containsField(s, want string) bool {
	for _, f := range strings.Fields(s) {
		if f == want {
			return true
		}
	}
	return false
}

// jwtReason names which check a token failed, from golang-jwt's errors.
func jwtReason(err error) string {
	for _, c := range []struct {
		err    error
		reason string
	}{
		{jwt.ErrTokenMalformed, "malformed"},
		{jwt.ErrTokenSignatureInvalid, "bad signature"},
		{jwt.ErrTokenUnverifiable, "no usable key"},
		{jwt.ErrTokenInvalidIssuer, "wrong issuer"},
		{jwt.ErrTokenInvalidAudience, "wrong audience"},
		{jwt.ErrTokenRequiredClaimMissing, "no expiry"},
		{jwt.ErrTokenExpired, "expired"},
		{jwt.ErrTokenNotValidYet, "not valid yet"},
	} {
		if errors.Is(err, c.err) {
			return c.reason
		}
	}
	return "invalid"
}

// randomToken is 32 random bytes, base64url: a state or a PKCE verifier
// (43 characters).
func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
