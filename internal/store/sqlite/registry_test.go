package sqlite

import (
	"context"
	"errors"
	"sort"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// openRegistryDB creates a migrated store in t.TempDir.
func openRegistryDB(t *testing.T) *DB {
	t.Helper()
	return newTestDB(t)
}

func TestCreateProjectWritesAuditAndBumpsVersion(t *testing.T) {
	d := openRegistryDB(t)
	ctx := context.Background()
	v0, err := d.ConfigVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := store.RegistryProject{Name: "My blog",
		AllowedOrigins: `["https://blog.example.com"]`}
	id, err := d.CreateProject(ctx, p, store.AuditEntry{Actor: "cli", Action: "project.create"})
	if err != nil {
		t.Fatal(err)
	}
	ps, _, err := d.LoadRegistry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 1 || ps[0].ID != id || ps[0].Name != "My blog" {
		t.Fatalf("LoadRegistry = %+v", ps)
	}
	v1, _ := d.ConfigVersion(ctx)
	if v1 != v0+1 {
		t.Errorf("config_version = %d, want %d", v1, v0+1)
	}
	var actor, action string
	if err := d.db.QueryRow(
		`SELECT actor, action FROM audit_log WHERE action='project.create'`).
		Scan(&actor, &action); err != nil {
		t.Fatal(err)
	}
	if actor != "cli" || action != "project.create" {
		t.Errorf("audit = %s %s", actor, action)
	}
}

func TestUpdateProjectAppliesFieldsAndAudits(t *testing.T) {
	d := openRegistryDB(t)
	ctx := context.Background()
	p := store.RegistryProject{Name: "My blog",
		AllowedOrigins: `["https://blog.example.com"]`}
	id, err := d.CreateProject(ctx, p, store.AuditEntry{Actor: "cli", Action: "project.create"})
	if err != nil {
		t.Fatal(err)
	}
	v0, _ := d.ConfigVersion(ctx)

	updated := store.RegistryProject{ID: id, Name: "Renamed blog",
		AllowedOrigins: `["https://blog.example.com","https://www.blog.example.com"]`}
	if err := d.UpdateProject(ctx, updated, store.AuditEntry{
		Actor: "cli", Action: "project.update", Subject: "1"}); err != nil {
		t.Fatal(err)
	}

	ps, _, err := d.LoadRegistry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 1 {
		t.Fatalf("LoadRegistry = %+v", ps)
	}
	got := ps[0]
	if got.Name != "Renamed blog" ||
		got.AllowedOrigins != updated.AllowedOrigins {
		t.Fatalf("LoadRegistry after update = %+v", got)
	}

	v1, _ := d.ConfigVersion(ctx)
	if v1 != v0+1 {
		t.Errorf("config_version = %d, want %d", v1, v0+1)
	}
	var actor, action string
	if err := d.db.QueryRow(
		`SELECT actor, action FROM audit_log WHERE subject='1' AND action='project.update'`).
		Scan(&actor, &action); err != nil {
		t.Fatal(err)
	}
	if actor != "cli" || action != "project.update" {
		t.Errorf("audit = %s %s", actor, action)
	}
}

func TestUpdateProjectUnknownIDFails(t *testing.T) {
	d := openRegistryDB(t)
	ctx := context.Background()
	p := store.RegistryProject{ID: 7, Name: "n", AllowedOrigins: "[]"}
	err := d.UpdateProject(ctx, p, store.AuditEntry{Actor: "cli", Action: "project.update", Subject: "7"})
	if err == nil {
		t.Fatal("update of an unknown id did not fail")
	}
}

func TestIngestKeyLifecycle(t *testing.T) {
	d := openRegistryDB(t)
	ctx := context.Background()
	p := store.RegistryProject{Name: "a", AllowedOrigins: "[]"}
	id, err := d.CreateProject(ctx, p, store.AuditEntry{Actor: "cli", Action: "project.create"})
	if err != nil {
		t.Fatal(err)
	}
	k := store.RegistryKey{Key: "ak_test1", ProjectID: id, Label: "web"}
	if err := d.InsertIngestKey(ctx, k, store.AuditEntry{Actor: "cli", Action: "key.issue", Subject: "web"}); err != nil {
		t.Fatal(err)
	}
	if err := d.SetIngestKeyDisabled(ctx, id, "web", true, store.AuditEntry{Actor: "cli", Action: "key.disable", Subject: "web"}); err != nil {
		t.Fatal(err)
	}
	_, ks, err := d.LoadRegistry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ks) != 1 || !ks[0].Disabled {
		t.Fatalf("keys = %+v, want one disabled", ks)
	}
	if err := d.SetIngestKeyDisabled(ctx, id, "web", false, store.AuditEntry{Actor: "cli", Action: "key.enable", Subject: "web"}); err != nil {
		t.Fatal(err)
	}
	_, ks, _ = d.LoadRegistry(ctx)
	if ks[0].Disabled {
		t.Fatal("key still disabled after enable")
	}
	// Unknown project+label is an error, not a silent no-op.
	if err := d.SetIngestKeyDisabled(ctx, id, "nope", true, store.AuditEntry{Actor: "cli", Action: "key.disable", Subject: "nope"}); err == nil {
		t.Fatal("unknown label did not fail")
	}
}

