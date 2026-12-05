package ai

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"sync"
	"time"
)

// keysRefetch is how often an unknown key id may refetch the JWKS.
const keysRefetch = time.Minute

// errKeysUnavailable: the JWKS could not be fetched or read, so a token
// could not be checked at all (not a token that failed its checks).
var errKeysUnavailable = errors.New("the cloud's signing keys could not be read")

// cloudKeys caches the cloud issuer's P-256 signing keys from its pinned
// JWKS URL (never discovered from metadata), refetching for a key id it
// does not hold at most once a minute.
type cloudKeys struct {
	url string
	get func(ctx context.Context, url string) (int, []byte, error)

	mu        sync.Mutex
	keys      map[string]*ecdsa.PublicKey
	lastFetch time.Time
}

func (k *cloudKeys) key(ctx context.Context, kid string) (any, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if key, ok := k.keys[kid]; ok {
		return key, nil
	}
	if !k.lastFetch.IsZero() && time.Since(k.lastFetch) < keysRefetch {
		return nil, fmt.Errorf("unknown key id")
	}
	if err := k.fetch(ctx); err != nil {
		return nil, fmt.Errorf("%w: %v", errKeysUnavailable, err)
	}
	if key, ok := k.keys[kid]; ok {
		return key, nil
	}
	return nil, fmt.Errorf("unknown key id")
}

func (k *cloudKeys) fetch(ctx context.Context) error {
	status, raw, err := k.get(ctx, k.url)
	if err != nil {
		return fmt.Errorf("jwks: %v", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("jwks: HTTP %d", status)
	}
	var doc struct {
		Keys []struct{ Kty, Kid, Crv, X, Y string } `json:"keys"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("jwks: does not parse")
	}
	keys := map[string]*ecdsa.PublicKey{}
	for _, j := range doc.Keys {
		if j.Kty != "EC" || j.Crv != "P-256" {
			continue
		}
		x, errX := base64.RawURLEncoding.DecodeString(j.X)
		y, errY := base64.RawURLEncoding.DecodeString(j.Y)
		if errX != nil || errY != nil {
			continue
		}
		pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		if !pub.Curve.IsOnCurve(pub.X, pub.Y) {
			continue
		}
		keys[j.Kid] = pub
	}
	k.keys, k.lastFetch = keys, time.Now()
	return nil
}
