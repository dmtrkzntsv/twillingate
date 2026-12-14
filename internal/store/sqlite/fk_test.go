package sqlite

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dmtrkzntsv/twillingate/internal/manage"
	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// TestWriterEnforcesForeignKeys checks the pragma the writer DSN sets
// (openAt's _pragma=foreign_keys(1)), not just that it was passed in the
// connection string, since a typo there fails silently.
func TestWriterEnforcesForeignKeys(t *testing.T) {
	db := newTestDB(t)
	var on int
	if err := db.db.QueryRowContext(context.Background(),
		`PRAGMA foreign_keys`).Scan(&on); err != nil {
		t.Fatal(err)
	}
	if on != 1 {
		t.Errorf("PRAGMA foreign_keys = %d, want 1", on)
	}
}

// TestDeleteProjectDataWithKeys guards the reorder in DeleteProjectData:
// with foreign keys enforced, deleting the projects row while an
// ingest_keys row still references it would violate the constraint, so
// the dependents must go first.
func TestDeleteProjectDataWithKeys(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	audit := store.AuditEntry{Actor: "cli", Action: "project.create"}
	id, err := db.CreateProjectWithKey(ctx,
		store.RegistryProject{Name: "blog", AllowedOrigins: "[]"},
		store.RegistryKey{Label: "web"},
		audit, store.AuditEntry{Actor: "cli", Action: "key.create"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteProjectData(ctx, id, store.AuditEntry{Actor: "cli", Action: "project.delete"}); err != nil {
		t.Fatalf("DeleteProjectData: %v", err)
	}
	var projects, keys int
	if err := db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE id=?`, id).Scan(&projects); err != nil {
		t.Fatal(err)
	}
	if err := db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM ingest_keys WHERE project_id=?`, id).Scan(&keys); err != nil {
		t.Fatal(err)
	}
	if projects != 0 || keys != 0 {
		t.Errorf("projects=%d keys=%d, want 0, 0", projects, keys)
	}
}

// TestMigrationViolationFails seeds an orphan ingest_keys row (project_id
// 999, no such project), the way a database could carry a stray row FKs
// were never enforced against, then checks Migrate refuses to leave it in
// place.
func TestMigrationViolationFails(t *testing.T) {
	db := newTestDB(t)
	if _, err := db.ExecForTest(`PRAGMA foreign_keys=OFF`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecForTest(
		`INSERT INTO ingest_keys (key, project_id, label) VALUES ('k1', 999, 'web')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecForTest(`PRAGMA foreign_keys=ON`); err != nil {
		t.Fatal(err)
	}
	err := db.Migrate(context.Background())
	if err == nil || !strings.Contains(err.Error(), "foreign_key_check") {
		t.Fatalf("Migrate = %v, want an error mentioning foreign_key_check", err)
	}
}

func TestManageErrInvalidIsStoreErrInvalid(t *testing.T) {
	if !errors.Is(manage.ErrInvalid, store.ErrInvalid) {
		t.Error("manage.ErrInvalid is not store.ErrInvalid")
	}
}
