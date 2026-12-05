// Package sqlite provides SQLite backend for the store interface.
// Registry row access (managed-config spec §3). Every write bumps
// meta.config_version and inserts its audit row in the same transaction,
// which is what lets other processes notice changes by polling one row.
package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/dmtrkzntsv/twillingate/internal/shared/sortkey"
	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// auditAndBump is audit for a managed-config write: it also bumps
// meta.config_version, which other processes poll to reload the registry.
func auditAndBump(ctx context.Context, tx *sql.Tx, a store.AuditEntry) error {
	if err := audit(ctx, tx, a); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx,
		`UPDATE meta SET value = CAST(CAST(value AS INTEGER) + 1 AS TEXT)
		 WHERE key = 'config_version'`)
	return err
}

func (d *DB) ConfigVersion(ctx context.Context) (int64, error) {
	var v int64
	err := d.db.QueryRowContext(ctx,
		`SELECT CAST(value AS INTEGER) FROM meta WHERE key='config_version'`).Scan(&v)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return v, err
}

func (d *DB) LoadRegistry(ctx context.Context) ([]store.RegistryProject, []store.RegistryKey, error) {
	// archived_at is stored as datetime('now') writes it (see purge.go);
	// it is read as RFC 3339, the form every other archived_at takes.
	rows, err := d.db.QueryContext(ctx, `SELECT p.id, p.name,
		p.allowed_origins,
		p.archived_at IS NOT NULL,
		COALESCE(strftime('%Y-%m-%dT%H:%M:%SZ', p.archived_at), ''), p.sort_key, p.spam_filter
		FROM projects p ORDER BY p.sort_key, p.id`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var ps []store.RegistryProject
	for rows.Next() {
		var p store.RegistryProject
		var spamFilter bool
		if err := rows.Scan(&p.ID, &p.Name,
			&p.AllowedOrigins, &p.Archived, &p.ArchivedAt, &p.SortKey, &spamFilter); err != nil {
			return nil, nil, err
		}
		p.SpamFilter = &spamFilter
		ps = append(ps, p)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	krows, err := d.db.QueryContext(ctx, `SELECT key, project_id, label,
		disabled_at IS NOT NULL FROM ingest_keys ORDER BY project_id, label`)
	if err != nil {
		return nil, nil, err
	}
	defer krows.Close()
	var ks []store.RegistryKey
	for krows.Next() {
		var k store.RegistryKey
		if err := krows.Scan(&k.Key, &k.ProjectID, &k.Label, &k.Disabled); err != nil {
			return nil, nil, err
		}
		ks = append(ks, k)
	}
	return ks2(ps, ks, krows.Err())
}

// ks2 keeps the happy-path return on one line above.
func ks2(ps []store.RegistryProject, ks []store.RegistryKey, err error) ([]store.RegistryProject, []store.RegistryKey, error) {
	if err != nil {
		return nil, nil, err
	}
	return ps, ks, nil
}

// CreateProject lets SQLite assign the id and returns it. The project
// comes last in the order (insertProject). The audit subject
// is the new id, written here because only the store knows it.
func (d *DB) CreateProject(ctx context.Context, p store.RegistryProject, a store.AuditEntry) (int64, error) {
	var id int64
	err := d.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if id, err = insertProject(ctx, tx, p); err != nil {
			return err
		}
		a.Subject = strconv.FormatInt(id, 10)
		return auditAndBump(ctx, tx, a)
	})
	return id, err
}

// CreateProjectWithKey creates a project and its first ingest key in one
// transaction: if the key cannot be inserted, the project is not created
// either, so a retry does not collide with a keyless leftover. k.ProjectID
// and both audit subjects are filled from the id SQLite assigns.
func (d *DB) CreateProjectWithKey(ctx context.Context, p store.RegistryProject, k store.RegistryKey, projectAudit, keyAudit store.AuditEntry) (int64, error) {
	var id int64
	err := d.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if id, err = insertProject(ctx, tx, p); err != nil {
			return err
		}
		projectAudit.Subject = strconv.FormatInt(id, 10)
		if err := auditAndBump(ctx, tx, projectAudit); err != nil {
			return err
		}
		k.ProjectID = id
		if err := insertKey(ctx, tx, k); err != nil {
			return err
		}
		keyAudit.Subject = keySubject(id, k.Label)
		return auditAndBump(ctx, tx, keyAudit)
	})
	return id, err
}

