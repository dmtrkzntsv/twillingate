package ai

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/config"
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
	GrantID      string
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
	RotateAIRefresh(ctx context.Context, gen int64, refresh, grant string, now time.Time) (bool, error)
	LeaseAIRedeem(ctx context.Context, now, until time.Time) (bool, error)
	ReleaseAIRedeem(ctx context.Context, until time.Time) error
	BreakAIConnection(ctx context.Context, gen int64, reason string, now time.Time) (bool, error)
	SetAIError(ctx context.Context, gen int64, msg string) error
	DisconnectAI(ctx context.Context) (Connection, error)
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
	// AttemptTTL is how long a connect attempt can be finished.
	AttemptTTL = 10 * time.Minute
	// HandoffTTL is how long the cloud's handoff code lives, and how long
	// this process remembers one it redeemed.
	HandoffTTL = 10 * time.Minute
	// handoffTimeout bounds a redemption, its check and install included;
	// redeemLease outlasts it, so the lease never ends under a redemption.
	handoffTimeout = 25 * time.Second
	redeemLease    = 30 * time.Second
	// handoffGrantType is the token endpoint's grant type for a handoff.
	handoffGrantType = "urn:twillingate:params:oauth:grant-type:ai-handoff"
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

	refreshed atomic.Bool // RefreshDaily has run once: later calls are the daily ones

	// handoffs are the codes this process redeemed (or is redeeming), by
	// sha256, for HandoffTTL: a second post of one answers as the first.
	hmu      sync.Mutex
	handoffs map[[32]byte]*handoffCall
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
	s := &CloudSource{cfg: cfg, st: st, http: &c, logger: logger, now: time.Now, sem: make(chan struct{}, 1),
		handoffs: map[[32]byte]*handoffCall{}}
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
		return "", refuse(ErrInvalid, "connecting AI needs a console user signed in through twillingate cloud; a static or API token cannot connect")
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
		ClientID: clientID, Generation: conn.Generation, ReturnTo: returnTo, ExpiresAt: now.Add(AttemptTTL)}, now); err != nil {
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
	revokeNew := func() { s.cleanup(func(ctx context.Context) { s.revoke(ctx, att.ClientID, tr.RefreshToken) }) }
	_, grant, err := s.verify(ctx, tr.AccessToken, sub)
	if err != nil {
		revokeNew()
		if errors.Is(err, errKeysUnavailable) {
			return "", refuse(ErrUnavailable, "the cloud's signing keys could not be read, try again: %v", err)
		}
		return "", refuse(ErrInvalid, "%v", err)
	}
	prev, ok, err := s.st.InstallAIConnection(ctx, att.Generation, Connection{Issuer: s.cfg.Issuer, Instance: s.cfg.Instance,
		ClientID: att.ClientID, Account: sub, RefreshToken: tr.RefreshToken, GrantID: grant, ConnectedAt: &now, RefreshedAt: &now})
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
		s.cleanup(func(ctx context.Context) { s.revoke(ctx, prev.ClientID, prev.RefreshToken) })
	}
	return att.ReturnTo, nil
}

// Disconnect clears the connection (a new generation, no credential, no
// attempts) and asks the cloud to revoke its grant, best effort: a
// credential made for another issuer is never sent.
func (s *CloudSource) Disconnect(ctx context.Context) error {
	prev, err := s.st.DisconnectAI(ctx)
	if err != nil {
		return err
	}
	s.drop()
	if s.sameCloud(prev) {
		s.cleanup(func(ctx context.Context) { s.revoke(ctx, prev.ClientID, prev.RefreshToken) })
	}
	s.logger.Info("ai disconnected from twillingate cloud", "generation", prev.Generation+1)
	return nil
}

// CloudStatus is the connection's state as the console shows it.
type CloudStatus struct {
	// Connected: the grant can be used (connected, not broken, made for
	// this cloud).
	Connected bool
	// Paused: connected, but the cloud is unreachable for now with no
	// access token still good, so Available is false and new submissions
	// are released unchecked until a refresh succeeds. Only the process
	// that refreshes (the checker's) can know it.
	Paused bool
	// Account is the account that granted it, also while broken.
	Account string
	// LastError is the connection's own last error.
	LastError string
}

