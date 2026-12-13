package sqlite

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// These tests hold the schema to what the code relies on it for: id
// ranges, triggers, cascades and CHECKs, mostly with plain SQL.

func execScan(t *testing.T, db *DB, q string, dest ...any) {
	t.Helper()
	if err := db.db.QueryRowContext(context.Background(), q).Scan(dest...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// projectTabRows is every (project, dashboard) pair in project_tabs.
func projectTabRows(t *testing.T, db *DB) map[[2]int64]bool {
	t.Helper()
	rows, err := db.db.QueryContext(context.Background(), `SELECT project_id, dashboard_id FROM project_tabs`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[[2]int64]bool{}
	for rows.Next() {
		var p, d int64
		if err := rows.Scan(&p, &d); err != nil {
			t.Fatal(err)
		}
		got[[2]int64{p, d}] = true
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// A deleted project's id is never given to a later one.
func TestProjectIdsAreNeverReissued(t *testing.T) {
	db := newTestDB(t)
	execAll(t, db, `INSERT INTO projects (name) VALUES ('First'), ('Second')`)
	var second, third int64
	execScan(t, db, `SELECT id FROM projects WHERE name='Second'`, &second)
	execAll(t, db,
		`DELETE FROM projects WHERE name='Second'`,
		`INSERT INTO projects (name) VALUES ('Third')`)
	execScan(t, db, `SELECT id FROM projects WHERE name='Third'`, &third)
	if third != second+1 {
		t.Fatalf("id after deleting %d = %d, want %d (a deleted id is never reissued)", second, third, second+1)
	}
}

// Ids up to 1000 are the system dashboards': the first one inserted without
// an id gets 1001, and a system row with a low id leaves the counter alone.
func TestDashboardIdsStartAt1001(t *testing.T) {
	db := newTestDB(t)
	insert := func(q string) int64 {
		t.Helper()
		res, err := db.db.Exec(q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		id, err := res.LastInsertId()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	if id := insert(`INSERT INTO dashboards (owner, title, sort_key) VALUES ('user', 'Mine', 'a')`); id != 1001 {
		t.Fatalf("first inserted dashboard id = %d, want 1001", id)
	}
	insert(`INSERT INTO dashboards (id, owner, title, sort_key) VALUES (3, 'system', 'Overview', 'b')`)
	if id := insert(`INSERT INTO dashboards (owner, title, sort_key) VALUES ('user', 'Another', 'c')`); id != 1002 {
		t.Fatalf("next id after an explicit id 3 = %d, want 1002", id)
	}
}

func groupNames(t *testing.T, db *DB) map[int64]string {
	t.Helper()
	rows, err := db.db.QueryContext(context.Background(), `SELECT group_id, title FROM dashboard_groups`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[int64]string{}
	for rows.Next() {
		var g int64
		var title string
		if err := rows.Scan(&g, &title); err != nil {
			t.Fatal(err)
		}
		got[g] = title
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// A group's name stays while any dashboard of the group remains and goes
// with the last one.
func TestGroupNameGoesWithLastDashboard(t *testing.T) {
	db := newTestDB(t)
	execAll(t, db,
		`INSERT INTO dashboards (id, owner, title, sort_key, group_id) VALUES
			(1001, 'user', 'A', 'a0', 1001), (1002, 'user', 'B', 'a1', 1001)`,
		`INSERT INTO dashboard_groups (group_id, title) VALUES (1001, 'Alpha')`,
		`DELETE FROM dashboards WHERE id=1002`)
	if got := groupNames(t, db); got[1001] != "Alpha" {
		t.Fatalf("names after deleting one of two = %v, want Alpha kept", got)
	}
	execAll(t, db, `DELETE FROM dashboards WHERE id=1001`)
	if got := groupNames(t, db); len(got) != 0 {
		t.Fatalf("names after deleting the last dashboard = %v, want none", got)
	}
}

// A group whose only member joins another group loses its name, and the
// group joined keeps its own.
func TestGroupNameGoesWhenGroupOfOneJoinsAnother(t *testing.T) {
	db := newTestDB(t)
	execAll(t, db,
		`INSERT INTO dashboards (id, owner, title, sort_key, group_id) VALUES
			(1001, 'user', 'A', 'a0', 1001), (1002, 'user', 'B', 'a1', 1002)`,
		`INSERT INTO dashboard_groups (group_id, title) VALUES (1001, 'Alpha'), (1002, 'Beta')`,
		`UPDATE dashboards SET group_id=1002 WHERE id=1001`)
	got := groupNames(t, db)
	if _, ok := got[1001]; ok || got[1002] != "Beta" || len(got) != 1 {
		t.Fatalf("names after the join = %v, want only 1002=Beta", got)
	}
}

// An update that leaves group_id as it was keeps the name.
func TestGroupNameKeptWhileMembersRemain(t *testing.T) {
	db := newTestDB(t)
	execAll(t, db,
		`INSERT INTO dashboards (id, owner, title, sort_key, group_id) VALUES (1001, 'user', 'A', 'a0', 1001)`,
		`INSERT INTO dashboard_groups (group_id, title) VALUES (1001, 'Alpha')`,
		`UPDATE dashboards SET sort_key='a5' WHERE id=1001`,
		`UPDATE dashboards SET group_id=1001 WHERE id=1001`)
	if got := groupNames(t, db); got[1001] != "Alpha" {
		t.Fatalf("names after no-op updates = %v, want Alpha kept", got)
	}
}

// A project inserted by plain SQL gets every live project-tab dashboard,
// a user's included, and none that is archived or not a project tab.
func TestNewProjectGetsProjectTabs(t *testing.T) {
	db := newTestDB(t)
	execAll(t, db,
		`INSERT INTO dashboards (id, owner, title, sort_key, group_id, project_tab) VALUES
			(1, 'system', 'Views', 'a0', 1, 1),
			(1001, 'user', 'Mine', 'a0', 1001, 1),
			(1002, 'user', 'Gone', 'a1', 1002, 1),
			(1003, 'user', 'Off', 'a2', 1003, 0)`,
		`UPDATE dashboards SET archived_at='2026-09-01T00:00:00Z' WHERE id=1002`,
		`INSERT INTO projects (name) VALUES ('New')`)
	var p int64
	execScan(t, db, `SELECT id FROM projects WHERE name='New'`, &p)
	got := projectTabRows(t, db)
	want := map[[2]int64]bool{{p, 1}: true, {p, 1001}: true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tabs = %v, want %v", got, want)
	}
}

// A project's tabs go with the project, and a dashboard's with the dashboard.
func TestProjectTabsGoWithProjectAndDashboard(t *testing.T) {
	db := newTestDB(t)
	execAll(t, db,
		`INSERT INTO dashboards (id, owner, title, sort_key, group_id, project_tab) VALUES
			(1, 'system', 'Views', 'a0', 1, 1), (1001, 'user', 'Mine', 'a0', 1001, 1)`,
		`INSERT INTO projects (name) VALUES ('A'), ('B')`)
	if n := len(projectTabRows(t, db)); n != 4 {
		t.Fatalf("rows before the deletes = %d, want 4", n)
	}
	var b int64
	execScan(t, db, `SELECT id FROM projects WHERE name='B'`, &b)
	execAll(t, db,
		`DELETE FROM projects WHERE name='A'`,
		`DELETE FROM dashboards WHERE id=1001`)
	if got, want := projectTabRows(t, db), (map[[2]int64]bool{{b, 1}: true}); !reflect.DeepEqual(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}

// A user dashboard is always in the sidebar, so one left out of it, by an
// update or an insert, is archived instead, whatever its project_tab, with
// sidebar back at 1 so a restore brings it into the sidebar. A built-in and
// a row already archived keep what they have, and a project_tab write alone
// archives nothing.
func TestUserDashboardOutOfSidebarIsArchived(t *testing.T) {
	const old = "2026-09-01T00:00:00Z"
	db := newTestDB(t)
	execAll(t, db,
		`INSERT INTO dashboards (id, owner, title, sort_key, group_id, sidebar, project_tab, archived_at, updated_at) VALUES
			(1, 'system', 'Views', 'a0', 1, 1, 0, NULL, '`+old+`'),
			(1001, 'user', 'Sidebar off', 'a0', 1001, 1, 0, NULL, '`+old+`'),
			(1002, 'user', 'Tab off', 'a1', 1002, 1, 1, NULL, '`+old+`'),
			(1003, 'user', 'A tab, sidebar off', 'a2', 1003, 1, 1, NULL, '`+old+`'),
			(1004, 'user', 'Archived', 'a3', 1004, 1, 0, '`+old+`', '`+old+`')`,
		`UPDATE dashboards SET sidebar=0 WHERE id IN (1, 1001, 1003, 1004)`,
		`UPDATE dashboards SET project_tab=0 WHERE id=1002`,
		`INSERT INTO dashboards (id, owner, title, sort_key, group_id, sidebar, project_tab) VALUES
			(1005, 'user', 'Born hidden', 'a4', 1005, 0, 0),
			(1006, 'user', 'Born hidden, a tab', 'a5', 1006, 0, 1),
			(2, 'system', 'Hidden built-in', 'a1', 2, 0, 0)`)

	type row struct {
		sidebar  int
		archived string // "", old, or "now" for any other stamp
		touched  bool   // updated_at moved (rows seeded with old only)
	}
	want := map[int64]row{
		1:    {0, "", false},
		1001: {1, "now", true},
		1002: {1, "", false},
		1003: {1, "now", true},
		1004: {0, old, false},
		1005: {1, "now", true},
		1006: {1, "now", true},
		2:    {0, "", false},
	}
	for id, w := range want {
		var sidebar int
		var archived, updated string
		execScan(t, db, `SELECT sidebar, COALESCE(archived_at,''), updated_at FROM dashboards WHERE id=`+strconv.FormatInt(id, 10),
			&sidebar, &archived, &updated)
		gotArchived := archived
		if archived != "" && archived != old {
			gotArchived = "now"
		}
		if sidebar != w.sidebar || gotArchived != w.archived {
			t.Errorf("dashboard %d: sidebar %d archived %q, want sidebar %d archived %q", id, sidebar, archived, w.sidebar, w.archived)
		}
		if id >= 1001 && id <= 1004 && (updated != old) != w.touched {
			t.Errorf("dashboard %d: updated_at %q, touched want %v", id, updated, w.touched)
		}
	}
}

// A built-in project tab a release adds lands after every tab of each
// project, whatever its own sort_key.
func TestNewBuiltinTabGoesLast(t *testing.T) {
	db := newTestDB(t)
	execAll(t, db,
		`INSERT INTO dashboards (id, title, owner, sort_key, group_id, project_tab)
		 VALUES (9099, 'old built-in', 'system', 'a0', 9099, 1)`,
		`INSERT INTO projects (id, name, sort_key) VALUES (902, 'p902', 'zz')`,
		`INSERT INTO dashboards (id, title, owner, sort_key, group_id) VALUES (9101, 'mine', 'user', 'a0', 9101)`,
		`INSERT INTO project_tabs (project_id, dashboard_id, sort_key) VALUES (902, 9101, 'b05')`,
		`INSERT INTO dashboards (id, title, owner, sort_key, group_id, project_tab)
		 VALUES (9100, 'new built-in', 'system', '!', 9100, 1)`)
	got := queryStrings(t, db, `SELECT dashboard_id FROM project_tabs WHERE project_id=902 ORDER BY sort_key, dashboard_id`)
	if want := []string{"9099", "9101", "9100"}; !reflect.DeepEqual(got, want) {
		t.Errorf("order = %v, want %v", got, want)
	}
}

// The rules table refuses the event rules the store never writes.
func TestEventRulesChecks(t *testing.T) {
	db := newTestDB(t)
	// The project exists, so only the CHECKs can refuse the rows below.
	execAll(t, db, `INSERT INTO projects (id, name, sort_key) VALUES (1, 'p1', 'a1')`)
	for name, stmt := range map[string]string{
		"rename without to_name": `INSERT INTO rules (project_id, kind, family, name, action) VALUES (1, 'event', 'product', 'a', 'rename')`,
		"block with to_name":     `INSERT INTO rules (project_id, kind, family, name, action, to_name) VALUES (1, 'event', 'product', 'a', 'block', 'b')`,
		"views family":           `INSERT INTO rules (project_id, kind, family, name, action) VALUES (1, 'event', 'views', 'a', 'block')`,
		"unknown action":         `INSERT INTO rules (project_id, kind, family, name, action) VALUES (1, 'event', 'product', 'a', 'drop')`,
	} {
		if _, err := db.db.Exec(stmt); err == nil || !strings.Contains(err.Error(), "CHECK") {
			t.Errorf("%s: err = %v, want a CHECK failure", name, err)
		}
	}
	if _, err := db.db.Exec(`INSERT INTO rules (project_id, kind, family, name, action, to_name) VALUES (1, 'event', 'measures', 'a', 'rename', 'b')`); err != nil {
		t.Errorf("valid rename refused: %v", err)
	}
}

// A widget share names its project or has none: no name without a project,
// no project without a name, and no project caption without a project.
func TestWidgetShareProjectChecks(t *testing.T) {
	db := newTestDB(t)
	// The project exists, so only the CHECKs can refuse the rows below.
	execAll(t, db,
		`INSERT INTO projects (id, name, allowed_origins) VALUES (1001, 'blog', '[]')`,
		`INSERT INTO widget_shares (id, project_id, range_from, range_to, title, project_name, caption_project, image, image_2x)
			VALUES ('ok1', NULL, '2026-09-01', '2026-09-30', 'T', NULL, 0, x'01', x'02'),
			       ('ok2', 1001, '2026-09-01', '2026-09-30', 'T', 'blog', 1, x'01', x'02')`)
	for _, bad := range []string{
		`INSERT INTO widget_shares (id, project_id, range_from, range_to, title, project_name, caption_project, image, image_2x)
			VALUES ('b1', NULL, '2026-09-01', '2026-09-30', 'T', 'blog', 0, x'01', x'02')`,
		`INSERT INTO widget_shares (id, project_id, range_from, range_to, title, project_name, caption_project, image, image_2x)
			VALUES ('b2', 1001, '2026-09-01', '2026-09-30', 'T', NULL, 1, x'01', x'02')`,
		`INSERT INTO widget_shares (id, project_id, range_from, range_to, title, project_name, caption_project, image, image_2x)
			VALUES ('b3', NULL, '2026-09-01', '2026-09-30', 'T', NULL, 1, x'01', x'02')`,
	} {
		if _, err := db.db.Exec(bad); err == nil || !strings.Contains(err.Error(), "CHECK") {
			t.Errorf("%s: err = %v, want a CHECK failure", bad, err)
		}
	}
}

// A row whose expect is not a JSON object is an error, not a monitor that
// expects nothing: checking it as one would hide that it is broken.
func TestMonitorWithBrokenExpectIsAnError(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	execAll(t, db,
		`INSERT INTO projects (id, name, allowed_origins) VALUES (7, 'm', '["https://a.example"]')`,
		`INSERT INTO monitors (project_id, origin, enabled, expect) VALUES (7, 'https://a.example', 1, 'not json')`)
	if _, err := db.ListMonitors(ctx, 7); err == nil {
		t.Fatal("ListMonitors read a broken expect")
	}
	if _, err := db.ListEnabledMonitors(ctx); err == nil {
		t.Fatal("ListEnabledMonitors read a broken expect")
	}
}

const selectorsJSON = `[{"name":"deployment","label":"Deployment","column":"attr_deployment"}]`

func TestDashboardSelectorsRoundTrip(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	a := store.AuditEntry{Actor: "api", Action: "dashboard.create"}
	id, err := db.InsertDashboard(ctx, store.Dashboard{Owner: store.OwnerUser, Title: "D", SortKey: "a", Sidebar: true,
		Selectors: selectorsJSON}, nil, a)
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.GetDashboard(ctx, id)
	if err != nil || got.Selectors != selectorsJSON {
		t.Fatalf("GetDashboard = %q, %v", got.Selectors, err)
	}
	listed, err := db.ListDashboards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range listed {
		if d.ID == id {
			found = d.Selectors == selectorsJSON
		}
	}
	if !found {
		t.Error("ListDashboards did not return the selectors")
	}
	got.Selectors = "[]"
	if err := db.UpdateDashboard(ctx, got, store.AuditEntry{Actor: "api", Action: "dashboard.update"}); err != nil {
		t.Fatal(err)
	}
	if got, err = db.GetDashboard(ctx, id); err != nil || got.Selectors != "[]" {
		t.Errorf("after update: %q, %v", got.Selectors, err)
	}
	got.Selectors = ""
	if err := db.UpdateDashboard(ctx, got, a); err != nil {
		t.Fatal(err)
	}
	if got, err = db.GetDashboard(ctx, id); err != nil || got.Selectors != "[]" {
		t.Errorf("empty update: %q, %v", got.Selectors, err)
	}
}

// An empty Selectors is stored as "[]" by both inserts.
func TestInsertDashboardWithoutSelectorsStoresEmptyList(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	a := store.AuditEntry{Actor: "api", Action: "dashboard.create"}
	id, err := db.InsertDashboard(ctx, store.Dashboard{Owner: store.OwnerUser, Title: "D", SortKey: "a", Sidebar: true}, nil, a)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := db.InsertDashboardGroup(ctx, []store.Dashboard{
		{Owner: store.OwnerUser, Title: "G1", SortKey: "b", Sidebar: true, Selectors: selectorsJSON},
		{Owner: store.OwnerUser, Title: "G2", SortKey: "c", Sidebar: true}}, nil, a)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range map[int64]string{id: "[]", ids[0]: selectorsJSON, ids[1]: "[]"} {
		if got, err := db.GetDashboard(ctx, i); err != nil || got.Selectors != want {
			t.Errorf("dashboard %d selectors = %q, %v; want %q", i, got.Selectors, err, want)
		}
	}
}

// A share keeps the selection it was made with; one made at All has none.
func TestShareSelectionRoundTrip(t *testing.T) {
	db, pid, wid := shareFixture(t)
	const sel = `{"deployment":["cloud"]}`
	got, err := db.InsertWidgetShare(context.Background(), store.NewWidgetShare{ID: shareID(1),
		WidgetID: wid, ProjectID: pid, From: "2026-09-01", To: "2026-09-30", Title: "Visitors",
		Image: png1(), Image2x: png2(), Selection: sel},
		store.AuditEntry{Actor: "api", Action: "widget_share.create"})
	if err != nil || got.Selection != sel {
		t.Fatalf("insert = %q, %v", got.Selection, err)
	}
	if got, err = db.GetWidgetShare(context.Background(), shareID(1)); err != nil || got.Selection != sel {
		t.Errorf("get = %q, %v", got.Selection, err)
	}
	if all := insertShare(t, db, shareID(2), pid, wid, ""); all.Selection != "" {
		t.Errorf("a share made at All has selection %q", all.Selection)
	}
}
