package store

import "time"

// AIConnection is the one row of ai_connection (spec §6.1): the instance's
// grant to the twillingate cloud's AI proxy. Generation moves on every
// install, so a write prepared against an older one lands nowhere.
// RefreshToken "" means not connected; BrokenAt set means the cloud
// refused the grant and AI stays off until the owner's next console
// sign-in hands a new one over.
type AIConnection struct {
	Generation   int64
	Issuer       string // the cloud the grant is from
	Instance     string // this instance's name at the cloud
	ClientID     string // the public client the grant belongs to
	Account      string // the cloud account (sub) that granted it
	RefreshToken string
	GrantID      string // the cloud's id of the grant: the grant claim of its last access token
	ConnectedAt  *time.Time
	RefreshedAt  *time.Time
	BrokenAt     *time.Time
	LastError    string
}
