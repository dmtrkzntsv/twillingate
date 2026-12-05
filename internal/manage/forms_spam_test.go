package manage

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/shared/readsql"
	"github.com/dmtrkzntsv/twillingate/internal/store"
)

type spamCall struct {
	ids  []string
	spam bool
}

// spamCalls records what the spam operations hand the store.
var spamCalls = map[*formCalls][]spamCall{}

// SetSubmissionsSpam counts every id but "gone", which is already in the
// state asked for, and names the action as the real store does.
func (f *formCalls) SetSubmissionsSpam(_ context.Context, pid int64, ids []string, spam bool, a store.AuditEntry) (int, error) {
	spamCalls[f] = append(spamCalls[f], spamCall{ids: ids, spam: spam})
	n := 0
	for _, id := range ids {
		if id != "gone" {
			n++
		}
	}
	a.Action = "submission.not_spam"
	if spam {
		a.Action = "submission.spam"
	}
	f.audits = append(f.audits, a)
	return n, nil
}

func TestMarkSpamAndNotSpam(t *testing.T) {
	ctx := context.Background()
	ops, fc, pid := newFormOps(t)

	n, err := ops.MarkSpam(ctx, "alice", pid, []string{"a", "b", "gone"}, "ids: a, b, gone")
	if err != nil || n != 2 {
		t.Fatalf("MarkSpam = %d, %v; want 2, nil", n, err)
	}
	n, err = ops.MarkNotSpam(ctx, "alice", pid, []string{"a"}, "ids: a")
	if err != nil || n != 1 {
		t.Fatalf("MarkNotSpam = %d, %v; want 1, nil", n, err)
	}
	calls := spamCalls[fc]
	if len(calls) != 2 || !calls[0].spam || calls[1].spam || !slices.Equal(calls[0].ids, []string{"a", "b", "gone"}) {
		t.Errorf("store calls = %+v", calls)
	}
	if len(fc.audits) < 2 {
		t.Fatalf("audits = %+v", fc.audits)
	}
	last := fc.audits[len(fc.audits)-2:]
	if last[0].Action != "submission.spam" || last[1].Action != "submission.not_spam" ||
		last[0].Actor != "alice" || last[0].Detail != "ids: a, b, gone" ||
		last[0].Subject != "project/"+idSubject(pid) {
		t.Errorf("audits = %+v", last)
	}

	// An unknown project is refused before the store is asked.
	before := len(spamCalls[fc])
	for _, f := range []func(context.Context, string, int64, []string, string) (int, error){ops.MarkSpam, ops.MarkNotSpam} {
		if _, err := f(ctx, "alice", pid+1000, []string{"a"}, ""); !errors.Is(err, ErrNotFound) {
			t.Errorf("unknown project: err = %v, want ErrNotFound", err)
		}
	}
	if len(spamCalls[fc]) != before {
		t.Error("the store was asked about an unknown project")
	}
}