// keySubject is the audit_log subject for a key: "<project id>/<label>".
func keySubject(projectID int64, label string) string {
	return strconv.FormatInt(projectID, 10) + "/" + label
}

// insertProject gives the project the sort key after the largest, read in
// the same transaction, so it comes last.
func insertProject(ctx context.Context, tx *sql.Tx, p store.RegistryProject) (int64, error) {
	var last string
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_key), '') FROM projects`).Scan(&last); err != nil {
		return 0, err
	}
	key, err := sortkey.Between(last, "")
	if err != nil {
		return 0, fmt.Errorf("create project %q: %w", p.Name, err)
	}
	// A nil SpamFilter inserts NULL, which COALESCE turns into the
	// column's default (on).
	res, err := tx.ExecContext(ctx, `INSERT INTO projects
		(name, allowed_origins, sort_key, spam_filter) VALUES (?,?,?,COALESCE(?,1))`,
		p.Name, p.AllowedOrigins, key, p.SpamFilter)
	if err != nil {
		return 0, fmt.Errorf("create project %q: %w", p.Name, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, nil
}

func (d *DB) UpdateProject(ctx context.Context, p store.RegistryProject, a store.AuditEntry) error {
	return d.tx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE projects SET name=?,
			allowed_origins=?, spam_filter=COALESCE(?, spam_filter) WHERE id=?`,
			p.Name, p.AllowedOrigins, p.SpamFilter, p.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("update project: unknown id %d: %w", p.ID, store.ErrNotFound)
		}
		if p.MonitorOrigins != nil {
			if err := removeMonitorsOffOrigins(ctx, tx, p.ID, p.MonitorOrigins, a); err != nil {
				return err
			}
		}
		return auditAndBump(ctx, tx, a)
	})
}

func (d *DB) SetProjectArchived(ctx context.Context, id int64, archived bool, a store.AuditEntry) error {
	return d.tx(ctx, func(tx *sql.Tx) error {
		q := `UPDATE projects SET archived_at=datetime('now') WHERE id=? AND archived_at IS NULL`
		if !archived {
			q = `UPDATE projects SET archived_at=NULL WHERE id=?`
		}
		res, err := tx.ExecContext(ctx, q, id)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			// Archiving an archived project is a no-op, either way on an
			// unknown id an error; check existence to distinguish. (A
			// restore matches every existing id, so only an unknown one
			// gets here.)
			var c int
			if err := tx.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM projects WHERE id=?`, id).Scan(&c); err != nil {
				return err
			}
			if c == 0 {
				return fmt.Errorf("unknown project %d: %w", id, store.ErrNotFound)
			}
		}
		if archived {
			// The runner skips archived projects; a request pending on one
			// would never finish.
			if err := finishPendingChecks(ctx, tx, id, ""); err != nil {
				return err
			}
			// Its alerts start again from pending at a new revision now,
			// not at the runner's next tick: a restore before it would
			// otherwise resume them as they were, and the tracker keep
			// their states.
			if n > 0 {
				if err := resetProjectAlerts(ctx, tx, id); err != nil {
					return err
				}
			}
		}
		return auditAndBump(ctx, tx, a)
	})
}

// SetProjectSortKeys writes the given keys in one transaction. Every id
// must exist: an unknown one leaves every key untouched.
func (d *DB) SetProjectSortKeys(ctx context.Context, keys []store.ProjectSortKey, a store.AuditEntry) error {
	return d.tx(ctx, func(tx *sql.Tx) error {
		for _, k := range keys {
			res, err := tx.ExecContext(ctx, `UPDATE projects SET sort_key = ? WHERE id = ?`, k.SortKey, k.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return fmt.Errorf("project order: unknown project %d: %w", k.ID, store.ErrNotFound)
			}
		}
		return auditAndBump(ctx, tx, a)
	})
}

func (d *DB) InsertIngestKey(ctx context.Context, k store.RegistryKey, a store.AuditEntry) error {
	return d.tx(ctx, func(tx *sql.Tx) error {
		if err := insertKey(ctx, tx, k); err != nil {
			return err
		}
		return auditAndBump(ctx, tx, a)
	})
}

// insertKey relies on UNIQUE (project_id, label): the constraint error is
// mapped to store.ErrConflict rather than pre-checked with a count.
func insertKey(ctx context.Context, tx *sql.Tx, k store.RegistryKey) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO ingest_keys (key, project_id, label) VALUES (?,?,?)`,
		k.Key, k.ProjectID, k.Label)
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "UNIQUE constraint failed: ingest_keys.project_id, ingest_keys.label") {
		return fmt.Errorf("key label %q for project %d: %w", k.Label, k.ProjectID, store.ErrConflict)
	}
	return fmt.Errorf("issue key for project %d: %w", k.ProjectID, err)
}