// Status is the connection's state. A connection that cannot be read is
// an error, never "not connected".
func (s *CloudSource) Status(ctx context.Context) (CloudStatus, error) {
	c, err := s.st.AIConnection(ctx)
	if err != nil {
		return CloudStatus{}, fmt.Errorf("ai: reading the connection: %w", err)
	}
	if c.RefreshToken == "" || c.Issuer != s.cfg.Issuer || c.Instance != s.cfg.Instance {
		return CloudStatus{LastError: c.LastError}, nil
	}
	st := CloudStatus{Connected: s.usable(c), Account: c.Account, LastError: c.LastError}
	st.Paused = st.Connected && s.backingOff(c.Generation)
	return st, nil
}

// Available reports whether AI can be used now: a usable connection, as
// the database has it (the console may have changed it), that is not in a
// temporary-failure backoff without an access token still good. A cloud
// down for now is unavailable, so a submission is released at once rather
// than held for the give-up; the next successful refresh ends it.
func (s *CloudSource) Available() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	c, err := s.st.AIConnection(ctx)
	if err != nil || !s.usable(c) {
		return false
	}
	return !s.backingOff(c.Generation)
}

// backingOff reports whether generation gen is in a temporary-failure
// backoff with no access token still good for it.
func (s *CloudSource) backingOff(gen int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if s.tok.value != "" && s.tok.gen == gen && s.tok.exp.Sub(now) > tokenMinLeft {
		return false
	}
	return s.retryErr != nil && s.retryGen == gen && now.Before(s.retryAt)
}

