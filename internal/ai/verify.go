package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// verify checks an AI access token: ES256 under a key from the issuer's
// pinned JWKS, iss the issuer, aud holding <issuer>/ai, exp, the instance
// claim naming this instance, scope holding ai, a grant, and sub the
// expected account. It returns the expiry and the grant. Errors name the
// failed check, never the token.
func (s *CloudSource) verify(ctx context.Context, raw, sub string) (time.Time, string, error) {
	tok, err := jwt.Parse(raw, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return s.keys.key(ctx, kid)
	},
		jwt.WithValidMethods([]string{"ES256"}),
		jwt.WithIssuer(s.cfg.Issuer),
		jwt.WithAudience(s.cfg.Issuer+"/ai"),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(verifyLeeway),
		jwt.WithTimeFunc(s.now),
	)
	if errors.Is(err, errKeysUnavailable) {
		return time.Time{}, "", errKeysUnavailable
	}
	if err != nil {
		return time.Time{}, "", fmt.Errorf("the access token does not verify: %s", jwtReason(err))
	}
	claims, _ := tok.Claims.(jwt.MapClaims)
	if inst, _ := claims["instance"].(string); inst != s.cfg.Instance {
		return time.Time{}, "", fmt.Errorf("the access token is for another instance")
	}
	scope, _ := claims["scope"].(string)
	if !containsField(scope, "ai") {
		return time.Time{}, "", fmt.Errorf("the access token has no ai scope")
	}
	grant, _ := claims["grant"].(string)
	if grant == "" {
		return time.Time{}, "", fmt.Errorf("the access token names no grant")
	}
	if got, _ := claims.GetSubject(); got != sub {
		return time.Time{}, "", fmt.Errorf("the access token is for another account than the one connecting")
	}
	exp, _ := claims.GetExpirationTime()
	return exp.Time, grant, nil
}

// verifyLeeway admits a clock a little out of step with the cloud's when
// checking exp, iat and nbf.
const verifyLeeway = time.Minute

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
