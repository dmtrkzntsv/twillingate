package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// The spam checker's writes (spec §5.4). Each is one short transaction
// with no network I/O in it, and each is conditional: a claim takes only an
// unclaimed pending row within its deadline, and a verdict or an unchecked
// release lands only on a row still pending under the same claim and
// within the deadline, so a person's call, the sweep's give-up and a
// verdict that waited past the deadline all stand. spam_check='pending'
// is written as a literal so the idx_submissions_spam_pending partial index
// (migration 053) serves the scans.

// claimCandidatesSQL lists unclaimed pending rows with at least
// store.SpamClaimMinLeft to their deadline (received after now minus the
// deadline plus that margin), oldest first, with their form's description
// and expected fields.
const claimCandidatesSQL = `SELECT s.project_id, s.id, s.form, s.received_at, s.fields, s.pending_event,
	f.purpose, f.expected_fields
	FROM submissions s JOIN forms f ON f.project_id=s.project_id AND f.name=s.form
	WHERE s.spam_check='pending' AND s.spam_claimed_at IS NULL AND s.received_at > ?
	ORDER BY s.received_at, s.project_id, s.id LIMIT ?`

// claimSQL takes one row, only while nobody has.
const claimSQL = `UPDATE submissions SET spam_claimed_at=?
	WHERE project_id=? AND id=? AND spam_check='pending' AND spam_claimed_at IS NULL`

// The verdicts and the unchecked release: pending, the same claim, within
// the deadline (received_at after the cutoff).
const (
	applySpamSQL = `UPDATE submissions SET spam_at=?, spam_by='ai', spam_score=?, spam_check='done'
		WHERE project_id=? AND id=? AND spam_check='pending' AND spam_claimed_at=? AND received_at > ?`
	applyNotSpamSQL = `UPDATE submissions SET spam_score=?, spam_check='done'
		WHERE project_id=? AND id=? AND spam_check='pending' AND spam_claimed_at=? AND received_at > ?`
	releaseUncheckedSQL = `UPDATE submissions SET spam_check=NULL
		WHERE project_id=? AND id=? AND spam_check='pending' AND spam_claimed_at=? AND received_at > ?`
)

// The sweep: pending rows received at or before the cutoff, claimed or
// not, oldest first.
const (
	overdueChecksSQL = `SELECT project_id, id FROM submissions
		WHERE spam_check='pending' AND received_at <= ?
		ORDER BY received_at, project_id, id LIMIT ?`
	giveUpSQL = `UPDATE submissions SET spam_check='failed' WHERE project_id=? AND id=? AND spam_check='pending'`
)

// checkCutoff is the received_at at or before which a held row is past
// its deadline at now, as stored.
func checkCutoff(now time.Time) string { return fmtTime(now.Add(-store.SpamCheckDeadline)) }

