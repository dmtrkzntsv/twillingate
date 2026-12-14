package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// baseline is the version of 054_v1.sql, the whole v1 schema. A v0
// database below it would need the v0 migrations, which v1 no longer
// carries: it must run v0.29 once first (deploy/UPGRADES.md).
const baseline = 54

// Migrate applies every pending migration, then checks the result carries
// no dangling foreign key.
//
// A migration may rebuild a table (CREATE _new / INSERT SELECT / DROP /
// RENAME), which foreign key enforcement would refuse mid-flight, and
// PRAGMA foreign_keys cannot change inside a transaction, so it is
// switched off for the whole pass on one pinned connection and back on
// once every migration has committed. The re-enable runs on
// context.Background(): a cancelled ctx would leave the pooled connection
// enforcing nothing for the rest of the process's life, so its failure is
// Migrate's error unless a migration error came first.
func (d *DB) Migrate(ctx context.Context) (err error) {
	conn, err := d.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys=OFF`); err != nil {
		return fmt.Errorf("sqlite: foreign_keys off: %w", err)
	}
	defer func() {
		if _, pErr := conn.ExecContext(context.Background(), `PRAGMA foreign_keys=ON`); pErr != nil && err == nil {
			err = fmt.Errorf("sqlite: foreign_keys on: %w", pErr)
		}
	}()

	if _, err := conn.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS schema_migrations (
		   version INTEGER PRIMARY KEY,
		   applied_at TEXT NOT NULL DEFAULT (datetime('now')))`); err != nil {
		return fmt.Errorf("sqlite: migrations table: %w", err)
	}
	var latest sql.NullInt64
	if err := conn.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&latest); err != nil {
		return err
	}
	if latest.Valid && latest.Int64 < baseline {
		return fmt.Errorf("sqlite: the database is at v0 schema version %d, and v1 upgrades only a v0.29 database: run v0.29.0 on it once, then v1 (deploy/UPGRADES.md)", latest.Int64)
	}

	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	for _, name := range names {
		version, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("sqlite: bad migration name %q", name)
		}
		var done int
		if err := conn.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM schema_migrations WHERE version=?`, version).Scan(&done); err != nil {
			return err
		}
		if done > 0 {
			continue
		}
		if err := apply(ctx, conn, name, version); err != nil {
			return err
		}
	}

	rows, err := conn.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return fmt.Errorf("sqlite: foreign_key_check: %w", err)
	}
	defer rows.Close()
	if rows.Next() {
		var table, parent string
		var rowid sql.NullInt64
		var fkid int
		if err := rows.Scan(&table, &rowid, &parent, &fkid); err != nil {
			return fmt.Errorf("sqlite: foreign_key_check: %w", err)
		}
		return fmt.Errorf("sqlite: foreign_key_check after migrating: %s row %d violates %s",
			table, rowid.Int64, parent)
	}
	return rows.Err()
}

// apply runs one migration file and records its version, in one
// transaction.
func apply(ctx context.Context, conn *sql.Conn, name string, version int) error {
	body, err := migrationFS.ReadFile("migrations/" + name)
	if err != nil {
		return err
	}
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, string(body)); err != nil {
		return fmt.Errorf("sqlite: migration %s: %w", name, err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schema_migrations (version) VALUES (?)`, version); err != nil {
		return err
	}
	return tx.Commit()
}