func TestArchiveRestoreProject(t *testing.T) {
	d := openRegistryDB(t)
	ctx := context.Background()
	p := store.RegistryProject{Name: "a", AllowedOrigins: "[]"}
	id, err := d.CreateProject(ctx, p, store.AuditEntry{Actor: "cli", Action: "project.create"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SetProjectArchived(ctx, id, true, store.AuditEntry{Actor: "mcp", Action: "project.archive", Subject: "1"}); err != nil {
		t.Fatal(err)
	}
	ps, _, _ := d.LoadRegistry(ctx)
	if !ps[0].Archived {
		t.Fatal("not archived")
	}
	// Stored as datetime('now') writes it, read back as RFC 3339.
	at, err := time.Parse(time.RFC3339, ps[0].ArchivedAt)
	if err != nil || time.Since(at) < -time.Minute || time.Since(at) > time.Minute {
		t.Errorf("ArchivedAt = %q (%v), want RFC 3339 about now", ps[0].ArchivedAt, err)
	}
	if err := d.SetProjectArchived(ctx, id, false, store.AuditEntry{Actor: "mcp", Action: "project.restore", Subject: "1"}); err != nil {
		t.Fatal(err)
	}
	ps, _, _ = d.LoadRegistry(ctx)
	if ps[0].Archived || ps[0].ArchivedAt != "" {
		t.Fatalf("still archived: %+v", ps[0])
	}
}

// A project archived before this read existed has archived_at as
// datetime('now') wrote it; it reads as RFC 3339 like a new one.
func TestLoadRegistryArchivedAtIsRFC3339(t *testing.T) {
	d := openRegistryDB(t)
	ctx := context.Background()
	id, err := d.CreateProject(ctx, store.RegistryProject{Name: "a", AllowedOrigins: "[]"}, store.AuditEntry{Actor: "cli", Action: "project.create"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.ExecContext(ctx, `UPDATE projects SET archived_at='2026-09-01 12:30:00' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}
	ps, _, err := d.LoadRegistry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !ps[0].Archived || ps[0].ArchivedAt != "2026-09-01T12:30:00Z" {
		t.Errorf("project = %+v, want archived at 2026-09-01T12:30:00Z", ps[0])
	}
}

func TestSetProjectArchivedErrors(t *testing.T) {
	d := openRegistryDB(t)
	ctx := context.Background()

	// Archiving an unknown id should fail.
	if err := d.SetProjectArchived(ctx, 7, true, store.AuditEntry{Actor: "cli", Action: "project.archive", Subject: "7"}); err == nil {
		t.Fatal("archiving unknown id did not fail")
	}
	// So should restoring one, rather than reporting success.
	if err := d.SetProjectArchived(ctx, 7, false, store.AuditEntry{Actor: "cli", Action: "project.restore", Subject: "7"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("restoring unknown id: err = %v, want ErrNotFound", err)
	}

	// Create a project but don't archive it.
	p := store.RegistryProject{Name: "a", AllowedOrigins: "[]"}
	id, err := d.CreateProject(ctx, p, store.AuditEntry{Actor: "cli", Action: "project.create"})
	if err != nil {
		t.Fatal(err)
	}

	// Restore (archive=false) of non-archived project should be a no-op (nil error).
	if err := d.SetProjectArchived(ctx, id, false, store.AuditEntry{Actor: "mcp", Action: "project.restore", Subject: "1"}); err != nil {
		t.Fatal(err)
	}

	// Project should still be unarchived.
	ps, _, _ := d.LoadRegistry(ctx)
	if ps[0].Archived {
		t.Fatal("project was archived by restore no-op")
	}
}

func TestDeleteProjectDataCascades(t *testing.T) {
	d := openRegistryDB(t)
	ctx := context.Background()
	p := store.RegistryProject{Name: "a", AllowedOrigins: "[]"}
	id, err := d.CreateProject(ctx, p, store.AuditEntry{Actor: "cli", Action: "project.create"})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.InsertIngestKey(ctx, store.RegistryKey{Key: "ak_d", ProjectID: id, Label: "web"},
		store.AuditEntry{Actor: "cli", Action: "key.issue", Subject: "1/web"}); err != nil {
		t.Fatal(err)
	}
	// one row of a rule and one of the project's file bytes
	if _, err := d.db.Exec(`INSERT INTO rules (project_id, kind, family, name, action) VALUES (?, 'event', 'product', 'x', 'block')`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := d.db.Exec(`INSERT INTO usage_history (key, project_id, measured_at, value) VALUES ('file_bytes', ?, '2026-07-01', 1)`, id); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteProjectData(ctx, id, store.AuditEntry{
		Actor: "cli", Action: "project.delete", Subject: "1"}); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"projects", "ingest_keys", "rules", "usage_history"} {
		var c int
		if err := d.db.QueryRow(
			`SELECT COUNT(*) FROM `+table+` WHERE `+projectCol(table)+`=?`, id).Scan(&c); err != nil {
			t.Fatal(err)
		}
		if c != 0 {
			t.Errorf("%s still has %d rows", table, c)
		}
	}
	// the audit row survives the deletion — that is the point of it
	var c int
	if err := d.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action='project.delete'`).Scan(&c); err != nil {
		t.Fatal(err)
	}
	if c != 1 {
		t.Error("no audit row for the delete")
	}
}

func projectCol(table string) string {
	if table == "projects" {
		return "id"
	}
	return "project_id"
}

// TestProjectTablesMatchesSchema keeps the projectTables comment's claim
// honest: it independently enumerates every table in the live schema that
// carries a `project_id` column (via sqlite_master + pragma_table_info) and
// asserts the set is exactly projectTables, in both directions. A missing
// entry silently orphans rows on DeleteProjectData; a
// stale entry (a dropped or renamed table still listed) is dead weight
// that hides the day a real gap opens up. Either defect fails loudly here
// with the offending table names, rather than staying invisible until
// someone loses data.
func TestProjectTablesMatchesSchema(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	// Collect table names and close the cursor before running any further
	// query: the pool is capped at one connection (single-writer, spec
	// §7.2), so a nested query issued while these rows are still open
	// would deadlock waiting for a connection that never frees up.
	rows, err := db.db.QueryContext(ctx,
		`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`)
	if err != nil {
		t.Fatal(err)
	}
	var tables []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		tables = append(tables, name)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		t.Fatal(err)
	}
	rows.Close()

	actual := map[string]bool{}
	for _, name := range tables {
		if hasColumn(t, db, name, "project_id") {
			actual[name] = true
		}
	}

	expected := map[string]bool{}
	for _, table := range projectTables {
		expected[table] = true
	}

	var missing, stale []string
	// missing: schema says this table has a project_id column, but
	// projectTables does not list it.
	for table := range actual {
		if !expected[table] {
			missing = append(missing, table)
		}
	}
	// stale: projectTables lists this table, but the schema says it does
	// not (or no longer) have a project_id column.
	for table := range expected {
		if !actual[table] {
			stale = append(stale, table)
		}
	}
	sort.Strings(missing)
	sort.Strings(stale)

	if len(missing) > 0 || len(stale) > 0 {
		t.Fatalf("projectTables (internal/store/sqlite/registry.go) is out of sync with the schema.\n"+
			"missing from projectTables (have a project_id column, not listed — DeleteProjectData will orphan their rows): %v\n"+
			"stale in projectTables (listed but table dropped or no longer has a project_id column): %v",
			missing, stale)
	}
}

// parseVersion extracts the version number from a migration filename.
func parseVersion(name string, version *int) (string, error) {
	for i := 0; i < len(name); i++ {
		if name[i] < '0' || name[i] > '9' {
			if i == 0 {
				return "", nil
			}
			*version = 0
			for j := 0; j < i; j++ {
				*version = *version*10 + int(name[j]-'0')
			}
			return name[i:], nil
		}
	}
	return "", nil
}

// TestCreateProjectWithKeyIsAtomic: the project and its first key commit
// together or not at all, so a failed key never leaves a keyless project
// behind for the caller to trip over on retry.
func TestCreateProjectWithKeyIsAtomic(t *testing.T) {
	d := openRegistryDB(t)
	ctx := context.Background()
	project := func(name string) store.RegistryProject {
		return store.RegistryProject{Name: name, AllowedOrigins: "[]"}
	}
	// Subjects are left empty: the store fills them from the assigned id.
	pa := store.AuditEntry{Actor: "api", Action: "project.create"}
	ka := store.AuditEntry{Actor: "api", Action: "key.issue"}

	id, err := d.CreateProjectWithKey(ctx, project("blog"),
		store.RegistryKey{Key: "ak_one", Label: "default"}, pa, ka)
	if err != nil {
		t.Fatal(err)
	}
	ps, ks, err := d.LoadRegistry(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 1 || ps[0].ID != id || len(ks) != 1 || ks[0].Key != "ak_one" || ks[0].ProjectID != id {
		t.Fatalf("registry = %+v / %+v", ps, ks)
	}
	var subjects string
	if err := d.db.QueryRow(`SELECT group_concat(subject, ',') FROM (SELECT subject FROM audit_log
		WHERE actor='api' AND action IN ('project.create','key.issue') ORDER BY rowid)`).Scan(&subjects); err != nil {
		t.Fatal(err)
	}
	if subjects != "1,1/default" {
		t.Fatalf("audit subjects = %q, want the id and id/label", subjects)
	}

	// A key that cannot be inserted (its value is already taken) must take
	// the new project down with it, and the id it would have used is not
	// reissued to the next successful create.
	v0, _ := d.ConfigVersion(ctx)
	if _, err := d.CreateProjectWithKey(ctx, project("shop"),
		store.RegistryKey{Key: "ak_one", Label: "default"}, pa, ka); err == nil {
		t.Fatal("duplicate key value accepted")
	}
	ps, _, _ = d.LoadRegistry(ctx)
	if len(ps) != 1 {
		t.Errorf("projects after failed create = %+v, want only blog", ps)
	}
	if v1, _ := d.ConfigVersion(ctx); v1 != v0 {
		t.Errorf("config_version moved %d → %d on a rolled-back create", v0, v1)
	}
}

func TestInsertProjectReturnsIncreasingIds(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	audit := store.AuditEntry{Actor: "test", Action: "project.create"}
	first, err := db.CreateProject(ctx, store.RegistryProject{Name: "Blog", AllowedOrigins: "[]"}, audit)
	if err != nil {
		t.Fatal(err)
	}
	second, err := db.CreateProject(ctx, store.RegistryProject{Name: "Blog", AllowedOrigins: "[]"}, audit)
	if err != nil {
		t.Fatal(err)
	}
	if first != 1 || second != 2 {
		t.Fatalf("ids = %d, %d; want 1, 2 (names need not be unique)", first, second)
	}
	var subject string
	if err := db.db.QueryRowContext(ctx, `SELECT subject FROM audit_log WHERE action='project.create' ORDER BY rowid DESC LIMIT 1`).Scan(&subject); err != nil {
		t.Fatal(err)
	}
	if subject != "2" {
		t.Fatalf("audit subject = %q, want the new id", subject)
	}
}

func TestInsertKeyConflictIsTyped(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	id, err := db.CreateProject(ctx, store.RegistryProject{Name: "Blog", AllowedOrigins: "[]"},
		store.AuditEntry{Actor: "test", Action: "project.create"})
	if err != nil {
		t.Fatal(err)
	}
	audit := store.AuditEntry{Actor: "test", Action: "key.issue"}
	if err := db.InsertIngestKey(ctx, store.RegistryKey{Key: "ak_1", ProjectID: id, Label: "web"}, audit); err != nil {
		t.Fatal(err)
	}
	err = db.InsertIngestKey(ctx, store.RegistryKey{Key: "ak_2", ProjectID: id, Label: "web"}, audit)
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("duplicate label err = %v, want ErrConflict from UNIQUE (project_id, label)", err)
	}
	// Same label on another project is fine.
	other, _ := db.CreateProject(ctx, store.RegistryProject{Name: "Shop", AllowedOrigins: "[]"},
		store.AuditEntry{Actor: "test", Action: "project.create"})
	if err := db.InsertIngestKey(ctx, store.RegistryKey{Key: "ak_3", ProjectID: other, Label: "web"}, audit); err != nil {
		t.Fatalf("same label on another project: %v", err)
	}
}
