package sqlite

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// v0Database opens a database as v0.29.0 left it, from testdata/v0.29.sql.
func v0Database(t *testing.T) *DB {
	t.Helper()
	dump, err := os.ReadFile("testdata/v0.29.sql")
	if err != nil {
		t.Fatal(err)
	}
	db, err := openAt(filepath.Join(t.TempDir(), "v0.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.db.Exec(string(dump)); err != nil {
		t.Fatal(err)
	}
	return db
}

var (
	sqlComment = regexp.MustCompile(`--[^\n]*`)
	sqlSpace   = regexp.MustCompile(`\s+`)
	sqlPunct   = regexp.MustCompile(` ?([(),]) ?`)
)

// schemaOf maps every schema object to its SQL with comments, quotes and
// layout taken out, so the baseline may be laid out differently from the
// text v0's ALTERs and rebuilds left, but not differ in a column, its
// order, a constraint or an index. The seed rows are part of it.
func schemaOf(t *testing.T, db *DB) map[string]string {
	t.Helper()
	out := map[string]string{}
	rows, err := db.db.Query(`SELECT type, name, sql FROM sqlite_master WHERE sql IS NOT NULL`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var typ, name, text string
		if err := rows.Scan(&typ, &name, &text); err != nil {
			t.Fatal(err)
		}
		text = sqlComment.ReplaceAllString(text, "")
		text = strings.ReplaceAll(text, `"`, "")
		text = sqlSpace.ReplaceAllString(text, " ")
		out[typ+" "+name] = strings.TrimSpace(sqlPunct.ReplaceAllString(text, "$1"))
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`SELECT key || '=' || value FROM meta ORDER BY key`,
		`SELECT name || '=' || seq FROM sqlite_sequence ORDER BY name`,
		`SELECT group_concat(version) FROM (SELECT version FROM schema_migrations ORDER BY version)`,
	} {
		out[q] = strings.Join(queryStrings(t, db, q), ";")
	}
	return out
}

func TestBaselineMatchesV0(t *testing.T) {
	fresh, err := openAt(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if err := fresh.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, want := schemaOf(t, fresh), schemaOf(t, v0Database(t))
	for k, w := range want {
		if got[k] != w {
			t.Errorf("%s:\n got %s\nwant %s", k, got[k], w)
		}
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			t.Errorf("%s: only in the baseline", k)
		}
	}
}

// v0.29's database is at the baseline already: migrating it changes nothing.
func TestMigrateLeavesAV029DatabaseAlone(t *testing.T) {
	db := v0Database(t)
	before := schemaOf(t, db)
	if err := db.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if after := schemaOf(t, db); !reflect.DeepEqual(after, before) {
		t.Error("migrating a v0.29 database changed its schema")
	}
}

// An older v0 database is refused before anything runs on it.
func TestMigrateRefusesAnOlderV0Database(t *testing.T) {
	db, err := openAt(filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	execAll(t, db,
		`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, applied_at TEXT NOT NULL DEFAULT (datetime('now')))`,
		`INSERT INTO schema_migrations (version) VALUES (1), (2), (52)`)
	err = db.Migrate(context.Background())
	if err == nil || !strings.Contains(err.Error(), "schema version 52") || !strings.Contains(err.Error(), "v0.29.0") {
		t.Fatalf("Migrate = %v, want the v0.29 refusal", err)
	}
	if got := queryStrings(t, db, `SELECT name FROM sqlite_master WHERE type='table' ORDER BY name`); !reflect.DeepEqual(got, []string{"schema_migrations"}) {
		t.Errorf("tables after the refusal = %q", got)
	}
}

// The deferred PRAGMA foreign_keys=ON runs on context.Background(), so a
// caller's cancelled context cannot leave the one pooled connection
// enforcing nothing.
func TestMigrateWithCancelledContextLeavesForeignKeysOn(t *testing.T) {
	db := newTestDB(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := db.Migrate(cancelled); err == nil {
		t.Fatal("Migrate with a cancelled context: want an error, got nil")
	}
	if got := queryStrings(t, db, `PRAGMA foreign_keys`); !reflect.DeepEqual(got, []string{"1"}) {
		t.Errorf("PRAGMA foreign_keys = %q after a cancelled migrate, want 1", got)
	}
}
