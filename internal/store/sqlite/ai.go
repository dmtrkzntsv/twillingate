package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// The cloud AI connection (migration 054, spec §6.1). Every write that the
// console and the checker process can race on is conditional on the
// connection's generation, which only an install or a disconnect moves.

const aiConnectionSQL = `SELECT generation, issuer, instance, client_id, account, refresh_token, grant_id,
	connected_at, refreshed_at, broken_at, last_error FROM ai_connection WHERE id=1`

const (
	aiInstallSQL = `INSERT INTO ai_connection (id, generation, issuer, instance, client_id, account,
		refresh_token, grant_id, connected_at, refreshed_at, broken_at, last_error)
		VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, '')
		ON CONFLICT(id) DO UPDATE SET generation=excluded.generation, issuer=excluded.issuer,
		instance=excluded.instance, client_id=excluded.client_id, account=excluded.account,
		refresh_token=excluded.refresh_token, grant_id=excluded.grant_id, connected_at=excluded.connected_at,
		refreshed_at=excluded.refreshed_at, broken_at=NULL, last_error=''`
	aiRotateSQL = `UPDATE ai_connection SET refresh_token=?, grant_id=COALESCE(NULLIF(?, ''), grant_id),
		refreshed_at=?, last_error=''
		WHERE id=1 AND generation=? AND refresh_token IS NOT NULL AND broken_at IS NULL`
	aiBreakSQL = `UPDATE ai_connection SET broken_at=?, last_error=?
		WHERE id=1 AND generation=? AND refresh_token IS NOT NULL AND broken_at IS NULL`
	aiSetErrorSQL   = `UPDATE ai_connection SET last_error=? WHERE id=1 AND generation=? AND broken_at IS NULL`
	aiDisconnectSQL = `INSERT INTO ai_connection (id, generation) VALUES (1, 1)
		ON CONFLICT(id) DO UPDATE SET generation=generation+1, account='', refresh_token=NULL,
		connected_at=NULL, refreshed_at=NULL, broken_at=NULL, last_error=''`
	aiDeleteAttemptsSQL = `DELETE FROM ai_connect_attempts`
	aiAddAttemptSQL     = `INSERT INTO ai_connect_attempts (state, verifier, sub, issuer, client_id, generation, return_to, expires_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`
	aiTakeAttemptSQL = `DELETE FROM ai_connect_attempts WHERE state=? AND sub=? AND expires_at > ?
		RETURNING state, verifier, sub, issuer, client_id, generation, return_to, expires_at`
	aiExpireAttemptsSQL = `DELETE FROM ai_connect_attempts WHERE expires_at <= ?`
	// The lease row is made at generation 0, not connected: an install
	// from the zero value still lands on it.
	aiLeaseSQL = `INSERT INTO ai_connection (id, generation, redeeming_until) VALUES (1, 0, ?)
		ON CONFLICT(id) DO UPDATE SET redeeming_until=excluded.redeeming_until
		WHERE redeeming_until IS NULL OR redeeming_until <= ?`
	aiReleaseSQL = `UPDATE ai_connection SET redeeming_until=NULL WHERE id=1 AND redeeming_until=?`
)

// AIConnection reads the connection, the zero value when there is none.
func (d *DB) AIConnection(ctx context.Context) (store.AIConnection, error) {
	return readAIConnection(ctx, d.db.QueryRowContext(ctx, aiConnectionSQL))
}

func readAIConnection(_ context.Context, row rowScanner) (store.AIConnection, error) {
	var c store.AIConnection
	var refresh, connected, refreshed, broken sql.NullString
	err := row.Scan(&c.Generation, &c.Issuer, &c.Instance, &c.ClientID, &c.Account, &refresh, &c.GrantID,
		&connected, &refreshed, &broken, &c.LastError)
	if errors.Is(err, sql.ErrNoRows) {
		return store.AIConnection{}, nil
	}
	if err != nil {
		return store.AIConnection{}, err
	}
	c.RefreshToken = refresh.String
	for _, t := range []struct {
		src sql.NullString
		dst **time.Time
	}{{connected, &c.ConnectedAt}, {refreshed, &c.RefreshedAt}, {broken, &c.BrokenAt}} {
		if !t.src.Valid {
			continue
		}
		v, err := time.Parse(tsFormat, t.src.String)
		if err != nil {
			return store.AIConnection{}, fmt.Errorf("ai_connection: a time does not read")
		}
		*t.dst = &v
	}
	return c, nil
}

// AddAIAttempt stores a, deleting the attempts expired at now first.
func (d *DB) AddAIAttempt(ctx context.Context, a store.AIAttempt, now time.Time) error {
	return d.tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, aiExpireAttemptsSQL, fmtTime(now)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, aiAddAttemptSQL, a.State, a.Verifier, a.Sub, a.Issuer, a.ClientID,
			a.Generation, a.ReturnTo, fmtTime(a.ExpiresAt))
		return err
	})
}