// ClaimSpamCheck claims up to limit pending rows within their deadline,
// oldest first, in one transaction, and returns the ones it took with
// what the classifier is shown.
func (d *DB) ClaimSpamCheck(ctx context.Context, now time.Time, limit int) ([]store.ClaimedCheck, error) {
	var out []store.ClaimedCheck
	err := d.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, claimCandidatesSQL,
			fmtTime(now.Add(-store.SpamCheckDeadline+store.SpamClaimMinLeft)), limit)
		if err != nil {
			return err
		}
		var found []store.ClaimedCheck
		for rows.Next() {
			c, err := scanClaim(rows)
			if err != nil {
				rows.Close()
				return err
			}
			found = append(found, c)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		claimed := fmtTime(now)
		for _, c := range found {
			res, err := tx.ExecContext(ctx, claimSQL, claimed, c.ProjectID, c.ID)
			if err != nil {
				return fmt.Errorf("claim submission %s: %w", c.ID, err)
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n == 1 {
				c.ClaimedAt = now.UTC().Truncate(time.Second)
				out = append(out, c)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// scanClaim reads one claimCandidatesSQL row. The held event gives the
// page (its host and path), the referrer's host and the country; one that
// does not read leaves them empty, as unreadable expected fields leave
// those, and the row is still checked. Stored fields or a received_at that
// do not read set c.Err instead (naming the column, never its value): the
// row is claimed all the same, for the checker to release unchecked, so it
// neither fails the batch nor comes back every tick. (No attribution is
// read: a held row has none, AttributeSubmission skips it until released.)
func scanClaim(rows *sql.Rows) (store.ClaimedCheck, error) {
	var c store.ClaimedCheck
	var received, fields string
	var event, expected sql.NullString
	if err := rows.Scan(&c.ProjectID, &c.ID, &c.Form, &received, &fields, &event,
		&c.Purpose, &expected); err != nil {
		return c, err
	}
	var err error
	if c.ReceivedAt, err = time.Parse(tsFormat, received); err != nil {
		c.Err = fmt.Errorf("submission %s: received_at does not read", c.ID)
		return c, nil
	}
	if json.Unmarshal([]byte(fields), &c.Fields) != nil {
		c.Fields, c.Err = nil, fmt.Errorf("submission %s: stored fields do not read", c.ID)
		return c, nil
	}
	if expected.Valid && json.Unmarshal([]byte(expected.String), &c.ExpectedFields) != nil {
		c.ExpectedFields = nil
	}
	var ev store.Event
	if event.Valid && json.Unmarshal([]byte(event.String), &ev) == nil {
		c.Site, c.Page, c.Referrer, c.Country = ev.Host, ev.Path, ev.ReferrerSource, ev.Country
	}
	return c, nil
}

// ApplySpamVerdict writes v for c, conditionally, in one transaction; a
// not-spam verdict releases what the row owes in the same transaction.
func (d *DB) ApplySpamVerdict(ctx context.Context, c store.ClaimedCheck, v store.SpamVerdict, now time.Time) (bool, error) {
	var score any // NULL: not answered
	if v.Score != nil {
		score = *v.Score
	}
	var applied bool
	err := d.tx(ctx, func(tx *sql.Tx) error {
		var res sql.Result
		var err error
		if v.Spam {
			res, err = tx.ExecContext(ctx, applySpamSQL, fmtTime(now), score,
				c.ProjectID, c.ID, fmtTime(c.ClaimedAt), checkCutoff(now))
		} else {
			res, err = tx.ExecContext(ctx, applyNotSpamSQL, score,
				c.ProjectID, c.ID, fmtTime(c.ClaimedAt), checkCutoff(now))
		}
		if err != nil {
			return fmt.Errorf("spam verdict for submission %s: %w", c.ID, err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return err
		}
		applied = true
		if v.Spam {
			return nil
		}
		return d.releaseHeld(ctx, tx, c.ProjectID, []string{c.ID}, now)
	})
	if err != nil {
		return false, err
	}
	return applied, nil
}

// GiveUpSpamChecks settles up to limit overdue rows as failed and
// releases them, in one transaction.
func (d *DB) GiveUpSpamChecks(ctx context.Context, now time.Time, limit int) (int, error) {
	var given int
	err := d.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, overdueChecksSQL, checkCutoff(now), limit)
		if err != nil {
			return err
		}
		type key struct {
			project int64
			id      string
		}
		var due []key
		for rows.Next() {
			var k key
			if err := rows.Scan(&k.project, &k.id); err != nil {
				rows.Close()
				return err
			}
			due = append(due, k)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		for _, k := range due {
			res, err := tx.ExecContext(ctx, giveUpSQL, k.project, k.id)
			if err != nil {
				return fmt.Errorf("give up the spam check of submission %s: %w", k.id, err)
			}
			if n, err := res.RowsAffected(); err != nil {
				return err
			} else if n != 1 {
				continue
			}
			if err := d.releaseHeld(ctx, tx, k.project, []string{k.id}, now); err != nil {
				return err
			}
			given++
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return given, nil
}

// ReleaseUnchecked releases c with spam_check NULL, conditionally, in one
// transaction.
func (d *DB) ReleaseUnchecked(ctx context.Context, c store.ClaimedCheck, now time.Time) error {
	return d.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, releaseUncheckedSQL, c.ProjectID, c.ID, fmtTime(c.ClaimedAt), checkCutoff(now))
		if err != nil {
			return fmt.Errorf("release submission %s unchecked: %w", c.ID, err)
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return err
		}
		return d.releaseHeld(ctx, tx, c.ProjectID, []string{c.ID}, now)
	})
}

// ProjectSpamFilter reads a live project's spam_filter.
func (d *DB) ProjectSpamFilter(ctx context.Context, projectID int64) (bool, error) {
	var on bool
	err := d.db.QueryRowContext(ctx, `SELECT spam_filter FROM projects WHERE id=? AND archived_at IS NULL`,
		projectID).Scan(&on)
	if errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("project %d: %w", projectID, store.ErrNotFound)
	}
	return on, err
}