// RefreshDaily refreshes a usable connection once, whatever its access
// token's age, so a quiet instance stays inside the cloud's idle limit,
// and deletes expired attempts.
func (s *CloudSource) RefreshDaily(ctx context.Context) {
	if _, err := s.st.DeleteExpiredAIAttempts(ctx, s.now()); err != nil {
		s.logger.Error("ai: deleting expired connect attempts", "error", err)
	}
	// The first call after start is the catch-up pass at boot.
	when := "daily"
	if s.refreshed.CompareAndSwap(false, true) {
		when = "boot"
	}
	if _, err := s.token(ctx, true); err != nil && !errors.Is(err, ErrNotConnected) {
		// A temporary failure was already logged as such; the rest is a fault.
		if IsTemporary(err) {
			s.logger.Warn("ai: cloud refresh failed", "when", when, "error", err)
		} else {
			s.logger.Error("ai: cloud refresh failed", "when", when, "error", err)
		}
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
	received := s.now()
	var oe *oauthError
	switch {
	case errors.As(err, &oe) && breaks(oe.Code):
		reason := fmt.Sprintf("twillingate cloud refused the grant (%s): it was revoked, expired or replayed, the account is no longer a member, or the client or instance is gone", oe.Code)
		s.breakAt(ctx, gen, reason)
		return "", ErrNotConnected
	case err != nil:
		return "", s.temporary(ctx, gen, fmt.Sprintf("refreshing the AI connection: %v", err))
	}
	// Checked first, so the rotation stores the grant id it names; a token
	// that fails its checks is still rotated (the old refresh token is
	// spent), and not used.
	exp, grant, verr := s.verify(ctx, tr.AccessToken, conn.Account)
	ok, err := s.rotate(ctx, gen, tr.RefreshToken, grant)
	if err != nil {
		// The cloud has rotated and the new token cannot be kept: the
		// stored one is spent, so the grant is lost. Revoke it rather than
		// leave it live and unreachable, and say so.
		s.cleanup(func(ctx context.Context) {
			s.revoke(ctx, conn.ClientID, tr.RefreshToken)
			s.breakAt(ctx, gen, "the rotated refresh token could not be stored, so the grant was given up")
		})
		return "", fmt.Errorf("ai: storing the rotated refresh token: %w", err)
	}
	if !ok {
		// The connection moved on meanwhile: this grant is no longer it.
		s.cleanup(func(ctx context.Context) { s.revoke(ctx, conn.ClientID, tr.RefreshToken) })
		return "", ErrNotConnected
	}
	if verr != nil {
		return "", s.temporary(ctx, gen, fmt.Sprintf("the refreshed access token failed its checks: %v", verr))
	}
	// The token's life as this clock counts it, from the answer's
	// expires_in: a clock out of step with the cloud's must not keep a
	// token past its end and have the proxy refuse it.
	if tr.ExpiresIn > 0 {
		exp = received.Add(time.Duration(tr.ExpiresIn) * time.Second)
	}
	s.mu.Lock()
	s.tok, s.retryErr = cachedToken{value: tr.AccessToken, gen: gen, exp: exp}, nil
	s.mu.Unlock()
	return tr.AccessToken, nil
}

// rotate stores a rotated refresh token, trying a failed write again a
// few times (the write is idempotent): losing it loses the grant.
func (s *CloudSource) rotate(ctx context.Context, gen int64, refresh, grant string) (bool, error) {
	var err error
	for try := range rotateTries {
		var ok bool
		if ok, err = s.st.RotateAIRefresh(ctx, gen, refresh, grant, s.now()); err == nil {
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
	err := &temporaryError{msg: msg}
	// A cached access token still good is kept: a failed daily refresh
	// must not take away one the checks can use.
	s.mu.Lock()
	s.retryGen, s.retryAt, s.retryErr = gen, s.now().Add(retryAfter), err
	s.mu.Unlock()
	return err
}

// temporaryError is a failure that heals by itself. It reads as its
// message once and still answers errors.As for the 503 the checker pauses on.
type temporaryError struct{ msg string }

func (e *temporaryError) Error() string { return "ai: " + e.msg }
func (e *temporaryError) Unwrap() error {
	return &HTTPError{Status: http.StatusServiceUnavailable, Type: "temporarily_unavailable"}
}

// IsTemporary reports a failure to reach the cloud that heals by itself.
func IsTemporary(err error) bool {
	var te *temporaryError
	return errors.As(err, &te)
}

// breaks reports the token endpoint's refusals that never heal without a
// reconnect: the grant (revoked, expired, replayed, the account no longer a
// member), the client or the instance is gone.
func breaks(code string) bool {
	return code == "invalid_grant" || code == "invalid_client" || code == "invalid_target"
}

// cleanup runs fn, the clean-up after a failure (a revoke, a break), on a
// context of its own: the request's may have run out by then.
func (s *CloudSource) cleanup(fn func(ctx context.Context)) {
	ctx, cancel := context.WithTimeout(context.Background(), cloudTimeout)
	defer cancel()
	fn(ctx)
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
	s.cleanup(func(ctx context.Context) {
		s.breakAt(ctx, gen, "twillingate cloud refused the access token (invalid_token): the grant was revoked or the account is no longer a member")
	})
}

// ---- console: the handoff from the owner's sign-in (spec §6.1) ----

// handoffCall is one code's redemption: done closes once installed and
// err are set; sub is the caller who posted it.
type handoffCall struct {
	sub       string
	at        time.Time
	done      chan struct{}
	installed bool
	err       error
}

// Handoff redeems the ai_handoff code the cloud put in sub's console
// sign-in and installs the grant, unless the connection is usable and
// holds liveGrant, the grant the cloud says is live for the instance
// (declined: false, nil). Redemptions take the lease in the store, so one
// runs at a time across processes; a second while it is held is
// ErrConflict, sent nowhere. A code this process redeemed answers its
// first outcome for HandoffTTL, but for a temporary failure, which a
// retry may get past. Refusals: ErrInvalid (no caller, a code the cloud
// refused, a token that fails its checks), ErrConflict (the lease is held,
// or the connection changed meanwhile: the cloud replaces the grant at the
// next redemption, so nothing is revoked), ErrUnavailable (try again).
func (s *CloudSource) Handoff(ctx context.Context, sub, code, liveGrant string) (bool, error) {
	if sub == "" {
		return false, refuse(ErrInvalid, "the AI handoff needs a console user signed in through twillingate cloud; a static or API token cannot take it")
	}
	if code == "" {
		return false, refuse(ErrInvalid, "code is required")
	}
	key := sha256.Sum256([]byte(code))
	s.hmu.Lock()
	now := s.now()
	for k, c := range s.handoffs {
		if now.Sub(c.at) > HandoffTTL && closed(c.done) {
			delete(s.handoffs, k)
		}
	}
	if c, ok := s.handoffs[key]; ok {
		s.hmu.Unlock()
		if c.sub != sub {
			return false, refuse(ErrInvalid, "this handoff belongs to another account's sign-in")
		}
		select {
		case <-c.done:
			return c.installed, c.err
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	c := &handoffCall{sub: sub, at: now, done: make(chan struct{})}
	s.handoffs[key] = c
	s.hmu.Unlock()

	// From the redemption on the cloud holds a grant: finish whatever the
	// caller does.
	hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), handoffTimeout)
	c.installed, c.err = s.handoff(hctx, sub, code, liveGrant)
	cancel()
	if c.err != nil && !errors.Is(c.err, ErrInvalid) && !errors.Is(c.err, ErrConflict) {
		s.hmu.Lock()
		delete(s.handoffs, key)
		s.hmu.Unlock()
	}
	close(c.done)
	return c.installed, c.err
}

func closed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (s *CloudSource) handoff(ctx context.Context, sub, code, liveGrant string) (bool, error) {
	conn, err := s.st.AIConnection(ctx)
	if err != nil {
		return false, fmt.Errorf("ai: reading the connection: %w", err)
	}
	if s.usable(conn) && conn.GrantID != "" && conn.GrantID == liveGrant {
		return false, nil
	}
	now := s.now()
	until := now.Add(redeemLease)
	leased, err := s.st.LeaseAIRedeem(ctx, now, until)
	if err != nil {
		return false, fmt.Errorf("ai: taking the redeem lease: %w", err)
	}
	if !leased {
		return false, refuse(ErrConflict, "another sign-in's AI handoff is being redeemed")
	}
	defer s.cleanup(func(ctx context.Context) {
		if err := s.st.ReleaseAIRedeem(ctx, until); err != nil {
			s.logger.Error("ai: releasing the redeem lease", "error", err)
		}
	})
	// The generation to install on, read under the lease.
	if conn, err = s.st.AIConnection(ctx); err != nil {
		return false, fmt.Errorf("ai: reading the connection: %w", err)
	}
	tr, err := s.tokenRequest(ctx, url.Values{
		"grant_type": {handoffGrantType},
		"code":       {code},
		"resource":   {s.cfg.Origin},
	})
	received := s.now()
	if err != nil {
		var oe *oauthError
		if errors.As(err, &oe) && !oe.temporary() {
			return false, refuse(ErrInvalid, "twillingate cloud refused the AI handoff (%s)", oe.Code)
		}
		return false, refuse(ErrUnavailable, "twillingate cloud did not redeem the AI handoff, try again: %v", err)
	}
	if tr.ClientID == "" {
		return false, refuse(ErrInvalid, "twillingate cloud's answer to the AI handoff names no client_id")
	}
	exp, grant, err := s.verify(ctx, tr.AccessToken, sub)
	if err != nil {
		// A grant that fails its checks is not left live.
		s.cleanup(func(ctx context.Context) { s.revoke(ctx, tr.ClientID, tr.RefreshToken) })
		if errors.Is(err, errKeysUnavailable) {
			return false, refuse(ErrUnavailable, "the cloud's signing keys could not be read, try again: %v", err)
		}
		return false, refuse(ErrInvalid, "%v", err)
	}
	_, ok, err := s.st.InstallAIConnection(ctx, conn.Generation, Connection{Issuer: s.cfg.Issuer, Instance: s.cfg.Instance,
		ClientID: tr.ClientID, Account: sub, RefreshToken: tr.RefreshToken, GrantID: grant, ConnectedAt: &received, RefreshedAt: &received})
	if err != nil {
		s.cleanup(func(ctx context.Context) { s.revoke(ctx, tr.ClientID, tr.RefreshToken) })
		return false, fmt.Errorf("ai: installing the connection: %w", err)
	}
	if !ok {
		return false, refuse(ErrConflict, "the AI connection changed while this handoff was redeemed")
	}
	// Kept for the checks this process makes, as a refresh would.
	if tr.ExpiresIn > 0 {
		exp = received.Add(time.Duration(tr.ExpiresIn) * time.Second)
	}
	s.mu.Lock()
	s.tok, s.retryErr = cachedToken{value: tr.AccessToken, gen: conn.Generation + 1, exp: exp}, nil
	s.mu.Unlock()
	s.logger.Info("ai connected to twillingate cloud by the owner's sign-in", "generation", conn.Generation+1, "account", sub)
	return true, nil
}