func (d *DB) SetIngestKeyDisabled(ctx context.Context, projectID int64, label string, disabled bool, a store.AuditEntry) error {
	return d.tx(ctx, func(tx *sql.Tx) error {
		q := `UPDATE ingest_keys SET disabled_at=datetime('now') WHERE project_id=? AND label=?`
		if !disabled {
			q = `UPDATE ingest_keys SET disabled_at=NULL WHERE project_id=? AND label=?`
		}
		res, err := tx.ExecContext(ctx, q, projectID, label)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("key %s: %w", keySubject(projectID, label), store.ErrNotFound)
		}
		return auditAndBump(ctx, tx, a)
	})
}

// projectTables is every table carrying a per-project `project_id` column.
// Kept in one place so a future migration adding a table has one list to
// extend; TestProjectTablesMatchesSchema (registry_test.go) cross-checks
// this list against the live schema (sqlite_master + pragma_table_info) in
// both directions, so a forgotten addition or a stale entry fails loudly
// instead of silently orphaning rows on DeleteProjectData.
var projectTables = []string{
	"ingest_keys", "rules", "usage_history", "project_tabs", "widget_shares", "forms", "submissions", "monitors", "monitor_domains",
	"notifications", "notify_states", "form_bursts", "alerts",
}

// DeleteProjectData hard-deletes every row keyed by the project's id, then
// the project row itself, in one transaction (spec §7.3). The audit row is
// written in the same transaction and survives — audit_log has no project
// column. Page reclamation is the caller's job (IncrementalVacuum), because
// a vacuum inside the tx would deadlock the single connection.
func (d *DB) DeleteProjectData(ctx context.Context, id int64, a store.AuditEntry) error {
	return d.tx(ctx, func(tx *sql.Tx) error {
		if err := deleteProject(ctx, tx, id); err != nil {
			return err
		}
		return auditAndBump(ctx, tx, a)
	})
}

// deleteProject hard-deletes every row keyed by id (projectTables), then
// the project row itself, within tx: the body DeleteProjectData and
// PurgeArchived share. The dependents go first: ingest_keys.project_id
// REFERENCES projects(id), and foreign keys are enforced (openAt), so
// deleting the parent while a key still pointed at it would be refused.
// The id is never reissued (AUTOINCREMENT), so a stale reference to it
// stays dead. Callers write their own audit row after this returns.
func deleteProject(ctx context.Context, tx *sql.Tx, id int64) error {
	var exists int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM projects WHERE id=?`, id).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return fmt.Errorf("delete: unknown id %d: %w", id, store.ErrNotFound)
	}
	for _, table := range projectTables {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM `+table+` WHERE project_id=?`, id); err != nil {
			return fmt.Errorf("delete %s: %w", table, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM projects WHERE id=?`, id); err != nil {
		return fmt.Errorf("delete project %d: %w", id, err)
	}
	return nil
}
