package ai

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/dmtrkzntsv/twillingate/internal/config"
)

// The OAuth transport to the cloud issuer: registration, the token
// endpoint (code exchange, handoff redemption and refresh), revocation, and the requests under
// them, which follow no redirect and go over plain http only where allowed.

type tokenReply struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"` // seconds; 0 when absent
	ClientID     string `json:"client_id"`  // the handoff's answer: the AI client the grant belongs to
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

// randomToken is 32 random bytes, base64url: a state or a PKCE verifier
// (43 characters).
func randomToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
