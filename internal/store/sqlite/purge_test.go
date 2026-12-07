package sqlite

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"testing"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// createPurgeableProject creates a live project and returns its id.
func createPurgeableProject(t *testing.T, db *DB, name string) int64 {
	t.Helper()
	id, err := db.CreateProject(context.Background(),
		store.RegistryProject{Name: name, AllowedOrigins: "[]"},
		store.AuditEntry{Actor: "test", Action: "project.create"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// archiveProjectDaysAgo sets a project's archived_at using the same
// format SetProjectArchived writes (datetime('now'), "YYYY-MM-DD
// HH:MM:SS"), n days in the past.
func archiveProjectDaysAgo(t *testing.T, db *DB, id int64, n int) {
	t.Helper()
	if _, err := db.ExecForTest(
		`UPDATE projects SET archived_at = datetime('now', ?) WHERE id=?`,
		daysAgoModifier(n), id); err != nil {
		t.Fatal(err)
	}
}

// createPurgeableDashboard creates a live dashboard (with any widgets)
// and returns its id.
func createPurgeableDashboard(t *testing.T, db *DB, owner, sortKey string, ws []store.Widget) int64 {
	t.Helper()
	id, err := db.InsertDashboard(context.Background(),
		store.Dashboard{Owner: owner, Title: "D " + sortKey, SortKey: sortKey, Sidebar: true}, ws,
		store.AuditEntry{Actor: "agent", Action: "dashboard.create"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// archiveDashboardDaysAgo sets a dashboard's archived_at using the RFC3339
// format the reporting writers use, n days in the past. ExecForTest
// bypasses SetDashboardsArchived, which is how a system dashboard's
// archived_at gets forced for the system-row test: production code never
// archives one.
func archiveDashboardDaysAgo(t *testing.T, db *DB, id int64, n int) {
	t.Helper()
	if _, err := db.ExecForTest(
		`UPDATE dashboards SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', ?) WHERE id=?`,
		daysAgoModifier(n), id); err != nil {
		t.Fatal(err)
	}
}

func archiveWidgetDaysAgo(t *testing.T, db *DB, id int64, n int) {
	t.Helper()
	if _, err := db.ExecForTest(
		`UPDATE widgets SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', ?) WHERE id=?`,
		daysAgoModifier(n), id); err != nil {
		t.Fatal(err)
	}
}

func daysAgoModifier(n int) string {
	return "-" + strconv.Itoa(n) + " days"
}

// auditRow is one audit_log row as auditRows reads it.
type auditRow struct{ Actor, Subject, Detail string }

func auditRows(t *testing.T, db *DB, action string) []auditRow {
	t.Helper()
	rows, err := db.db.QueryContext(context.Background(),
		`SELECT actor, subject, detail FROM audit_log WHERE action=? ORDER BY rowid`, action)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var r auditRow
		if err := rows.Scan(&r.Actor, &r.Subject, &r.Detail); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func contains(ids []int64, want int64) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

// TestPurgeArchivedAgesOutWidgetDashboardAndProject checks the 30-day
// boundary independently for each kind: 31 days ago is purged, 29 days
// ago survives.
func TestPurgeArchivedAgesOutWidgetDashboardAndProject(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	oldProject := createPurgeableProject(t, db, "old")
	archiveProjectDaysAgo(t, db, oldProject, 31)
	recentProject := createPurgeableProject(t, db, "recent")
	archiveProjectDaysAgo(t, db, recentProject, 29)

	oldDash := createPurgeableDashboard(t, db, store.OwnerUser, "a", []store.Widget{
		{SortKey: "a", Width: 1, Height: 1, Name: "w1", SourceType: "events", Source: "x"},
	})
	archiveDashboardDaysAgo(t, db, oldDash, 31)
	recentDash := createPurgeableDashboard(t, db, store.OwnerUser, "b", nil)
	archiveDashboardDaysAgo(t, db, recentDash, 29)

	// A widget on its own (its dashboard stays live) also ages out on its
	// own timer.
	liveDash := createPurgeableDashboard(t, db, store.OwnerUser, "c", []store.Widget{
		{SortKey: "a", Width: 1, Height: 1, Name: "old-widget", SourceType: "events", Source: "x"},
		{SortKey: "b", Width: 1, Height: 1, Name: "recent-widget", SourceType: "events", Source: "y"},
	})
	widgets, err := db.ListWidgets(ctx, liveDash)
	if err != nil {
		t.Fatal(err)
	}
	var oldWidget, recentWidget int64
	for _, w := range widgets {
		if w.Name == "old-widget" {
			oldWidget = w.ID
		} else {
			recentWidget = w.ID
		}
	}
	archiveWidgetDaysAgo(t, db, oldWidget, 31)
	archiveWidgetDaysAgo(t, db, recentWidget, 29)

	res, err := db.PurgeArchived(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}

	if !contains(res.Projects, oldProject) || contains(res.Projects, recentProject) {
		t.Errorf("Projects purged = %v, want %d only", res.Projects, oldProject)
	}
	if !contains(res.Dashboards, oldDash) || contains(res.Dashboards, recentDash) {
		t.Errorf("Dashboards purged = %v, want %d only", res.Dashboards, oldDash)
	}
	if !contains(res.Widgets, oldWidget) || contains(res.Widgets, recentWidget) {
		t.Errorf("Widgets purged = %v, want %d only", res.Widgets, oldWidget)
	}

	if _, err := db.GetDashboard(ctx, oldDash); err == nil {
		t.Error("old dashboard still exists")
	}
	if _, err := db.GetDashboard(ctx, recentDash); err != nil {
		t.Errorf("recent dashboard gone: %v", err)
	}
	// Cascade: the old dashboard's widget goes with it.
	if ws, err := db.ListWidgets(ctx, oldDash); err != nil || len(ws) != 0 {
		t.Errorf("old dashboard's widgets = %v, %v, want none (dashboard gone)", ws, err)
	}

	if _, err := db.GetWidget(ctx, oldWidget); err == nil {
		t.Error("old standalone widget still exists")
	}
	if _, err := db.GetWidget(ctx, recentWidget); err != nil {
		t.Errorf("recent standalone widget gone: %v", err)
	}
	// The dashboard the standalone widgets live on must survive: it was
	// never archived itself.
	if _, err := db.GetDashboard(ctx, liveDash); err != nil {
		t.Errorf("live dashboard gone: %v", err)
	}
}

// TestPurgeArchivedDeletesProjectData checks a purged project's dependent
// rows go with it, reusing DeleteProjectData's own table list guarantee
// (fk_test.go / errors_test.go already cover that list's completeness).
func TestPurgeArchivedDeletesProjectData(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	id := createPurgeableProject(t, db, "app")

	audit := store.AuditEntry{Actor: "test", Action: "attribute.block"}
	if err := db.BlockAttribute(ctx, id, "email", audit); err != nil {
		t.Fatal(err)
	}
	if err := db.RenameAttribute(ctx, id, "tier", "plan", audit); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecForTest(
		`INSERT INTO usage_history (key, project_id, measured_at, value) VALUES ('file_bytes', ?, '2026-01-01', 1)`, id); err != nil {
		t.Fatal(err)
	}
	if err := db.InsertIngestKey(ctx, store.RegistryKey{Key: "ak_x", ProjectID: id, Label: "web"},
		store.AuditEntry{Actor: "test", Action: "key.issue", Subject: "1/web"}); err != nil {
		t.Fatal(err)
	}
	archiveProjectDaysAgo(t, db, id, 31)

	if _, err := db.PurgeArchived(ctx, 30); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{
		`SELECT COUNT(*) FROM usage_history WHERE project_id=?`,
		`SELECT COUNT(*) FROM ingest_keys WHERE project_id=?`,
		`SELECT COUNT(*) FROM rules WHERE project_id=?`,
		`SELECT COUNT(*) FROM projects WHERE id=?`,
	} {
		var n int
		if err := db.db.QueryRowContext(ctx, q, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Errorf("%s = %d, want 0", q, n)
		}
	}
}

// TestPurgeArchivedZeroDaysIsNoOp checks days<=0 purges nothing, even a
// project archived long ago.
func TestPurgeArchivedZeroDaysIsNoOp(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	id := createPurgeableProject(t, db, "old")
	archiveProjectDaysAgo(t, db, id, 3650)

	res, err := db.PurgeArchived(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Projects) != 0 || len(res.Dashboards) != 0 || len(res.Widgets) != 0 {
		t.Errorf("PurgeArchived(0) = %+v, want an empty result", res)
	}
	var got int64
	if err := db.db.QueryRowContext(ctx, `SELECT id FROM projects WHERE id=?`, id).Scan(&got); err != nil {
		t.Errorf("project purged despite days=0: %v", err)
	}
}

// TestPurgeArchivedParsesLegacyProjectTimestampFormat checks that
// projects.archived_at, always written as datetime('now') ("YYYY-MM-DD
// HH:MM:SS", no 'T'/'Z' — unlike dashboards' and widgets' RFC3339), is
// still judged correctly: julianday() must parse this format too, not
// just the RFC3339 one the newer tables use.
func TestPurgeArchivedParsesLegacyProjectTimestampFormat(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	id := createPurgeableProject(t, db, "legacy")
	if _, err := db.ExecForTest(
		`UPDATE projects SET archived_at = '2000-01-01 00:00:00' WHERE id=?`, id); err != nil {
		t.Fatal(err)
	}

	res, err := db.PurgeArchived(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(res.Projects, id) {
		t.Errorf("Projects purged = %v, want %d (legacy timestamp format)", res.Projects, id)
	}
}

// TestPurgeArchivedWritesOneAuditRowPerKind checks the actor and action
// PurgeArchived's own audit rows carry.
func TestPurgeArchivedWritesOneAuditRowPerKind(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	project := createPurgeableProject(t, db, "app")
	archiveProjectDaysAgo(t, db, project, 31)

	dash := createPurgeableDashboard(t, db, store.OwnerUser, "a", []store.Widget{
		{SortKey: "a", Width: 1, Height: 1, Name: "w1", SourceType: "events", Source: "x"},
	})
	archiveDashboardDaysAgo(t, db, dash, 31)

	standaloneDash := createPurgeableDashboard(t, db, store.OwnerUser, "b", []store.Widget{
		{SortKey: "a", Width: 1, Height: 1, Name: "w2", SourceType: "events", Source: "y"},
	})
	widgets, err := db.ListWidgets(ctx, standaloneDash)
	if err != nil {
		t.Fatal(err)
	}
	archiveWidgetDaysAgo(t, db, widgets[0].ID, 31)

	if _, err := db.PurgeArchived(ctx, 30); err != nil {
		t.Fatal(err)
	}

	for action, wantSubject := range map[string]string{
		"project.purge":   strconv.FormatInt(project, 10),
		"dashboard.purge": "dashboard/" + strconv.FormatInt(dash, 10),
		"widget.purge":    "widget/" + strconv.FormatInt(widgets[0].ID, 10),
	} {
		rows := auditRows(t, db, action)
		if len(rows) != 1 {
			t.Fatalf("%s: audit rows = %d, want 1", action, len(rows))
		}
		if rows[0].Actor != "retention" {
			t.Errorf("%s: actor = %q, want retention", action, rows[0].Actor)
		}
		if rows[0].Subject != wantSubject {
			t.Errorf("%s: subject = %q, want %q", action, rows[0].Subject, wantSubject)
		}
	}
}

// TestPurgeArchivedNeverSelectsSystemDashboards checks the owner='user'
// guard: even a system dashboard forced into an archived state (never
// happens through production code, which never archives one) must not be
// purged.
func TestPurgeArchivedNeverSelectsSystemDashboards(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	sysDash := createPurgeableDashboard(t, db, store.OwnerSystem, "a", nil)
	archiveDashboardDaysAgo(t, db, sysDash, 3650)

	res, err := db.PurgeArchived(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if contains(res.Dashboards, sysDash) {
		t.Errorf("Dashboards purged = %v, must never include a system dashboard", res.Dashboards)
	}
	if _, err := db.GetDashboard(ctx, sysDash); err != nil {
		t.Errorf("system dashboard purged: %v", err)
	}
}

// TestPurgeArchivedNeverSelectsWidgetsOnSystemDashboards checks the
// defense-in-depth guard on the widget query itself: a widget on a system
// dashboard, forced into an archived state (never happens through
// production code), must not be purged even though its own archived_at
// alone would otherwise qualify it.
func TestPurgeArchivedNeverSelectsWidgetsOnSystemDashboards(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	sysDash := createPurgeableDashboard(t, db, store.OwnerSystem, "a", []store.Widget{
		{SortKey: "a", Width: 1, Height: 1, Name: "w1", SourceType: "events", Source: "x"},
	})
	widgets, err := db.ListWidgets(ctx, sysDash)
	if err != nil {
		t.Fatal(err)
	}
	archiveWidgetDaysAgo(t, db, widgets[0].ID, 3650)

	res, err := db.PurgeArchived(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if contains(res.Widgets, widgets[0].ID) {
		t.Errorf("Widgets purged = %v, must never include one on a system dashboard", res.Widgets)
	}
	if _, err := db.GetWidget(ctx, widgets[0].ID); err != nil {
		t.Errorf("widget on a system dashboard purged: %v", err)
	}
}

// TestPurgeArchivedContinuesPastAFailedItem checks that one item's delete
// failing does not abort the rest of the pass: a trigger makes one
// project's rules delete fail (rolling back its own transaction only),
// while a second, otherwise identical project must still be purged, and
// the error for the first must still be reported.
func TestPurgeArchivedContinuesPastAFailedItem(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()

	bad := createPurgeableProject(t, db, "bad")
	archiveProjectDaysAgo(t, db, bad, 31)
	good := createPurgeableProject(t, db, "good")
	archiveProjectDaysAgo(t, db, good, 31)

	if err := db.BlockAttribute(ctx, bad, "email", store.AuditEntry{Actor: "test", Action: "attribute.block"}); err != nil {
		t.Fatal(err)
	}
	// Fails only bad's own rules delete, so only its purge transaction
	// rolls back; good's must still commit.
	if _, err := db.ExecForTest(fmt.Sprintf(
		`CREATE TRIGGER fail_bad_rules BEFORE DELETE ON rules WHEN OLD.project_id = %d
		 BEGIN SELECT RAISE(FAIL, 'boom'); END`, bad)); err != nil {
		t.Fatal(err)
	}

	res, err := db.PurgeArchived(ctx, 30)
	if err == nil {
		t.Fatal("want an error reported for the failed item")
	}
	if !contains(res.Projects, good) {
		t.Errorf("Projects purged = %v, want %d to still be purged", res.Projects, good)
	}
	if contains(res.Projects, bad) {
		t.Errorf("Projects purged = %v, want %d absent (its delete failed)", res.Projects, bad)
	}
	var n int
	if err := db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE id=?`, bad).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Errorf("failed project's row count = %d, want 1 (its transaction rolled back)", n)
	}
	var gone int
	if err := db.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE id=?`, good).Scan(&gone); err != nil {
		t.Fatal(err)
	}
	if gone != 0 {
		t.Errorf("good project's row count = %d, want 0 (purged)", gone)
	}
}

// TestPurgeArchivedDeletesGroupNameWithLastDashboard checks a purge takes a
// group's name with its last dashboard (migration 031's triggers), and
// keeps it while another member remains.
func TestPurgeArchivedDeletesGroupNameWithLastDashboard(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	a := store.AuditEntry{Actor: "agent", Action: "dashboard.group.create"}
	named := func(sortKeys ...string) []int64 {
		t.Helper()
		ds := make([]store.Dashboard, len(sortKeys))
		for i, k := range sortKeys {
			ds[i] = store.Dashboard{Owner: store.OwnerUser, Title: "D " + k, SortKey: k, Sidebar: true}
		}
		ds[0].GroupTitle = "Named " + sortKeys[0]
		ids, err := db.InsertDashboardGroup(ctx, ds, nil, a)
		if err != nil {
			t.Fatal(err)
		}
		return ids
	}
	whole := named("a", "b")
	partial := named("c", "d")
	for _, id := range whole {
		archiveDashboardDaysAgo(t, db, id, 3650)
	}
	archiveDashboardDaysAgo(t, db, partial[1], 3650)

	if _, err := db.PurgeArchived(ctx, 30); err != nil {
		t.Fatal(err)
	}
	got := groupNames(t, db)
	if len(got) != 1 || got[partial[0]] != "Named c" {
		t.Errorf("names after purge = %v, want only %d=Named c", got, partial[0])
	}
}

func TestPurgeArchivedDeletesAgedFormsWithSubmissions(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mk := func(projectID int64, form, id string) {
		n := newSub(id, map[string]string{"email": id + "@x.io"})
		n.Submission.ProjectID, n.Event.ProjectID, n.Submission.Form = projectID, projectID, form
		n.Event.Attributes = map[string]string{"form": form}
		if _, _, err := db.WriteSubmission(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []struct {
		project int64
		form    string
	}{{1, "old"}, {1, "recent"}, {1, "active"}, {2, "old"}} {
		mk(f.project, f.form, fmt.Sprintf("%d-%s", f.project, f.form))
		if err := db.ApproveForm(ctx, f.project, f.form, []string{"email"}, formsNow, store.AuditEntry{Action: "form.approve"}); err != nil {
			t.Fatal(err)
		}
		mk(f.project, f.form, fmt.Sprintf("%d-%s-2", f.project, f.form))
	}
	attributeAll(t, db, nil)
	archive := func(project int64, form string, days int) {
		if _, err := db.ExecForTest(
			`UPDATE forms SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', ?) WHERE project_id=? AND name=?`,
			daysAgoModifier(days), project, form); err != nil {
			t.Fatal(err)
		}
	}
	archive(1, "old", 40)
	archive(2, "old", 40)
	archive(1, "recent", 5)

	res, err := db.PurgeArchived(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"1/old", "2/old"}; len(res.Forms) != 2 || !(res.Forms[0] == want[0] && res.Forms[1] == want[1] || res.Forms[0] == want[1] && res.Forms[1] == want[0]) {
		t.Fatalf("Forms = %v, want %v", res.Forms, want)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM forms`); c != 2 {
		t.Fatalf("%d forms left", c)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE form='old'`); c != 0 {
		t.Fatalf("%d submissions of purged forms left", c)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions`); c != 4 {
		t.Fatalf("%d submissions left, want 4", c)
	}
	// The purged forms' queued events went with their submissions.
	if us, err := db.UnloggedEvents(ctx, 100); err != nil || len(us) != 2 {
		t.Fatalf("unlogged = %+v, %v; want the other two forms' events", us, err)
	}
	rows := auditRows(t, db, "form.purge")
	if len(rows) != 2 {
		t.Fatalf("audit = %+v", rows)
	}
	for _, r := range rows {
		if r.Actor != "retention" || (r.Subject != "form/1/old" && r.Subject != "form/2/old") {
			t.Fatalf("audit row = %+v", r)
		}
	}
	// days <= 0 purges nothing, and a second pass finds nothing.
	if res, err := db.PurgeArchived(ctx, 30); err != nil || len(res.Forms) != 0 {
		t.Fatalf("second pass: %+v %v", res, err)
	}
}

// TestPurgeArchivedDeletesAgedSubmissions: a submission archived on its
// own is purged RETENTION_ARCHIVED_DAYS after archiving, with one audit
// row per project counting them; an active or recently archived one
// stays, and so does the form.
func TestPurgeArchivedDeletesAgedSubmissions(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	for _, k := range []struct {
		project int64
		id      string
	}{{1, "old1"}, {1, "old2"}, {1, "recent"}, {1, "active"}, {2, "old3"}} {
		n := newSub(k.id, map[string]string{"email": k.id + "@x.io"})
		n.Submission.ProjectID, n.Event.ProjectID = k.project, k.project
		if _, _, err := db.WriteSubmission(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	attributeAll(t, db, nil) // a draft's submissions write no event
	archive := func(id string, days int) {
		if _, err := db.ExecForTest(
			`UPDATE submissions SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', ?) WHERE id=?`,
			daysAgoModifier(days), id); err != nil {
			t.Fatal(err)
		}
	}
	archive("old1", 40)
	archive("old2", 31)
	archive("old3", 40)
	archive("recent", 5)
	res, err := db.PurgeArchived(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if res.Submissions != 3 || len(res.Forms) != 0 {
		t.Fatalf("result = %+v, want 3 submissions and no form", res)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions`); c != 2 {
		t.Fatalf("%d submissions left, want recent and active", c)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM forms`); c != 2 {
		t.Fatalf("%d forms left, want both", c)
	}
	rows := auditRows(t, db, "submission.purge")
	if len(rows) != 2 || rows[0].Subject != "project/1" || rows[0].Detail != "2 purged" ||
		rows[1].Subject != "project/2" || rows[1].Detail != "1 purged" || rows[0].Actor != "retention" {
		t.Fatalf("audit = %+v", rows)
	}
	if res, err := db.PurgeArchived(ctx, 30); err != nil || res.Submissions != 0 {
		t.Fatalf("second pass: %+v %v", res, err)
	}
}

// TestPurgeArchivedKeepsAQueuedConversion: an archived submission whose
// $form_submit event still waits, to be attributed or to be logged, holds
// its only copy, so the purge leaves it for a pass after the job.
func TestPurgeArchivedKeepsAQueuedConversion(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, newSub("s0", map[string]string{"email": "a@x.io"}))
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow, formAudit); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, db, newSub("s1", map[string]string{"email": "b@x.io"}))
	if _, err := db.ExecForTest(`UPDATE submissions SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', '-40 days') WHERE id='s1'`); err != nil {
		t.Fatal(err)
	}
	if res, err := db.PurgeArchived(ctx, 30); err != nil || res.Submissions != 0 {
		t.Fatalf("pending: %+v, %v; want nothing purged", res, err)
	}
	attributeAll(t, db, nil)
	if us, _ := db.UnloggedEvents(ctx, 10); len(us) != 1 {
		t.Fatalf("unlogged = %+v, want s1's event", us)
	}
	if res, err := db.PurgeArchived(ctx, 30); err != nil || res.Submissions != 0 {
		t.Fatalf("unlogged: %+v, %v; want nothing purged", res, err)
	}
	if err := db.MarkLogged(ctx, []store.UnloggedEvent{{ProjectID: 1, ID: "s1"}}); err != nil {
		t.Fatal(err)
	}
	if res, err := db.PurgeArchived(ctx, 30); err != nil || res.Submissions != 1 {
		t.Fatalf("logged: %+v, %v; want s1 purged", res, err)
	}
}

// A purged project takes its forms and submissions (projectTables) and
// reports no form of its own: the project row is the one purge.
func TestPurgeArchivedProjectTakesItsForms(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	id := createPurgeableProject(t, db, "forms-project")
	n := newSub("p1", map[string]string{"email": "a@x.io"})
	n.Submission.ProjectID, n.Event.ProjectID = id, id
	if _, _, err := db.WriteSubmission(ctx, n); err != nil {
		t.Fatal(err)
	}
	archiveProjectDaysAgo(t, db, id, 40)
	if _, err := db.ExecForTest(
		`UPDATE forms SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', '-40 days') WHERE project_id=?`, id); err != nil {
		t.Fatal(err)
	}
	res, err := db.PurgeArchived(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(res.Projects, id) || len(res.Forms) != 0 {
		t.Fatalf("result = %+v", res)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM forms WHERE project_id=?`, id) +
		countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE project_id=?`, id); c != 0 {
		t.Fatalf("%d form rows left", c)
	}
}

func TestPurgeArchivedTakesAlerts(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	p := createPurgeableProject(t, db, "app")
	old, recent := newAlert(t, db, p, "old"), newAlert(t, db, p, "recent")
	if ok, err := db.RecordAlertEvaluation(ctx, store.AlertResult{AlertID: old.ID, Revision: old.Revision, Eval: evalOf(old, alertAt, 1)}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	for id, days := range map[int64]int{old.ID: 40, recent.ID: 10} {
		if _, err := db.ExecForTest(`UPDATE alerts SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ','now', ?) WHERE id=?`, daysAgoModifier(days), id); err != nil {
			t.Fatal(err)
		}
	}
	res, err := db.PurgeArchived(ctx, 30)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Alerts, []int64{old.ID}) {
		t.Fatalf("Alerts = %v, want [%d]", res.Alerts, old.ID)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM alerts WHERE id=?`, old.ID); n != 0 {
		t.Errorf("old alert left")
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM alert_evaluations`); n != 0 {
		t.Errorf("evaluations left: %d", n)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM alerts WHERE id=?`, recent.ID); n != 1 {
		t.Errorf("recent alert gone")
	}
	rows := auditRows(t, db, "alert.purge")
	if len(rows) != 1 || rows[0].Actor != "retention" || rows[0].Subject != alertSubject(old.ID) {
		t.Errorf("audit = %+v", rows)
	}
}

// TestPurgedAlertIDIsNeverReused: a purged alert's id is not issued
// again, even when it was the highest, so an old notification's alert_id
// or link never names a new alert.
func TestPurgedAlertIDIsNeverReused(t *testing.T) {
	db := newTestDB(t)
	ctx := context.Background()
	p := createPurgeableProject(t, db, "app")
	newAlert(t, db, p, "kept")
	last := newAlert(t, db, p, "last")
	if _, err := db.ExecForTest(`UPDATE alerts SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ','now','-40 days') WHERE id=?`, last.ID); err != nil {
		t.Fatal(err)
	}
	if res, err := db.PurgeArchived(ctx, 30); err != nil || !reflect.DeepEqual(res.Alerts, []int64{last.ID}) {
		t.Fatalf("purge = %+v, %v", res.Alerts, err)
	}
	if next := newAlert(t, db, p, "next"); next.ID <= last.ID {
		t.Fatalf("new alert id %d, want above the purged %d", next.ID, last.ID)
	}
}

// markSpam puts submission id in the spam view, days ago.
func markSpam(t *testing.T, db *DB, id string, days int) {
	t.Helper()
	if _, err := db.ExecForTest(
		`UPDATE submissions SET spam_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', ?), spam_by='ai' WHERE id=?`,
		daysAgoModifier(days), id); err != nil {
		t.Fatal(err)
	}
}

func TestPurgeSpamOldOnly(t *testing.T) {
	db := spamDB(t, "old", "recent", "inbox")
	ctx := context.Background()
	markSpam(t, db, "old", 31)
	markSpam(t, db, "recent", 29)
	if n, err := db.PurgeSpam(ctx, 0); err != nil || n != 0 {
		t.Fatalf("days 0: %d, %v; want nothing", n, err)
	}
	n, err := db.PurgeSpam(ctx, 30)
	if err != nil || n != 1 {
		t.Fatalf("PurgeSpam = %d, %v; want 1", n, err)
	}
	if got := submissionIDs(t, db, store.ViewInbox); !reflect.DeepEqual(got, []string{"inbox"}) {
		t.Fatalf("inbox = %v", got)
	}
	if got := submissionIDs(t, db, store.ViewSpam); !reflect.DeepEqual(got, []string{"recent"}) {
		t.Fatalf("spam left = %v", got)
	}
	rows := auditRows(t, db, "submission.purge")
	if len(rows) != 1 || rows[0].Actor != "retention" || rows[0].Subject != "project/1" || rows[0].Detail != "1 purged (spam)" {
		t.Fatalf("audit = %+v", rows)
	}
	if n, err := db.PurgeSpam(ctx, 30); err != nil || n != 0 {
		t.Fatalf("second pass = %d, %v", n, err)
	}
}

// Expired spam goes with the $form_submit event it holds (pending_event,
// never attributed while it is spam); a row whose event already reached
// the outbox (unlogged_event) waits until that event is written.
func TestPurgeSpamDeletesHeldEventKeepsOutbox(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, newSub("s0", nil))
	approve(t, db, `[]`)
	mustWrite(t, db, newSub("logged", nil))
	// "logged" is attributed before it is marked: its event is in the outbox.
	attributeAll(t, db, nil)
	mustWrite(t, db, newSub("held", nil)) // pending_event, never attributed
	markSpam(t, db, "held", 31)
	markSpam(t, db, "logged", 31)
	if n := countWhere(t, db, `id='held' AND pending_event IS NOT NULL`); n != 1 {
		t.Fatalf("held row holds no pending event (%d)", n)
	}
	if n := countWhere(t, db, `id='logged' AND unlogged_event IS NOT NULL`); n != 1 {
		t.Fatalf("logged row has no outbox event (%d)", n)
	}
	n, err := db.PurgeSpam(ctx, 30)
	if err != nil || n != 1 {
		t.Fatalf("PurgeSpam = %d, %v; want the held row deleted", n, err)
	}
	if got := submissionIDs(t, db, store.ViewSpam); !reflect.DeepEqual(got, []string{"logged"}) {
		t.Fatalf("spam = %v; want the outbox row kept", got)
	}
}

// countWhere counts the submissions matching cond.
func countWhere(t *testing.T, db *DB, cond string) int {
	t.Helper()
	var n int
	if err := db.db.QueryRow(`SELECT count(*) FROM submissions WHERE ` + cond).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// An archived spam row holding its event goes at its archived deadline
// too, so the earlier of the two deadlines holds for it as well.
func TestPurgeArchivedDeletesHeldSpam(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, newSub("s0", nil))
	approve(t, db, `[]`)
	mustWrite(t, db, newSub("held", nil))
	mustWrite(t, db, newSub("genuine", nil))
	if _, err := db.SetSubmissionsArchived(ctx, 1, []string{"held", "genuine"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecForTest(`UPDATE submissions SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', '-31 days') WHERE id IN ('held','genuine')`); err != nil {
		t.Fatal(err)
	}
	markSpam(t, db, "held", 1)
	res, err := db.PurgeArchived(ctx, 30)
	if err != nil || res.Submissions != 1 {
		t.Fatalf("PurgeArchived = %+v, %v; want the spam row purged with its held event", res, err)
	}
	if n := countWhere(t, db, `id='held'`); n != 0 {
		t.Fatal("held spam row survived")
	}
	// A genuine archived row still waits for its event to be written.
	if n := countWhere(t, db, `id='genuine'`); n != 1 {
		t.Fatal("genuine archived row with a waiting event was purged")
	}
}

// A row archived long ago and marked spam today goes with the archived
// pass: the earlier deadline wins.
func TestSpamMarkKeepsArchiveDeadline(t *testing.T) {
	db := spamDB(t, "s1")
	ctx := context.Background()
	if _, err := db.SetSubmissionsArchived(ctx, 1, []string{"s1"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecForTest(`UPDATE submissions SET archived_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', '-31 days') WHERE id='s1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetSubmissionsSpam(ctx, 1, []string{"s1"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if n, err := db.PurgeSpam(ctx, 30); err != nil || n != 0 {
		t.Fatalf("PurgeSpam = %d, %v; spam is fresh", n, err)
	}
	res, err := db.PurgeArchived(ctx, 30)
	if err != nil || res.Submissions != 1 {
		t.Fatalf("PurgeArchived = %+v, %v; want the spam row purged by archived_at", res, err)
	}
}