// TakeAIAttempt deletes and returns the attempt named state when sub
// started it and it is unexpired at now. Another caller's attempt is left
// in place, so a stranger posting its state cannot spend it.
func (d *DB) TakeAIAttempt(ctx context.Context, state, sub string, now time.Time) (store.AIAttempt, bool, error) {
	var a store.AIAttempt
	var expires string
	err := d.db.QueryRowContext(ctx, aiTakeAttemptSQL, state, sub, fmtTime(now)).Scan(
		&a.State, &a.Verifier, &a.Sub, &a.Issuer, &a.ClientID, &a.Generation, &a.ReturnTo, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return store.AIAttempt{}, false, nil
	}
	if err != nil {
		return store.AIAttempt{}, false, err
	}
	if a.ExpiresAt, err = time.Parse(tsFormat, expires); err != nil {
		return store.AIAttempt{}, false, fmt.Errorf("ai_connect_attempts: expires_at does not read")
	}
	return a, true, nil
}

// DeleteExpiredAIAttempts deletes the attempts expired at now.
func (d *DB) DeleteExpiredAIAttempts(ctx context.Context, now time.Time) (int, error) {
	res, err := d.db.ExecContext(ctx, aiExpireAttemptsSQL, fmtTime(now))
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	return int(n), err
}

// InstallAIConnection writes c at generation gen+1 while the generation is
// gen, and returns what it replaced.
func (d *DB) InstallAIConnection(ctx context.Context, gen int64, c store.AIConnection) (store.AIConnection, bool, error) {
	var prev store.AIConnection
	ok := false
	err := d.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if prev, err = readAIConnection(ctx, tx.QueryRowContext(ctx, aiConnectionSQL)); err != nil {
			return err
		}
		if prev.Generation != gen {
			return nil
		}
		if _, err := tx.ExecContext(ctx, aiInstallSQL, gen+1, c.Issuer, c.Instance, c.ClientID, c.Account,
			c.RefreshToken, c.GrantID, nullTime(c.ConnectedAt), nullTime(c.RefreshedAt)); err != nil {
			return err
		}
		ok = true
		return nil
	})
	if err != nil || !ok {
		return store.AIConnection{}, false, err
	}
	return prev, true, nil
}

// RotateAIRefresh stores refresh, and grant unless it is empty, while the
// connection is at gen, connected and not broken.
func (d *DB) RotateAIRefresh(ctx context.Context, gen int64, refresh, grant string, now time.Time) (bool, error) {
	res, err := d.db.ExecContext(ctx, aiRotateSQL, refresh, grant, fmtTime(now), gen)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// BreakAIConnection marks the connection at gen broken and, on that
// transition, notifies ai_disconnected in the same transaction.
func (d *DB) BreakAIConnection(ctx context.Context, gen int64, reason string, now time.Time) (bool, error) {
	broke := false
	err := d.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, aiBreakSQL, fmtTime(now), reason, gen)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return err
		}
		if _, err := insertNotification(ctx, tx, store.NewNotification{Type: store.NotifyAIDisconnected,
			Fields: map[string]string{"reason": reason}, At: now}); err != nil {
			return err
		}
		broke = true
		return nil
	})
	return broke && err == nil, err
}

// SetAIError records msg as the last error while the connection is at gen
// and not broken (a broken one keeps the reason it broke).
func (d *DB) SetAIError(ctx context.Context, gen int64, msg string) error {
	_, err := d.db.ExecContext(ctx, aiSetErrorSQL, msg, gen)
	return err
}

// DisconnectAI clears the credential, bumps the generation (making the row
// when there is none) and deletes every attempt; it returns what it cleared.
func (d *DB) DisconnectAI(ctx context.Context) (store.AIConnection, error) {
	var prev store.AIConnection
	err := d.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if prev, err = readAIConnection(ctx, tx.QueryRowContext(ctx, aiConnectionSQL)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, aiDisconnectSQL); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, aiDeleteAttemptsSQL)
		return err
	})
	if err != nil {
		return store.AIConnection{}, err
	}
	return prev, nil
}

// LeaseAIRedeem takes the redeem lease until until when none is held at
// now, making the row (generation 0, not connected) when there is none.
func (d *DB) LeaseAIRedeem(ctx context.Context, now, until time.Time) (bool, error) {
	res, err := d.db.ExecContext(ctx, aiLeaseSQL, fmtTime(until), fmtTime(now))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ReleaseAIRedeem clears the lease taken until until, and no other.
func (d *DB) ReleaseAIRedeem(ctx context.Context, until time.Time) error {
	_, err := d.db.ExecContext(ctx, aiReleaseSQL, fmtTime(until))
	return err
}