// seedSubmissions writes a form's rows straight into the store's file: one
// in the inbox, one archived, one in spam (archived too, which the spam
// view still holds), one in spam with a check pending.
func seedSubmissions(t *testing.T, path string, pid int64) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows := []struct {
		id, received, archived, spamAt, by, check string
		score                                     any
	}{
		{"in1", "2026-10-01T10:00:00Z", "", "", "", "", nil},
		{"ar1", "2026-10-02T10:00:00Z", "2026-10-03T10:00:00Z", "", "", "", nil},
		{"sp1", "2026-10-04T10:00:00Z", "2026-10-05T10:00:00Z", "2026-10-06T10:00:00Z", "ai", "done", 0.93},
		{"sp2", "2026-10-07T10:00:00Z", "", "2026-10-08T10:00:00Z", "user", "", nil},
		{"pe1", "2026-10-09T10:00:00Z", "", "", "", "pending", nil},
	}
	for _, r := range rows {
		_, err := db.Exec(`INSERT INTO submissions (project_id, id, form, received_at, fields,
			archived_at, spam_at, spam_by, spam_score, spam_check)
			VALUES (?, ?, 'contact', ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), ?, NULLIF(?, ''))`,
			pid, r.id, r.received, `{"email":"`+r.id+`@example.com"}`, r.archived, r.spamAt, r.by, r.score, r.check)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func spamFixture(t *testing.T, maxRows int) (*Ops, *formCalls, int64, *readsql.DB) {
	t.Helper()
	path := t.TempDir() + "/spam.db"
	ops, fc, pid := newFormOpsAt(t, path)
	seedSubmissions(t, path, pid)
	db, err := readsql.Open(path, 5*time.Second, maxRows)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	fc.seed(pid, "contact", store.FormApproved)
	return ops, fc, pid, db
}

func ids(res readsql.PageResult) []string {
	var out []string
	for _, r := range res.Rows {
		out = append(out, r[0])
	}
	return out
}

func TestSubmissionViewsOverRealRows(t *testing.T) {
	ctx := context.Background()
	_, fc, _, db := spamFixture(t, 2)
	f := fc.forms["contact"]

	for _, c := range []struct {
		view store.SubmissionView
		want []string
	}{
		{store.ViewInbox, []string{"pe1", "in1"}},
		{store.ViewArchived, []string{"ar1"}},
		{store.ViewSpam, []string{"sp2", "sp1"}},
	} {
		res, err := QuerySubmissions(ctx, db, f, c.view, readsql.Page{})
		if err != nil {
			t.Fatalf("%s: %v", c.view, err)
		}
		if got := ids(res); !slices.Equal(got, c.want) {
			t.Errorf("%s view = %v, want %v", c.view, got, c.want)
		}
	}

	// A column the table does not show is refused with the ones it does.
	if _, err := QuerySubmissions(ctx, db, f, store.ViewInbox,
		readsql.Page{Filters: []readsql.Filter{{Column: "nope", Op: "=", Values: []string{"x"}}}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown filter column: err = %v, want ErrInvalid", err)
	}
	if _, err := QuerySubmissions(ctx, db, f, store.ViewInbox,
		readsql.Page{Sort: &readsql.Sort{Column: "nope"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown sort column: err = %v, want ErrInvalid", err)
	}
	if _, err := QuerySubmissions(ctx, db, f, store.ViewInbox, readsql.Page{Distinct: "nope"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown distinct column: err = %v, want ErrInvalid", err)
	}
	// Distinct names the table's own columns.
	res, err := QuerySubmissions(ctx, db, f, store.ViewSpam, readsql.Page{Distinct: "email"})
	if err != nil || len(res.Rows) != 2 {
		t.Errorf("distinct email in spam = %v, %v", res.Rows, err)
	}

	// AllSubmissions pages past the handle's two-row limit, newest first.
	all, cols, rows, err := AllSubmissions(ctx, db, f, store.ViewSpam, readsql.Page{})
	if err != nil || !slices.Equal(all, []string{"sp2", "sp1"}) || len(cols) != 1+1 || len(rows) != 2 {
		t.Errorf("AllSubmissions spam = %v %v %v %v", all, cols, rows, err)
	}
	all, _, _, err = AllSubmissions(ctx, db, f, store.ViewInbox, readsql.Page{Sort: &readsql.Sort{Column: receivedColumn}})
	if err != nil || !slices.Equal(all, []string{"in1", "pe1"}) {
		t.Errorf("AllSubmissions inbox ascending = %v, %v", all, err)
	}
	// Three archived-or-inbox rows exceed the limit of two, so the loop pages.
	one, _, _, err := AllSubmissions(ctx, db, f, store.ViewInbox, readsql.Page{})
	if err != nil || len(one) != 2 {
		t.Errorf("AllSubmissions inbox = %v, %v", one, err)
	}
}

func TestExportSubmissionsByView(t *testing.T) {
	ctx := context.Background()
	ops, _, pid, db := spamFixture(t, 2)

	header, rows, err := ops.ExportSubmissions(ctx, db, pid, "contact", store.ViewSpam, readsql.Page{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(header, []string{receivedColumn, "email"}) || len(rows) != 2 || rows[0][1] != "sp2@example.com" {
		t.Errorf("spam export = %v %v", header, rows)
	}
	if _, _, err := ops.ExportSubmissions(ctx, db, pid, "missing", store.ViewSpam, readsql.Page{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown form: err = %v, want ErrNotFound", err)
	}
	if _, _, err := ops.ExportSubmissions(ctx, db, pid, "contact", store.ViewSpam,
		readsql.Page{Sort: &readsql.Sort{Column: "nope"}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown column: err = %v, want ErrInvalid", err)
	}
}

func TestSpamStates(t *testing.T) {
	ctx := context.Background()
	_, fc, _, db := spamFixture(t, 100)
	f := fc.forms["contact"]

	got, err := SpamStates(ctx, db, f, nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("no ids: %v, %v", got, err)
	}
	got, err = SpamStates(ctx, db, f, []string{"in1", "ar1", "sp1", "sp2", "pe1"})
	if err != nil {
		t.Fatal(err)
	}
	// Rows with no spam state at all are absent.
	if len(got) != 3 || got["in1"] != (store.SpamInfo{}) || got["ar1"] != (store.SpamInfo{}) {
		t.Fatalf("states = %+v", got)
	}
	sp1 := got["sp1"]
	if sp1.At == nil || !sp1.At.Equal(time.Date(2026, 10, 6, 10, 0, 0, 0, time.UTC)) ||
		sp1.By != "ai" || sp1.Check != "done" || sp1.Score == nil || *sp1.Score != 0.93 {
		t.Errorf("sp1 = %+v", sp1)
	}
	if sp2 := got["sp2"]; sp2.At == nil || sp2.By != "user" || sp2.Score != nil || sp2.Check != "" {
		t.Errorf("sp2 = %+v", sp2)
	}
	if pe := got["pe1"]; pe.At != nil || pe.Check != "pending" {
		t.Errorf("pe1 = %+v", pe)
	}
}

func TestPlaceholders(t *testing.T) {
	for n, want := range map[int]string{1: "?", 3: "?,?,?"} {
		if got := placeholders(n); got != want {
			t.Errorf("placeholders(%d) = %q, want %q", n, got, want)
		}
	}
}
