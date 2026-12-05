package store

import "time"

// AIConnection is the one row of ai_connection (spec §6.1): the instance's
// grant to the twillingate cloud's AI proxy. Generation moves on every
// install and disconnect, so a write prepared against an older one lands
// nowhere. RefreshToken "" means not connected; BrokenAt set means the
// cloud refused the grant and AI stays off until a reconnect.
type AIConnection struct {
	Generation   int64
	Issuer       string // the cloud the grant is from
	Instance     string // this instance's name at the cloud
	ClientID     string // the public client the grant belongs to
	Account      string // the cloud account (sub) that granted it
	RefreshToken string
	ConnectedAt  *time.Time
	RefreshedAt  *time.Time
	BrokenAt     *time.Time
	LastError    string
}

// AIAttempt is a row of ai_connect_attempts: one Connect started in the
// console, single use, until ExpiresAt. Generation is the connection's at
// the start; the install is conditional on it.
type AIAttempt struct {
	State      string
	Verifier   string // the PKCE verifier
	Sub        string // the console caller who started it
	Issuer     string
	ClientID   string
	Generation int64
	ReturnTo   string // the console page to come back to
	ExpiresAt  time.Time
}

// AIAttemptTTL is how long a connect attempt can be finished.
const AIAttemptTTL = 10 * time.Minute
