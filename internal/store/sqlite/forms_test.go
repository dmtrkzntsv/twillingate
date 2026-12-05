package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

var formsNow = time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)

// newSub is a submission to "contact" on project 1, received at formsNow.
func newSub(id string, fields map[string]string) store.NewSubmission {
	return store.NewSubmission{
		Submission: store.Submission{
			ProjectID: 1, ID: id, Form: "contact", ReceivedAt: formsNow,
			Fields: fields,
		},
		DraftUntil: formsNow.Add(7 * 24 * time.Hour),
		Event: store.Event{
			ID: id, ProjectID: 1, Family: store.FamilyProduct, EventName: "$form_submit",
			TS: formsNow, ReceivedAt: formsNow, Kind: "web",
			ActorKind: "user", ActorID: "a1", Host: "example.com", Path: "/contact",
			Attributes: map[string]string{"form": "contact"},
		},
	}
}

// newFormsDB is a migrated database with projects 1 "site" and 2
// "other": a form's notifications reference their project.
func newFormsDB(t *testing.T) *DB {
	t.Helper()
	db := newTestDB(t)
	execAll(t, db, `INSERT INTO projects (id, name, allowed_origins) VALUES (1, 'site', '[]'), (2, 'other', '[]')`)
	return db
}

func countRows(t *testing.T, db *DB, q string, args ...any) int {
	t.Helper()
	var n int
	if err := db.db.QueryRow(q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func storedFields(t *testing.T, db *DB, id string) map[string]string {
	t.Helper()
	var blob string
	if err := db.db.QueryRow(`SELECT fields FROM submissions WHERE project_id=1 AND id=?`, id).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(blob), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func formFieldNames(t *testing.T, db *DB) []string {
	t.Helper()
	var blob string
	if err := db.db.QueryRow(`SELECT fields FROM forms WHERE project_id=1 AND name='contact'`).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	var names []string
	if err := json.Unmarshal([]byte(blob), &names); err != nil {
		t.Fatal(err)
	}
	return names
}

func approve(t *testing.T, db *DB, expected string) {
	t.Helper()
	execAll(t, db, `UPDATE forms SET status='approved', expected_fields='`+expected+`', draft_until=NULL,
		approved_at='2026-10-06T11:00:00Z' WHERE project_id=1 AND name='contact'`)
}

func TestWriteSubmissionFirstCreatesDraft(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	form, inserted, err := db.WriteSubmission(ctx, newSub("s1", map[string]string{"name": "Ann", "email": "a@x.io"}))
	if err != nil || !inserted {
		t.Fatalf("inserted=%v err=%v", inserted, err)
	}
	if form.Status != store.FormDraft || form.Name != "contact" || form.ProjectID != 1 {
		t.Fatalf("form = %+v", form)
	}
	if form.DraftUntil == nil || !form.DraftUntil.Equal(formsNow.Add(7*24*time.Hour)) {
		t.Fatalf("draft_until = %v", form.DraftUntil)
	}
	if !form.CreatedAt.Equal(formsNow) {
		t.Fatalf("created_at = %v", form.CreatedAt)
	}
	if form.LastSubmittedAt == nil || !form.LastSubmittedAt.Equal(formsNow) {
		t.Fatalf("last_submitted_at = %v", form.LastSubmittedAt)
	}
	if want := []string{"email", "name"}; !reflect.DeepEqual(form.Fields, want) {
		t.Fatalf("fields = %v, want %v", form.Fields, want)
	}
	if got := storedFields(t, db, "s1"); !reflect.DeepEqual(got, map[string]string{"name": "Ann", "email": "a@x.io"}) {
		t.Fatalf("stored = %v", got)
	}
	var recv string
	var attribution *string
	if err := db.db.QueryRow(`SELECT received_at, attribution FROM submissions
		WHERE project_id=1 AND id='s1'`).Scan(&recv, &attribution); err != nil {
		t.Fatal(err)
	}
	if recv != "2026-10-06T12:00:00Z" || attribution != nil {
		t.Fatalf("row = %q %v, want no attribution stored as NULL", recv, attribution)
	}
}

// TestWriteSubmissionStoresAttribution: the attribution is a JSON object
// that leaves empty values out.
func TestWriteSubmissionStoresAttribution(t *testing.T) {
	db := newFormsDB(t)
	n := newSub("s1", map[string]string{"a": "1"})
	n.Submission.Attribution = store.Attribution{Referrer: "google", UTMSource: "x", UTMCampaign: "oct"}
	if _, _, err := db.WriteSubmission(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	var blob string
	if err := db.db.QueryRow(`SELECT attribution FROM submissions WHERE id='s1'`).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if want := `{"referrer":"google","utm_source":"x","utm_campaign":"oct"}`; blob != want {
		t.Fatalf("attribution = %s, want %s", blob, want)
	}
}

func TestWriteSubmissionMergesFieldNames(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	if _, _, err := db.WriteSubmission(ctx, newSub("s1", map[string]string{"name": "Ann"})); err != nil {
		t.Fatal(err)
	}
	later := newSub("s2", map[string]string{"company": "X", "name": "Bob"})
	later.Submission.ReceivedAt = formsNow.Add(time.Minute)
	later.Event.TS = later.Submission.ReceivedAt
	form, inserted, err := db.WriteSubmission(ctx, later)
	if err != nil || !inserted {
		t.Fatalf("inserted=%v err=%v", inserted, err)
	}
	if want := []string{"company", "name"}; !reflect.DeepEqual(form.Fields, want) {
		t.Fatalf("fields = %v, want %v", form.Fields, want)
	}
	if !form.LastSubmittedAt.Equal(formsNow.Add(time.Minute)) {
		t.Fatalf("last_submitted_at = %v", form.LastSubmittedAt)
	}
	// The draft_until of the first stands: later submissions do not extend it.
	if !form.DraftUntil.Equal(formsNow.Add(7 * 24 * time.Hour)) {
		t.Fatalf("draft_until = %v", form.DraftUntil)
	}
}

func TestWriteSubmissionDuplicateIDIsNoOp(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	if _, inserted, err := db.WriteSubmission(ctx, newSub("s1", map[string]string{"a": "1"})); err != nil || !inserted {
		t.Fatalf("first: inserted=%v err=%v", inserted, err)
	}
	// The retry carries another field: it must not leak into the form's names.
	form, inserted, err := db.WriteSubmission(ctx, newSub("s1", map[string]string{"a": "2", "b": "3"}))
	if err != nil || inserted {
		t.Fatalf("retry: inserted=%v err=%v", inserted, err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM submissions`); n != 1 {
		t.Fatalf("%d submissions", n)
	}
	if got := storedFields(t, db, "s1"); got["a"] != "1" {
		t.Fatalf("stored = %v", got)
	}
	if want := []string{"a"}; !reflect.DeepEqual(form.Fields, want) {
		t.Fatalf("fields = %v, want %v", form.Fields, want)
	}
}

func TestWriteSubmissionApprovedKeepsExpectedAndQueuesItsEvent(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	if _, _, err := db.WriteSubmission(ctx, newSub("s0", map[string]string{"name": "Ann"})); err != nil {
		t.Fatal(err)
	}
	approve(t, db, `["name"]`)
	execAll(t, db, `DELETE FROM submissions`)

	n := newSub("s1", map[string]string{"name": "Bob", "tracking": "zzz"})
	form, inserted, err := db.WriteSubmission(ctx, n)
	if err != nil || !inserted {
		t.Fatalf("inserted=%v err=%v", inserted, err)
	}
	if form.Status != store.FormApproved {
		t.Fatalf("form = %+v", form)
	}
	if got := storedFields(t, db, "s1"); !reflect.DeepEqual(got, map[string]string{"name": "Bob"}) {
		t.Fatalf("stored = %v, want only the expected field", got)
	}
	if want := []string{"name", "tracking"}; !reflect.DeepEqual(formFieldNames(t, db), want) {
		t.Fatalf("fields = %v, want %v (dropped names stay recorded)", formFieldNames(t, db), want)
	}
	attributeAll(t, db, nil)
	us, err := db.UnloggedEvents(ctx, 10)
	if err != nil || len(us) != 1 || us[0].Err != nil {
		t.Fatalf("unlogged = %+v, %v; want the one event", us, err)
	}
	e := us[0].Event
	if e.ID != "s1" || e.Family != store.FamilyProduct || e.EventName != "$form_submit" ||
		e.TS.Format(time.RFC3339) != "2026-10-06T12:00:00Z" || e.Kind != "web" || e.ActorKind != store.ActorUser ||
		e.ActorID != "a1" || e.Host != "example.com" || e.Path != "/contact" || e.Attributes["form"] != "contact" {
		t.Fatalf("event = %+v", e)
	}
	// The event's ts is the submission's received_at.
	var recv string
	if err := db.db.QueryRow(`SELECT received_at FROM submissions WHERE project_id=1 AND id='s1'`).Scan(&recv); err != nil {
		t.Fatal(err)
	}
	if recv != e.TS.Format(time.RFC3339) {
		t.Fatalf("received_at %q != event ts %v", recv, e.TS)
	}

	// A retry after the first succeeded writes no second event.
	if _, inserted, err := db.WriteSubmission(ctx, n); err != nil || inserted {
		t.Fatalf("retry: inserted=%v err=%v", inserted, err)
	}
	if c, err := db.UnloggedCount(ctx); err != nil || c != 1 {
		t.Fatalf("%d events in the outbox after retry, %v", c, err)
	}
}

// TestWriteSubmissionRetryAfterApprovalWritesNoEvent covers a JSON retry
// whose first attempt was stored as a draft: one row, still no event.
func TestWriteSubmissionRetryAfterApprovalWritesNoEvent(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	n := newSub("s1", map[string]string{"name": "Ann"})
	if _, _, err := db.WriteSubmission(ctx, n); err != nil {
		t.Fatal(err)
	}
	approve(t, db, `["name"]`)
	if _, inserted, err := db.WriteSubmission(ctx, n); err != nil || inserted {
		t.Fatalf("retry: inserted=%v err=%v", inserted, err)
	}
}

func TestWriteSubmissionRefusedWhenClosed(t *testing.T) {
	cases := []struct {
		name  string
		setup string // SQL run after the draft exists
	}{
		{"archived", `UPDATE forms SET archived_at='2026-10-06T11:00:00Z'`},
		{"draft expired", `UPDATE forms SET draft_until='2026-10-06T12:00:00Z'`},
		{"closed", `UPDATE forms SET closes_at='2026-10-06T11:59:59Z'`},
		{"approved and closed", `UPDATE forms SET status='approved', expected_fields='["a"]', draft_until=NULL, closes_at='2026-10-06T12:00:00Z'`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := newFormsDB(t)
			ctx := context.Background()
			if _, _, err := db.WriteSubmission(ctx, newSub("s0", map[string]string{"a": "1"})); err != nil {
				t.Fatal(err)
			}
			execAll(t, db, c.setup, `UPDATE forms SET return_url='https://site.com/back'`)
			subs := countRows(t, db, `SELECT COUNT(*) FROM submissions`)
			var fieldsBefore, lastBefore string
			if err := db.db.QueryRow(`SELECT fields, COALESCE(last_submitted_at,'') FROM forms`).Scan(&fieldsBefore, &lastBefore); err != nil {
				t.Fatal(err)
			}

			n := newSub("s1", map[string]string{"a": "1", "new": "x"})
			form, inserted, err := db.WriteSubmission(ctx, n)
			if !errors.Is(err, store.ErrFormClosed) || inserted {
				t.Fatalf("inserted=%v err=%v, want ErrFormClosed", inserted, err)
			}
			// The refusal hands back the form, so ingest can send the
			// visitor to its return_url with the error fragment.
			if form.Name != "contact" || form.ReturnURL != "https://site.com/back" {
				t.Fatalf("refused with form %+v, want the form as it stands", form)
			}
			if countRows(t, db, `SELECT COUNT(*) FROM submissions`) != subs {
				t.Fatal("a refused submission wrote rows")
			}
			var fieldsAfter, lastAfter string
			if err := db.db.QueryRow(`SELECT fields, COALESCE(last_submitted_at,'') FROM forms`).Scan(&fieldsAfter, &lastAfter); err != nil {
				t.Fatal(err)
			}
			if fieldsAfter != fieldsBefore || lastAfter != lastBefore {
				t.Fatal("a refused submission changed the form")
			}
		})
	}
}

// TestWriteSubmissionDraftUntilInPastRefusesAndRollsBack: a brand-new form
// is never refused (its draft_until is in the future), but a refusal must
// not leave a half-created row either way: the transaction rolls back.
func TestWriteSubmissionDraftUntilInPastRefusesAndRollsBack(t *testing.T) {
	db := newFormsDB(t)
	n := newSub("s1", map[string]string{"a": "1"})
	n.DraftUntil = formsNow.Add(-time.Hour)
	_, _, err := db.WriteSubmission(context.Background(), n)
	if !errors.Is(err, store.ErrFormClosed) {
		t.Fatalf("err = %v", err)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM forms`); c != 0 {
		t.Fatalf("%d forms left behind", c)
	}
}

func TestWriteSubmissionIsPerProject(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	other := newSub("s1", map[string]string{"a": "1"})
	other.Submission.ProjectID = 2
	other.Event.ProjectID = 2
	if _, _, err := db.WriteSubmission(ctx, newSub("s1", map[string]string{"a": "1"})); err != nil {
		t.Fatal(err)
	}
	if _, inserted, err := db.WriteSubmission(ctx, other); err != nil || !inserted {
		t.Fatalf("other project: inserted=%v err=%v", inserted, err)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM forms`); c != 2 {
		t.Fatalf("%d forms", c)
	}
}

// attributeAll runs what the jobs runner does for every pending
// submission, with the event as found returns it (nil: as it waits).
func attributeAll(t *testing.T, db *DB, found func(store.Event) store.Event) {
	t.Helper()
	ps, err := db.PendingSubmissions(context.Background(), formsNow.Add(100*24*time.Hour), 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range ps {
		ev := p.Event
		if found != nil {
			ev = found(ev)
		}
		if err := db.AttributeSubmission(context.Background(), p, ev); err != nil {
			t.Fatal(err)
		}
	}
}

// AttributeSubmission fills the outbox: the event reaches the files from
// there (raw-first PR 6).
func TestAttributeSubmissionFillsTheOutbox(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, newSub("s0", map[string]string{"name": "Ann"}))
	approve(t, db, `["name"]`)
	mustWrite(t, db, newSub("s1", map[string]string{"name": "Bob"}))
	ps, err := db.PendingSubmissions(ctx, formsNow.Add(time.Hour), 10)
	if err != nil || len(ps) == 0 {
		t.Fatalf("pending = %+v, %v", ps, err)
	}
	for _, p := range ps {
		if err := db.AttributeSubmission(ctx, p, p.Event); err != nil {
			t.Fatal(err)
		}
	}
	us, err := db.UnloggedEvents(ctx, 10)
	if err != nil || len(us) != 1 || us[0].Event.ID != "s1" {
		t.Fatalf("unlogged = %+v, %v; want only the approved form's s1", us, err)
	}
}

// A submission waits with the event the request built; an approved
// form's gets written by AttributeSubmission, with the attribution, and
// only once.
func TestSubmissionWaitsForItsAttribution(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	if _, _, err := db.WriteSubmission(ctx, newSub("s0", map[string]string{"name": "Ann"})); err != nil {
		t.Fatal(err)
	}
	approve(t, db, `["name"]`)
	if _, _, err := db.WriteSubmission(ctx, newSub("s1", map[string]string{"name": "Bob"})); err != nil {
		t.Fatal(err)
	}
	ps, err := db.PendingSubmissions(ctx, formsNow, 10)
	if err != nil || len(ps) != 2 {
		t.Fatalf("pending = %+v, %v", ps, err)
	}
	if ps[0].ID != "s0" || ps[0].WriteEvent || ps[1].ID != "s1" || !ps[1].WriteEvent ||
		ps[1].Event.ActorID != "a1" || ps[1].Event.EventName != store.FormSubmitEvent || !ps[1].ReceivedAt.Equal(formsNow) {
		t.Fatalf("pending = %+v", ps)
	}
	if early, _ := db.PendingSubmissions(ctx, formsNow.Add(-time.Second), 10); len(early) != 0 {
		t.Fatalf("pending before its arrival = %+v", early)
	}
	attributeAll(t, db, func(ev store.Event) store.Event { ev.ReferrerSource, ev.UTMSource = "google", "cpc"; return ev })
	var attr string
	if err := db.db.QueryRow(`SELECT attribution FROM submissions WHERE id='s1'`).Scan(&attr); err != nil ||
		attr != `{"referrer":"google","utm_source":"cpc"}` {
		t.Fatalf("attribution = %q, %v", attr, err)
	}
	us, err := db.UnloggedEvents(ctx, 10)
	if err != nil || len(us) != 1 || us[0].Event.ID != "s1" || us[0].Event.ReferrerSource != "google" {
		t.Fatalf("unlogged = %+v, %v; want s1 attributed to google (a draft's submission queues none)", us, err)
	}
	if left, _ := db.PendingSubmissions(ctx, formsNow.Add(time.Hour), 10); len(left) != 0 {
		t.Fatalf("still pending: %+v", left)
	}
	if err := db.AttributeSubmission(ctx, ps[1], ps[1].Event); err != nil {
		t.Fatalf("second AttributeSubmission: %v", err)
	}
	if c, err := db.UnloggedCount(ctx); err != nil || c != 1 {
		t.Fatalf("%d events queued after a second attribution, %v", c, err)
	}
}

// The connection hash ingest computed waits with the submission; a
// submission without one reads back "".
func TestPendingSubmissionKeepsItsConnection(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	n := newSub("s0", nil)
	n.ConnectionID = "h1"
	if _, _, err := db.WriteSubmission(ctx, n); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.WriteSubmission(ctx, newSub("s1", nil)); err != nil {
		t.Fatal(err)
	}
	ps, err := db.PendingSubmissions(ctx, formsNow, 10)
	if err != nil || len(ps) != 2 || ps[0].ConnectionID != "h1" || ps[1].ConnectionID != "" {
		t.Fatalf("pending = %+v, %v", ps, err)
	}
	attributeAll(t, db, nil)
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE pending_connection IS NOT NULL`); c != 0 {
		t.Fatalf("%d attributed submissions keep their connection hash", c)
	}
}

// A row whose pending event does not read comes back with its error, and
// with what else it read, so the job can clear it; it counts toward the
// limit like any other row, and is no error of the call.
func TestPendingSubmissionsReturnsAnUnreadableEventWithItsError(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	for _, id := range []string{"s0", "s1", "s2"} {
		n := newSub(id, nil)
		n.ConnectionID = "h-" + id
		if _, _, err := db.WriteSubmission(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	approve(t, db, `[]`)
	execAll(t, db, `UPDATE submissions SET pending_event='{', pending_write=1 WHERE id='s1'`)
	ps, err := db.PendingSubmissions(ctx, formsNow, 10)
	if err != nil {
		t.Fatalf("err = %v, want none: an unreadable row is not a failed call", err)
	}
	if len(ps) != 3 || ps[0].ID != "s0" || ps[1].ID != "s1" || ps[2].ID != "s2" {
		t.Fatalf("pending = %+v, want s0, s1 and s2", ps)
	}
	bad := ps[1]
	if bad.Err == nil || bad.ProjectID != 1 || !bad.ReceivedAt.Equal(formsNow) || bad.ConnectionID != "h-s1" {
		t.Fatalf("bad = %+v, want its error beside its project, arrival and connection", bad)
	}
	if !reflect.DeepEqual(bad.Event, store.Event{}) || bad.WriteEvent {
		t.Fatalf("bad = %+v, want a zero event that is not to be written", bad)
	}
	if ps[0].Err != nil || ps[2].Err != nil {
		t.Fatalf("readable rows carry an error: %v, %v", ps[0].Err, ps[2].Err)
	}
	if ps, err := db.PendingSubmissions(ctx, formsNow, 2); err != nil || len(ps) != 2 || ps[1].ID != "s1" {
		t.Fatalf("limit 2 = %+v, %v; want s0 and s1", ps, err)
	}
	// The job clears it as attributed with nothing: no attribution, no
	// event, its fields kept, out of the queue.
	if err := db.AttributeSubmission(ctx, bad, store.Event{}); err != nil {
		t.Fatalf("clearing: %v", err)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE id='s1' AND pending_event IS NULL
		AND attribution IS NULL AND fields='{}'`); c != 1 {
		t.Fatal("the cleared submission is not kept unattributed")
	}
	if us, err := db.UnloggedEvents(ctx, 10); err != nil || len(us) != 0 {
		t.Fatalf("outbox after clearing = %+v, %v; want empty", us, err)
	}
	if ps, _ := db.PendingSubmissions(ctx, formsNow, 10); len(ps) != 2 {
		t.Fatalf("pending after clearing = %+v, want s0 and s2", ps)
	}
}

// Erasure before the job: the submission is gone, and its event is never
// written.
func TestAttributeSubmissionAfterDeleteWritesNothing(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	if _, _, err := db.WriteSubmission(ctx, newSub("s0", nil)); err != nil {
		t.Fatal(err)
	}
	approve(t, db, `[]`)
	if _, _, err := db.WriteSubmission(ctx, newSub("s1", nil)); err != nil {
		t.Fatal(err)
	}
	ps, _ := db.PendingSubmissions(ctx, formsNow, 10)
	execAll(t, db, `DELETE FROM submissions WHERE id='s1'`)
	if err := db.AttributeSubmission(ctx, ps[1], ps[1].Event); err != nil {
		t.Fatal(err)
	}
	if us, err := db.UnloggedEvents(ctx, 10); err != nil || len(us) != 0 {
		t.Fatalf("outbox for a deleted submission = %+v, %v; want empty", us, err)
	}
}

// An approved form's attributed event also waits in the outbox
// (unlogged_event) until the job has written it to the event files;
// MarkLogged takes it out. A draft's submission never reaches it.
func TestAttributedEventWaitsUnloggedUntilMarked(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	if _, _, err := db.WriteSubmission(ctx, newSub("s0", nil)); err != nil {
		t.Fatal(err)
	}
	approve(t, db, `[]`)
	for _, id := range []string{"s1", "s2"} {
		if _, _, err := db.WriteSubmission(ctx, newSub(id, nil)); err != nil {
			t.Fatal(err)
		}
	}
	if us, err := db.UnloggedEvents(ctx, 10); err != nil || len(us) != 0 {
		t.Fatalf("unlogged before attribution = %+v, %v", us, err)
	}
	if n, err := db.UnloggedCount(ctx); err != nil || n != 0 {
		t.Fatalf("unlogged count before attribution = %d, %v", n, err)
	}
	attributeAll(t, db, func(ev store.Event) store.Event { ev.ReferrerSource = "google"; return ev })
	us, err := db.UnloggedEvents(ctx, 10)
	if err != nil || len(us) != 2 || us[0].ID != "s1" || us[1].ID != "s2" {
		t.Fatalf("unlogged = %+v, %v; want s1 and s2, not the draft's s0", us, err)
	}
	if u := us[0]; u.Err != nil || u.ProjectID != 1 || u.Event.ID != "s1" || u.Event.ProjectID != 1 ||
		u.Event.ReferrerSource != "google" || u.Event.EventName != store.FormSubmitEvent || !u.Event.TS.Equal(formsNow) {
		t.Fatalf("unlogged s1 = %+v, want the event as written", u)
	}
	if one, _ := db.UnloggedEvents(ctx, 1); len(one) != 1 || one[0].ID != "s1" {
		t.Fatalf("limit 1 = %+v, want s1", one)
	}
	if n, err := db.UnloggedCount(ctx); err != nil || n != 2 {
		t.Fatalf("unlogged count = %d, %v; want 2", n, err)
	}
	if err := db.MarkLogged(ctx, us[:1]); err != nil {
		t.Fatal(err)
	}
	if n, err := db.UnloggedCount(ctx); err != nil || n != 1 {
		t.Fatalf("unlogged count after marking s1 = %d, %v; want 1", n, err)
	}
	if left, err := db.UnloggedEvents(ctx, 10); err != nil || len(left) != 1 || left[0].ID != "s2" {
		t.Fatalf("unlogged after marking s1 = %+v, %v; want s2", left, err)
	}
	if err := db.MarkLogged(ctx, nil); err != nil {
		t.Fatalf("marking nothing: %v", err)
	}
}

// Archiving a submission leaves its unlogged event queued: the conversion
// happened, and the event holds no field.
func TestArchivedSubmissionKeepsItsOutbox(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	if _, _, err := db.WriteSubmission(ctx, newSub("s0", nil)); err != nil {
		t.Fatal(err)
	}
	approve(t, db, `[]`)
	if _, _, err := db.WriteSubmission(ctx, newSub("s1", nil)); err != nil {
		t.Fatal(err)
	}
	attributeAll(t, db, nil)
	if us, _ := db.UnloggedEvents(ctx, 10); len(us) != 1 {
		t.Fatalf("unlogged = %+v, want s1", us)
	}
	if _, err := db.SetSubmissionsArchived(ctx, 1, []string{"s1"}, true, store.AuditEntry{Actor: "t", Action: "submission.archive", Subject: "project/1"}); err != nil {
		t.Fatal(err)
	}
	if us, err := db.UnloggedEvents(ctx, 10); err != nil || len(us) != 1 {
		t.Fatalf("unlogged after archive = %+v, %v", us, err)
	}
}

// An outbox row that does not read comes back with its error and a zero
// event, so the job can mark it rather than meet it every minute.
func TestUnloggedEventsReturnsAnUnreadableRowWithItsError(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	if _, _, err := db.WriteSubmission(ctx, newSub("s0", nil)); err != nil {
		t.Fatal(err)
	}
	approve(t, db, `[]`)
	for _, id := range []string{"s1", "s2"} {
		if _, _, err := db.WriteSubmission(ctx, newSub(id, nil)); err != nil {
			t.Fatal(err)
		}
	}
	attributeAll(t, db, nil)
	execAll(t, db, `UPDATE submissions SET unlogged_event='{' WHERE id='s1'`)
	us, err := db.UnloggedEvents(ctx, 10)
	if err != nil || len(us) != 2 {
		t.Fatalf("unlogged = %+v, %v; want s1 and s2", us, err)
	}
	if u := us[0]; u.ID != "s1" || u.ProjectID != 1 || u.Err == nil || !reflect.DeepEqual(u.Event, store.Event{}) {
		t.Fatalf("unreadable = %+v, want its key and error beside a zero event", u)
	}
	if us[1].Err != nil || us[1].Event.ID != "s2" {
		t.Fatalf("readable = %+v", us[1])
	}
	if err := db.MarkLogged(ctx, us); err != nil {
		t.Fatal(err)
	}
	if left, _ := db.UnloggedEvents(ctx, 10); len(left) != 0 {
		t.Fatalf("unlogged after marking = %+v", left)
	}
}

// A row as migration 041 finds it (pending_event NULL) is attributed.
func TestSubmissionsFromBeforeTheMigrationAreNotPending(t *testing.T) {
	db := newFormsDB(t)
	if _, _, err := db.WriteSubmission(context.Background(), newSub("old", nil)); err != nil {
		t.Fatal(err)
	}
	execAll(t, db, `UPDATE submissions SET pending_event=NULL, pending_write=NULL`)
	if ps, err := db.PendingSubmissions(context.Background(), formsNow.Add(time.Hour), 10); err != nil || len(ps) != 0 {
		t.Fatalf("pending = %+v, %v", ps, err)
	}
}

func TestWriteSubmissionNilFieldsStoreAnObject(t *testing.T) {
	db := newFormsDB(t)
	if _, _, err := db.WriteSubmission(context.Background(), newSub("s1", nil)); err != nil {
		t.Fatal(err)
	}
	var blob string
	if err := db.db.QueryRow(`SELECT fields FROM submissions WHERE id='s1'`).Scan(&blob); err != nil {
		t.Fatal(err)
	}
	if blob != "{}" {
		t.Fatalf("fields = %q, want {}", blob)
	}
	if names := formFieldNames(t, db); len(names) != 0 {
		t.Fatalf("form fields = %v", names)
	}
}

// TestWriteSubmissionEventShapeIsTheStores: whatever family, name,
// attributes, id, project and ts the caller put on the event, the one
// written is the submission's $form_submit.
func TestWriteSubmissionEventShapeIsTheStores(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	if _, _, err := db.WriteSubmission(ctx, newSub("s0", map[string]string{"name": "Ann"})); err != nil {
		t.Fatal(err)
	}
	approve(t, db, `["name"]`)
	n := newSub("s1", map[string]string{"name": "Bob"})
	n.Event.Family = store.FamilyViews
	n.Event.EventName = "other"
	n.Event.Attributes = map[string]string{"form": "wrong", "extra": "x"}
	n.Event.ID, n.Event.ProjectID, n.Event.TS = "zzz", 9, formsNow.Add(48*time.Hour)
	if _, _, err := db.WriteSubmission(ctx, n); err != nil {
		t.Fatal(err)
	}
	attributeAll(t, db, nil)
	us, err := db.UnloggedEvents(ctx, 10)
	if err != nil || len(us) != 1 {
		t.Fatalf("unlogged = %+v, %v", us, err)
	}
	e := us[0].Event
	if e.ID != "s1" || e.ProjectID != 1 || e.Family != store.FamilyProduct || e.EventName != "$form_submit" ||
		e.TS.Format(time.RFC3339) != "2026-10-06T12:00:00Z" || len(e.Attributes) != 1 || e.Attributes["form"] != "contact" {
		t.Fatalf("event = %+v", e)
	}
}

// TestWriteSubmissionRetryOfStoredIDSucceedsAfterClose: the retry of an
// id already stored is a success, not a refusal, once the form has closed.
func TestWriteSubmissionRetryOfStoredIDSucceedsAfterClose(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	n := newSub("s1", map[string]string{"a": "1"})
	if _, _, err := db.WriteSubmission(ctx, n); err != nil {
		t.Fatal(err)
	}
	for _, closer := range []string{
		`UPDATE forms SET archived_at='2026-10-06T11:00:00Z'`,
		`UPDATE forms SET archived_at=NULL, closes_at='2026-10-06T11:00:00Z'`,
		`UPDATE forms SET closes_at=NULL, draft_until='2026-10-06T11:00:00Z'`,
	} {
		execAll(t, db, closer)
		form, inserted, err := db.WriteSubmission(ctx, n)
		if err != nil || inserted || form.Name != "contact" {
			t.Fatalf("%s: form=%+v inserted=%v err=%v", closer, form, inserted, err)
		}
		// A new id is still refused.
		if _, _, err := db.WriteSubmission(ctx, newSub("fresh", nil)); !errors.Is(err, store.ErrFormClosed) {
			t.Fatalf("%s: new id err = %v", closer, err)
		}
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions`); c != 1 {
		t.Fatalf("%d submissions", c)
	}
}

var formAudit = store.AuditEntry{Actor: "test", Action: "form.test", Subject: "form/1/contact"}

func mustWrite(t *testing.T, db *DB, n store.NewSubmission) {
	t.Helper()
	if _, _, err := db.WriteSubmission(context.Background(), n); err != nil {
		t.Fatal(err)
	}
}

func TestApproveForm(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, newSub("s1", map[string]string{"name": "Ann", "email": "a@x.io"}))

	later := formsNow.Add(time.Hour)
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, later,
		store.AuditEntry{Actor: "agent", Action: "form.approve", Subject: "form/1/contact"}); err != nil {
		t.Fatal(err)
	}
	f, err := db.GetForm(ctx, 1, "contact")
	if err != nil {
		t.Fatal(err)
	}
	if f.Status != store.FormApproved || f.DraftUntil != nil ||
		f.ApprovedAt == nil || !f.ApprovedAt.Equal(later) ||
		!reflect.DeepEqual(f.ExpectedFields, []string{"email"}) {
		t.Fatalf("form = %+v", f)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM audit_log WHERE action='form.approve' AND actor='agent'`); n != 1 {
		t.Fatalf("%d approve audit rows", n)
	}
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, later, formAudit); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second approve = %v, want ErrConflict", err)
	}
	if err := db.ApproveForm(ctx, 1, "nope", []string{"email"}, later, formAudit); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown approve = %v, want ErrNotFound", err)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM audit_log WHERE action='form.test'`); n != 0 {
		t.Fatalf("a refused approve wrote %d audit rows", n)
	}
}

func TestGetFormUnknown(t *testing.T) {
	db := newFormsDB(t)
	if _, err := db.GetForm(context.Background(), 1, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestListFormsOrderCountsAndArchivedSplit(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	for _, name := range []string{"zeta", "alpha", "mid", "gone"} {
		n := newSub("s-"+name, map[string]string{"k": "v"})
		n.Submission.Form = name
		mustWrite(t, db, n)
	}
	n := newSub("s-alpha-2", map[string]string{"k": "v"})
	n.Submission.Form = "alpha"
	mustWrite(t, db, n)
	// Another project's form never shows.
	other := newSub("o1", map[string]string{"k": "v"})
	other.Submission.ProjectID, other.Event.ProjectID = 2, 2
	mustWrite(t, db, other)

	for _, name := range []string{"zeta", "mid"} {
		if err := db.ApproveForm(ctx, 1, name, []string{"k"}, formsNow, formAudit); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.SetFormArchived(ctx, 1, "gone", true, time.Time{}, formAudit); err != nil {
		t.Fatal(err)
	}

	active, err := db.ListForms(ctx, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	counts := map[string]int{}
	for _, f := range active {
		got = append(got, f.Name)
		counts[f.Name] = f.Submissions
	}
	// In the order the first submissions created them: approving moves none.
	if !reflect.DeepEqual(got, []string{"zeta", "alpha", "mid"}) {
		t.Fatalf("active order = %v", got)
	}
	if counts["alpha"] != 2 || counts["mid"] != 1 {
		t.Fatalf("counts = %v", counts)
	}
	archived, err := db.ListForms(ctx, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(archived) != 1 || archived[0].Name != "gone" || archived[0].ArchivedAt == nil {
		t.Fatalf("archived = %+v", archived)
	}
	none, err := db.ListForms(ctx, 3, false)
	if err != nil || len(none) != 0 {
		t.Fatalf("empty project: %v %v", none, err)
	}
}

func TestUpdateFormWritesAsGiven(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, newSub("s1", map[string]string{"email": "a@x.io"}))
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow, formAudit); err != nil {
		t.Fatal(err)
	}
	f, err := db.GetForm(ctx, 1, "contact")
	if err != nil {
		t.Fatal(err)
	}
	closes := formsNow.Add(48 * time.Hour)
	f.Purpose, f.ReturnURL, f.ClosesAt, f.ExpectedFields = "leads", "https://example.com/thanks", &closes, []string{"email", "name"}
	if err := db.UpdateForm(ctx, f, nil, nil, store.AuditEntry{Actor: "agent", Action: "form.update", Subject: "form/1/contact"}); err != nil {
		t.Fatal(err)
	}
	g, err := db.GetForm(ctx, 1, "contact")
	if err != nil {
		t.Fatal(err)
	}
	if g.Purpose != "leads" || g.ReturnURL != "https://example.com/thanks" ||
		g.ClosesAt == nil || !g.ClosesAt.Equal(closes) || !reflect.DeepEqual(g.ExpectedFields, []string{"email", "name"}) ||
		!reflect.DeepEqual(g.Fields, []string{"email", "name"}) {
		t.Fatalf("form = %+v", g)
	}
	if g.Status != store.FormApproved || g.ApprovedAt == nil {
		t.Fatalf("update changed the state: %+v", g)
	}
	// nil clears closes_at.
	g.ClosesAt = nil
	if err := db.UpdateForm(ctx, g, nil, nil, formAudit); err != nil {
		t.Fatal(err)
	}
	if h, _ := db.GetForm(ctx, 1, "contact"); h.ClosesAt != nil {
		t.Fatalf("closes_at = %v", h.ClosesAt)
	}
	if n := countRows(t, db, `SELECT COUNT(*) FROM audit_log WHERE action='form.update'`); n != 1 {
		t.Fatalf("%d update audit rows", n)
	}
	g.Name = "nope"
	if err := db.UpdateForm(ctx, g, nil, nil, formAudit); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown update = %v", err)
	}
}

func TestUpdateFormNilExpectedKeepsList(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, newSub("s1", map[string]string{"email": "a@x.io"}))
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow, formAudit); err != nil {
		t.Fatal(err)
	}
	// A caller holding a stale draft read: no expected list.
	stale := store.Form{ProjectID: 1, Name: "contact", Purpose: "leads"}
	if err := db.UpdateForm(ctx, stale, nil, nil, formAudit); err != nil {
		t.Fatal(err)
	}
	g, err := db.GetForm(ctx, 1, "contact")
	if err != nil {
		t.Fatal(err)
	}
	if g.Purpose != "leads" || !reflect.DeepEqual(g.ExpectedFields, []string{"email"}) {
		t.Fatalf("form = %+v, want purpose set and expected_fields kept", g)
	}
}

func TestUpdateFormAddsFields(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, newSub("s1", map[string]string{"email": "a@x.io"}))
	draft, err := db.GetForm(ctx, 1, "contact")
	if err != nil {
		t.Fatal(err)
	}
	// A draft records the names; it keeps everything anyway.
	if err := db.UpdateForm(ctx, draft, nil, []string{"name", "email"}, formAudit); err != nil {
		t.Fatal(err)
	}
	if g, _ := db.GetForm(ctx, 1, "contact"); !reflect.DeepEqual(g.Fields, []string{"email", "name"}) || g.ExpectedFields != nil {
		t.Fatalf("draft = %+v", g)
	}
	// An expected name nothing sent joins fields on approval.
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email", "tel"}, formsNow, formAudit); err != nil {
		t.Fatal(err)
	}
	if got := formFieldNames(t, db); !reflect.DeepEqual(got, []string{"email", "name", "tel"}) {
		t.Fatalf("fields after approve = %v", got)
	}
	// An approved form keeps added names too, after the expected list
	// written, and every expected name stays in fields.
	f, err := db.GetForm(ctx, 1, "contact")
	if err != nil {
		t.Fatal(err)
	}
	f.ExpectedFields = []string{"name"}
	if err := db.UpdateForm(ctx, f, nil, []string{"phone", "name", "company"}, formAudit); err != nil {
		t.Fatal(err)
	}
	g, err := db.GetForm(ctx, 1, "contact")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g.Fields, []string{"company", "email", "name", "phone", "tel"}) ||
		!reflect.DeepEqual(g.ExpectedFields, []string{"name", "phone", "company"}) {
		t.Fatalf("fields = %v, expected = %v", g.Fields, g.ExpectedFields)
	}
	// The next submission stores an added field.
	mustWrite(t, db, newSub("s2", map[string]string{"phone": "555", "email": "b@x.io"}))
	if got := storedFields(t, db, "s2"); !reflect.DeepEqual(got, map[string]string{"phone": "555"}) {
		t.Fatalf("stored = %v", got)
	}
}

func TestSetFormArchived(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, newSub("s1", map[string]string{"email": "a@x.io"}))
	fresh := formsNow.Add(30 * 24 * time.Hour)

	// Restoring an active form and archiving twice are no-ops.
	if err := db.SetFormArchived(ctx, 1, "contact", false, fresh, formAudit); err != nil {
		t.Fatal(err)
	}
	if f, _ := db.GetForm(ctx, 1, "contact"); f.ArchivedAt != nil || !f.DraftUntil.Equal(formsNow.Add(7*24*time.Hour)) {
		t.Fatalf("restore of an active draft changed it: %+v", f)
	}
	if err := db.SetFormArchived(ctx, 1, "contact", true, time.Time{}, formAudit); err != nil {
		t.Fatal(err)
	}
	f, _ := db.GetForm(ctx, 1, "contact")
	if f.ArchivedAt == nil {
		t.Fatal("not archived")
	}
	first := *f.ArchivedAt
	if err := db.SetFormArchived(ctx, 1, "contact", true, time.Time{}, formAudit); err != nil {
		t.Fatal(err)
	}
	if f, _ := db.GetForm(ctx, 1, "contact"); !f.ArchivedAt.Equal(first) {
		t.Fatalf("second archive moved archived_at: %v -> %v", first, f.ArchivedAt)
	}
	// Restore of a draft: draft_until is the passed value.
	if err := db.SetFormArchived(ctx, 1, "contact", false, fresh, formAudit); err != nil {
		t.Fatal(err)
	}
	f, _ = db.GetForm(ctx, 1, "contact")
	if f.ArchivedAt != nil || f.DraftUntil == nil || !f.DraftUntil.Equal(fresh) {
		t.Fatalf("restored draft = %+v", f)
	}
	if err := db.SetFormArchived(ctx, 1, "nope", true, time.Time{}, formAudit); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown = %v", err)
	}

	// An approved form keeps no draft_until whatever is passed.
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow, formAudit); err != nil {
		t.Fatal(err)
	}
	if err := db.SetFormArchived(ctx, 1, "contact", true, time.Time{}, formAudit); err != nil {
		t.Fatal(err)
	}
	if err := db.SetFormArchived(ctx, 1, "contact", false, fresh, formAudit); err != nil {
		t.Fatal(err)
	}
	f, _ = db.GetForm(ctx, 1, "contact")
	if f.ArchivedAt != nil || f.DraftUntil != nil || f.Status != store.FormApproved {
		t.Fatalf("restored approved form = %+v", f)
	}
}

func TestExpireDrafts(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mk := func(name string, created time.Time, draftDays int) {
		n := newSub("s-"+name, map[string]string{"k": "v"})
		n.Submission.Form = name
		n.Submission.ReceivedAt = created
		n.DraftUntil = created.Add(time.Duration(draftDays) * 24 * time.Hour)
		n.Event.TS, n.Event.ReceivedAt = created, created
		mustWrite(t, db, n)
	}
	old := formsNow.Add(-10 * 24 * time.Hour)
	mk("stale", old, 7)
	mk("fresh", formsNow.Add(-24*time.Hour), 7)
	mk("approved-old", old, 7)
	mk("already", old, 7)
	if err := db.ApproveForm(ctx, 1, "approved-old", []string{"k"}, old, formAudit); err != nil {
		t.Fatal(err)
	}
	if err := db.SetFormArchived(ctx, 1, "already", true, time.Time{}, formAudit); err != nil {
		t.Fatal(err)
	}

	n, err := db.ExpireDrafts(ctx, formsNow)
	if err != nil || n != 1 {
		t.Fatalf("expired %d, err %v", n, err)
	}
	for name, want := range map[string]bool{"stale": true, "fresh": false, "approved-old": false, "already": true} {
		f, err := db.GetForm(ctx, 1, name)
		if err != nil {
			t.Fatal(err)
		}
		if (f.ArchivedAt != nil) != want {
			t.Errorf("%s archived = %v, want %v", name, f.ArchivedAt, want)
		}
	}
	if f, _ := db.GetForm(ctx, 1, "stale"); !f.ArchivedAt.Equal(formsNow) {
		t.Errorf("archived_at = %v, want %v", f.ArchivedAt, formsNow)
	}
	rows := auditRows(t, db, "form.expire")
	if len(rows) != 1 || rows[0].Actor != "retention" || rows[0].Subject != "form/1/stale" {
		t.Fatalf("audit = %+v", rows)
	}
	if n, err := db.ExpireDrafts(ctx, formsNow); err != nil || n != 0 {
		t.Fatalf("second pass expired %d, err %v", n, err)
	}
	// draft_until == now is past (Open uses After).
	mk("edge", formsNow.Add(-7*24*time.Hour), 7)
	if n, err := db.ExpireDrafts(ctx, formsNow); err != nil || n != 1 {
		t.Fatalf("edge: expired %d, err %v", n, err)
	}
}

func TestSetSubmissionsArchived(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, newSub("s0", map[string]string{"email": "draft@x.io"})) // draft: no event
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow, formAudit); err != nil {
		t.Fatal(err)
	}
	// Different days, so the event key's day part matters.
	for i, id := range []string{"s1", "s2", "s3"} {
		n := newSub(id, map[string]string{"email": id + "@x.io"})
		at := formsNow.Add(time.Duration(i) * 24 * time.Hour)
		n.Submission.ReceivedAt, n.Event.TS, n.Event.ReceivedAt = at, at, at
		mustWrite(t, db, n)
	}
	// An unrelated product event with the same id on another project, and
	// one on this project.
	other := newSub("x0", map[string]string{"email": "o@x.io"})
	other.Submission.ProjectID, other.Event.ProjectID = 2, 2
	mustWrite(t, db, other)
	if err := db.ApproveForm(ctx, 2, "contact", []string{"email"}, formsNow, formAudit); err != nil {
		t.Fatal(err)
	}
	other = newSub("s1", map[string]string{"email": "o@x.io"})
	other.Submission.ProjectID, other.Event.ProjectID = 2, 2
	mustWrite(t, db, other)
	attributeAll(t, db, nil)
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions`); c != 6 {
		t.Fatalf("setup: %d submissions, want 6", c)
	}

	n, err := db.SetSubmissionsArchived(ctx, 1, []string{"s1", "s3", "s0", "missing"}, true,
		store.AuditEntry{Actor: "agent", Action: "submission.archive", Subject: "project/1", Detail: "ids"})
	if err != nil || n != 3 {
		t.Fatalf("archived %d, err %v", n, err)
	}
	// Archived, not deleted: the rows stay until the purge.
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions`); c != 6 {
		t.Fatalf("%d submissions left, want all 6", c)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE archived_at IS NOT NULL`); c != 3 {
		t.Fatalf("%d archived, want 3", c)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE project_id=2 AND archived_at IS NOT NULL`); c != 0 {
		t.Fatal("another project's submission was archived")
	}
	// The form's counts leave the archived ones out and count them apart.
	fs, err := db.ListForms(ctx, 1, false)
	if err != nil || len(fs) != 1 || fs[0].Submissions != 1 || fs[0].NewSubmissions != 1 || fs[0].ArchivedSubmissions != 3 {
		t.Fatalf("forms = %+v, %v", fs, err)
	}
	// An archived submission still reads, with when it was archived.
	if sub, err := db.GetSubmission(ctx, 1, "contact", "s1"); err != nil || sub.ArchivedAt == nil {
		t.Fatalf("get archived = %+v, %v", sub, err)
	}
	if sub, err := db.GetSubmission(ctx, 1, "contact", "s2"); err != nil || sub.ArchivedAt != nil {
		t.Fatalf("get active = %+v, %v", sub, err)
	}
	// The audit row counts what changed, not what was asked for.
	details := func(action string) []string {
		t.Helper()
		rows, err := db.db.Query(`SELECT detail FROM audit_log WHERE action=? ORDER BY rowid`, action)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var d string
			if err := rows.Scan(&d); err != nil {
				t.Fatal(err)
			}
			out = append(out, d)
		}
		return out
	}
	if got := details("submission.archive"); !reflect.DeepEqual(got, []string{"ids (3 archived)"}) {
		t.Fatalf("audit details = %q", got)
	}
	// Archiving nothing new is still audited, with 0.
	if n, err := db.SetSubmissionsArchived(ctx, 1, []string{"s1"}, true, store.AuditEntry{Actor: "agent", Action: "submission.archive",
		Subject: "project/1", Detail: "search"}); err != nil || n != 0 {
		t.Fatalf("already archived: %d, %v", n, err)
	}
	if n, err := db.SetSubmissionsArchived(ctx, 1, nil, true, store.AuditEntry{Actor: "agent", Action: "submission.archive",
		Subject: "project/1", Detail: "filters: contact"}); err != nil || n != 0 {
		t.Fatalf("empty ids: %d, %v", n, err)
	}
	if got := details("submission.archive"); !reflect.DeepEqual(got, []string{"ids (3 archived)", "search (0 archived)", "filters: contact (0 archived)"}) {
		t.Fatalf("audit details = %q", got)
	}
	// Restoring brings back the archived ones only.
	if n, err := db.SetSubmissionsArchived(ctx, 1, []string{"s1", "s2"}, false, store.AuditEntry{Actor: "agent", Action: "submission.restore",
		Subject: "project/1", Detail: "ids"}); err != nil || n != 1 {
		t.Fatalf("restored %d, %v", n, err)
	}
	if got := details("submission.restore"); !reflect.DeepEqual(got, []string{"ids (1 restored)"}) {
		t.Fatalf("restore audit = %q", got)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE archived_at IS NOT NULL`); c != 2 {
		t.Fatalf("%d archived after restore, want 2", c)
	}

	// Archived, then marked spam, then archived again: the row leaves the
	// spam view with the archived time it had, so its purge clock keeps
	// running.
	const was = "2026-01-02T03:04:05Z"
	if _, err := db.db.Exec(`UPDATE submissions SET archived_at=? WHERE project_id=1 AND id='s1'`, was); err != nil {
		t.Fatal(err)
	}
	if n, err := db.SetSubmissionsSpam(ctx, 1, []string{"s1"}, true, formAudit); err != nil || n != 1 {
		t.Fatalf("marked spam %d, %v", n, err)
	}
	if n, err := db.SetSubmissionsArchived(ctx, 1, []string{"s1"}, true, formAudit); err != nil || n != 1 {
		t.Fatalf("archived the spam row %d, %v", n, err)
	}
	var at string
	var spam sql.NullString
	if err := db.db.QueryRow(`SELECT archived_at, spam_at FROM submissions WHERE project_id=1 AND id='s1'`).Scan(&at, &spam); err != nil {
		t.Fatal(err)
	}
	if at != was || spam.Valid {
		t.Fatalf("archived_at %q spam_at %v, want %q and none", at, spam, was)
	}
}

func TestFindSubmissions(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	add := func(form, id string, at time.Time, fields map[string]string) {
		n := newSub(id, fields)
		n.Submission.Form, n.Submission.ReceivedAt, n.Event.ReceivedAt, n.Event.TS = form, at, at, at
		mustWrite(t, db, n)
	}
	add("contact", "a", formsNow.Add(-3*time.Hour), map[string]string{"name": "Ann", "email": "Alice@Example.com"})
	add("contact", "b", formsNow.Add(-2*time.Hour), map[string]string{"note": "ask ALICE again"})
	add("contact", "c", formsNow.Add(-1*time.Hour), map[string]string{"note": "100% sure", "x": "no match"})
	add("contact", "d", formsNow, map[string]string{"note": "1000 sure"})
	add("hidden", "e", formsNow, map[string]string{"email": "alice@example.com"})
	add("contact", "f", formsNow.Add(-4*time.Hour), map[string]string{"under": "a_b", "plain": "axb"})
	if err := db.SetFormArchived(ctx, 1, "hidden", true, time.Time{}, formAudit); err != nil {
		t.Fatal(err)
	}
	other := newSub("o", map[string]string{"email": "alice@other.com"})
	other.Submission.ProjectID, other.Event.ProjectID = 2, 2
	mustWrite(t, db, other)

	ids := func(subs []store.Submission) []string {
		var out []string
		for _, s := range subs {
			out = append(out, s.ID)
		}
		return out
	}
	subs, next, err := db.FindSubmissions(ctx, 1, "alice", 10, "")
	if err != nil {
		t.Fatal(err)
	}
	// An archived form's submissions are found too, and marked: an
	// erasure request reaches them (D8, revised).
	if !reflect.DeepEqual(ids(subs), []string{"e", "b", "a"}) || next != "" {
		t.Fatalf("alice = %v next %q", ids(subs), next)
	}
	if subs[2].Form != "contact" || subs[2].Fields["email"] != "Alice@Example.com" || subs[2].ProjectID != 1 ||
		!subs[2].ReceivedAt.Equal(formsNow.Add(-3*time.Hour)) || subs[2].FormArchived || subs[2].ArchivedAt != nil {
		t.Fatalf("submission = %+v", subs[2])
	}
	if subs[0].Form != "hidden" || !subs[0].FormArchived || subs[1].FormArchived {
		t.Fatalf("archived marks = %+v", subs)
	}
	// A submission archived on its own is found too, with when.
	if _, err := db.SetSubmissionsArchived(ctx, 1, []string{"a"}, true, formAudit); err != nil {
		t.Fatal(err)
	}
	if subs, _, err = db.FindSubmissions(ctx, 1, "alice", 10, ""); err != nil || len(subs) != 3 ||
		subs[2].ArchivedAt == nil || subs[2].FormArchived || subs[1].ArchivedAt != nil {
		t.Fatalf("after archiving a = %+v, %v", subs, err)
	}
	// LIKE wildcards in the search are literal.
	if subs, _, _ = db.FindSubmissions(ctx, 1, "100%", 10, ""); !reflect.DeepEqual(ids(subs), []string{"c"}) {
		t.Fatalf("100%% = %v", ids(subs))
	}
	if subs, _, _ = db.FindSubmissions(ctx, 1, "a_b", 10, ""); !reflect.DeepEqual(ids(subs), []string{"f"}) {
		t.Fatalf("a_b = %v", ids(subs))
	}
	if subs, _, _ = db.FindSubmissions(ctx, 1, `\`, 10, ""); len(subs) != 0 {
		t.Fatalf(`\ = %v`, ids(subs))
	}
	// Keys are not searched, only values.
	if subs, _, _ = db.FindSubmissions(ctx, 1, "note", 10, ""); len(subs) != 0 {
		t.Fatalf("a key matched: %v", ids(subs))
	}
	// Paging: newest first, cursor = last id of a page that has more.
	subs, next, err = db.FindSubmissions(ctx, 1, "sure", 1, "")
	if err != nil || !reflect.DeepEqual(ids(subs), []string{"d"}) || next != "d" {
		t.Fatalf("page 1 = %v next %q err %v", ids(subs), next, err)
	}
	subs, next, err = db.FindSubmissions(ctx, 1, "sure", 1, next)
	if err != nil || !reflect.DeepEqual(ids(subs), []string{"c"}) || next != "" {
		t.Fatalf("page 2 = %v next %q err %v", ids(subs), next, err)
	}
	if _, _, err = db.FindSubmissions(ctx, 1, "sure", 1, "gone"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown cursor = %v", err)
	}
	if _, _, err = db.FindSubmissions(ctx, 1, "", 10, ""); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("empty search = %v", err)
	}

	all, err := db.SubmissionIDsMatching(ctx, 1, "alice")
	if err != nil || !reflect.DeepEqual(all, []string{"e", "b", "a"}) {
		t.Fatalf("SubmissionIDsMatching = %v, %v", all, err)
	}
	if _, err := db.SubmissionIDsMatching(ctx, 1, ""); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("empty search = %v", err)
	}
}

func TestGetSubmission(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	n := newSub("s1", map[string]string{"email": "a@x.io", "note": "hi"})
	n.Submission.Attribution = store.Attribution{Referrer: "news.example", UTMSource: "nl"}
	mustWrite(t, db, n)

	s, err := db.GetSubmission(ctx, 1, "contact", "s1")
	if err != nil {
		t.Fatal(err)
	}
	want := store.Submission{ProjectID: 1, ID: "s1", Form: "contact", ReceivedAt: formsNow,
		Fields:      map[string]string{"email": "a@x.io", "note": "hi"},
		Attribution: store.Attribution{Referrer: "news.example", UTMSource: "nl"}}
	if !reflect.DeepEqual(s, want) {
		t.Fatalf("submission = %+v\nwant %+v", s, want)
	}
	// Another form's name, another project, an unknown id: not found.
	for _, c := range []struct {
		project  int64
		form, id string
	}{{1, "other", "s1"}, {2, "contact", "s1"}, {1, "contact", "nope"}} {
		if _, err := db.GetSubmission(ctx, c.project, c.form, c.id); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%+v: err = %v, want ErrNotFound", c, err)
		}
	}
	// An archived form hides its submissions.
	if err := db.SetFormArchived(ctx, 1, "contact", true, time.Time{}, formAudit); err != nil {
		t.Fatal(err)
	}
	if _, err := db.GetSubmission(ctx, 1, "contact", "s1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("archived: err = %v, want ErrNotFound", err)
	}
}

// submitAt writes a submission to "contact" on project 1 received at at.
func submitAt(t *testing.T, db *DB, id string, at time.Time) {
	t.Helper()
	n := newSub(id, map[string]string{"k": "v"})
	n.Submission.ReceivedAt, n.Event.TS, n.Event.ReceivedAt = at, at, at
	n.DraftUntil = at.Add(7 * 24 * time.Hour)
	mustWrite(t, db, n)
}

func TestListFormsNewSubmissions(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	t0 := time.Date(2026, 10, 8, 10, 0, 0, 0, time.UTC)
	submitAt(t, db, "s1", t0)
	submitAt(t, db, "s2", t0.Add(time.Minute))
	fs, err := db.ListForms(ctx, 1, false)
	if err != nil {
		t.Fatal(err)
	}
	if fs[0].SeenAt != nil || fs[0].NewSubmissions != 2 {
		t.Fatalf("unseen form: seen %v new %d, want nil 2", fs[0].SeenAt, fs[0].NewSubmissions)
	}
	if err := db.MarkFormSeen(ctx, 1, "contact", t0); err != nil {
		t.Fatal(err)
	}
	fs, _ = db.ListForms(ctx, 1, false)
	if fs[0].NewSubmissions != 1 || fs[0].SeenAt == nil || !fs[0].SeenAt.Equal(t0) {
		t.Fatalf("after seen at t0: seen %v new %d, want t0 1", fs[0].SeenAt, fs[0].NewSubmissions)
	}
}

func TestMarkFormSeenNeverMovesBack(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	t0 := time.Date(2026, 10, 8, 10, 0, 0, 0, time.UTC)
	submitAt(t, db, "s1", t0)
	if err := db.MarkFormSeen(ctx, 1, "contact", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkFormSeen(ctx, 1, "contact", t0); err != nil {
		t.Fatal(err)
	}
	f, err := db.GetForm(ctx, 1, "contact")
	if err != nil {
		t.Fatal(err)
	}
	if f.SeenAt == nil || !f.SeenAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("seen_at = %v, want t0+1h", f.SeenAt)
	}
}

func TestMarkFormSeenOnClosedDB(t *testing.T) {
	db := newFormsDB(t)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.MarkFormSeen(context.Background(), 1, "contact", time.Now()); err == nil {
		t.Fatal("MarkFormSeen on a closed database: want an error")
	}
}

func TestMarkFormSeenUnknownForm(t *testing.T) {
	db := newFormsDB(t)
	err := db.MarkFormSeen(context.Background(), 1, "nope", time.Now())
	if !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
}

// notificationsOf lists every notification of type typ, oldest first.
func notificationsOf(t *testing.T, db *DB, typ string) []store.Notification {
	t.Helper()
	all, err := db.ListNotifications(context.Background(), store.NotificationFilter{})
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Notification
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].Type == typ {
			out = append(out, all[i])
		}
	}
	return out
}

// subAt is newSub received at at.
func subAt(id string, at time.Time) store.NewSubmission {
	n := newSub(id, map[string]string{"email": id + "@x.io"})
	n.Submission.ReceivedAt, n.Event.TS, n.Event.ReceivedAt = at, at, at
	return n
}

func TestWriteSubmissionDraftCreatedNotification(t *testing.T) {
	db := newFormsDB(t)
	mustWrite(t, db, subAt("s1", formsNow))
	mustWrite(t, db, subAt("s1", formsNow)) // a retry
	mustWrite(t, db, subAt("s2", formsNow.Add(time.Minute)))
	ns := notificationsOf(t, db, store.NotifyFormDraftCreated)
	if len(ns) != 1 {
		t.Fatalf("draft created = %+v, want one", ns)
	}
	if n := ns[0]; n.ProjectID != 1 || n.Subject != "contact" || n.Fields["form"] != "contact" ||
		n.Fields["project"] != "site" || !n.CreatedAt.Equal(formsNow) {
		t.Errorf("notification = %+v", n)
	}
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 0 {
		t.Errorf("a draft's submissions notified: %+v", ns)
	}
}

func TestSubmissionNotificationBurst(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, subAt("s0", formsNow.Add(-time.Hour)))
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow.Add(-time.Hour), formAudit); err != nil {
		t.Fatal(err)
	}
	for i, id := range []string{"s1", "s2", "s3"} {
		mustWrite(t, db, subAt(id, formsNow.Add(time.Duration(i)*time.Minute)))
	}
	ns := notificationsOf(t, db, store.NotifyFormSubmission)
	if len(ns) != 1 || ns[0].Fields["count"] != "1" || ns[0].Fields["form"] != "contact" ||
		ns[0].Subject != "contact" || !ns[0].CreatedAt.Equal(formsNow) {
		t.Fatalf("after three = %+v", ns)
	}
	// Before the window ends nothing flushes.
	if n, err := db.FlushFormBursts(ctx, formsNow.Add(10*time.Minute)); err != nil || n != 0 {
		t.Fatalf("early flush: n=%d err=%v", n, err)
	}
	flushAt := formsNow.Add(16 * time.Minute)
	if n, err := db.FlushFormBursts(ctx, flushAt); err != nil || n != 1 {
		t.Fatalf("flush: n=%d err=%v", n, err)
	}
	ns = notificationsOf(t, db, store.NotifyFormSubmission)
	if len(ns) != 2 || ns[1].Fields["count"] != "2" || !ns[1].CreatedAt.Equal(flushAt) {
		t.Fatalf("after flush = %+v", ns)
	}
	if n, err := db.FlushFormBursts(ctx, flushAt.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("second flush: n=%d err=%v", n, err)
	}
	mustWrite(t, db, subAt("s4", formsNow.Add(40*time.Minute)))
	ns = notificationsOf(t, db, store.NotifyFormSubmission)
	if len(ns) != 3 || ns[2].Fields["count"] != "1" {
		t.Fatalf("after a later one = %+v", ns)
	}
	// A quiet row is dropped a day on.
	if _, err := db.FlushFormBursts(ctx, formsNow.Add(48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM form_bursts`); c != 0 {
		t.Errorf("form_bursts rows = %d, want 0", c)
	}
}

// The window passed but the flush has not run yet: the submission joins
// the pending count rather than notifying at once.
func TestSubmissionBurstWaitsForFlush(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, subAt("s0", formsNow.Add(-time.Hour)))
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow.Add(-time.Hour), formAudit); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, db, subAt("s1", formsNow))
	mustWrite(t, db, subAt("s2", formsNow.Add(time.Minute)))
	mustWrite(t, db, subAt("s3", formsNow.Add(20*time.Minute)))
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 1 {
		t.Fatalf("before flush = %+v", ns)
	}
	if n, err := db.FlushFormBursts(ctx, formsNow.Add(21*time.Minute)); err != nil || n != 1 {
		t.Fatalf("flush: n=%d err=%v", n, err)
	}
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 2 || ns[1].Fields["count"] != "2" {
		t.Fatalf("after flush = %+v", ns)
	}
}

// A form deleted with a burst pending takes its form_bursts row with it, and
// a flush never notifies for a form that no longer exists.
func TestSubmissionBurstGoesWithForm(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, subAt("s0", formsNow.Add(-time.Hour)))
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow.Add(-time.Hour), formAudit); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, db, subAt("s1", formsNow))
	mustWrite(t, db, subAt("s2", formsNow.Add(time.Minute)))
	if c := countRows(t, db, `SELECT COUNT(*) FROM form_bursts WHERE pending > 0`); c != 1 {
		t.Fatalf("pending bursts = %d, want 1", c)
	}
	if err := db.tx(ctx, func(tx *sql.Tx) error { return deleteFormData(ctx, tx, 1, "contact") }); err != nil {
		t.Fatal(err)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM form_bursts`); c != 0 {
		t.Errorf("form_bursts rows after delete = %d, want 0", c)
	}
	// A row left behind by an older build: still no notification.
	if _, err := db.db.ExecContext(ctx, `INSERT INTO form_bursts (project_id, form, window_start, pending) VALUES (1, 'gone', ?, 3)`,
		fmtTime(formsNow)); err != nil {
		t.Fatal(err)
	}
	if n, err := db.FlushFormBursts(ctx, formsNow.Add(time.Hour)); err != nil || n != 0 {
		t.Fatalf("flush: n=%d err=%v, want 0", n, err)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM form_bursts`); c != 0 {
		t.Errorf("orphan form_bursts rows after flush = %d, want 0", c)
	}
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 1 {
		t.Errorf("notifications = %+v, want only the first", ns)
	}
}

// A burst pending when its form stops notifying (notify turned off, or
// the form archived) is dropped at the flush, not sent.
func TestSubmissionBurstDroppedWhenFormStopsNotifying(t *testing.T) {
	for _, tc := range []struct {
		name string
		stop func(t *testing.T, db *DB)
	}{
		{"notify off", func(t *testing.T, db *DB) {
			f, err := db.GetForm(context.Background(), 1, "contact")
			if err != nil {
				t.Fatal(err)
			}
			off := false
			f.ExpectedFields = nil
			if err := db.UpdateForm(context.Background(), f, &off, nil, formAudit); err != nil {
				t.Fatal(err)
			}
		}},
		{"archived", func(t *testing.T, db *DB) {
			if err := db.SetFormArchived(context.Background(), 1, "contact", true, time.Time{}, formAudit); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := newFormsDB(t)
			ctx := context.Background()
			mustWrite(t, db, subAt("s0", formsNow.Add(-time.Hour)))
			if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow.Add(-time.Hour), formAudit); err != nil {
				t.Fatal(err)
			}
			mustWrite(t, db, subAt("s1", formsNow))
			mustWrite(t, db, subAt("s2", formsNow.Add(time.Minute)))
			tc.stop(t, db)
			if n, err := db.FlushFormBursts(ctx, formsNow.Add(16*time.Minute)); err != nil || n != 0 {
				t.Fatalf("flush: n=%d err=%v, want 0", n, err)
			}
			if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 1 {
				t.Errorf("notifications = %+v, want only the first", ns)
			}
			if c := countRows(t, db, `SELECT COUNT(*) FROM form_bursts WHERE pending > 0`); c != 0 {
				t.Errorf("pending bursts after flush = %d, want 0", c)
			}
		})
	}
}

func TestSubmissionNotifyOff(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, subAt("s0", formsNow.Add(-time.Hour)))
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow.Add(-time.Hour), formAudit); err != nil {
		t.Fatal(err)
	}
	f, err := db.GetForm(ctx, 1, "contact")
	if err != nil {
		t.Fatal(err)
	}
	off, on := false, true
	f.ExpectedFields = nil
	if err := db.UpdateForm(ctx, f, &off, nil, formAudit); err != nil {
		t.Fatal(err)
	}
	if f, _ := db.GetForm(ctx, 1, "contact"); f.Notify {
		t.Fatal("notify still on after UpdateForm")
	}
	mustWrite(t, db, subAt("s1", formsNow))
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 0 {
		t.Fatalf("notify off: %+v", ns)
	}
	// An archived form with notify on does not notify either.
	if err := db.UpdateForm(ctx, f, &on, nil, formAudit); err != nil {
		t.Fatal(err)
	}
	if err := db.SetFormArchived(ctx, 1, "contact", true, time.Time{}, formAudit); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.WriteSubmission(ctx, subAt("s2", formsNow.Add(time.Minute))); !errors.Is(err, store.ErrFormClosed) {
		t.Fatalf("archived: err = %v", err)
	}
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 0 {
		t.Fatalf("archived form: %+v", ns)
	}
}

func TestApproveSetsNotify(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, subAt("s0", formsNow))
	if f, _ := db.GetForm(ctx, 1, "contact"); f.Notify {
		t.Fatal("a draft has notify on")
	}
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow, formAudit); err != nil {
		t.Fatal(err)
	}
	if f, _ := db.GetForm(ctx, 1, "contact"); !f.Notify {
		t.Fatal("approved form has notify off")
	}
	// UpdateForm without a notify change keeps it.
	f, _ := db.GetForm(ctx, 1, "contact")
	f.Purpose, f.ExpectedFields = "leads", nil
	if err := db.UpdateForm(ctx, f, nil, nil, formAudit); err != nil {
		t.Fatal(err)
	}
	if f, _ := db.GetForm(ctx, 1, "contact"); !f.Notify || f.Purpose != "leads" {
		t.Fatalf("after UpdateForm: %+v", f)
	}
}

// An approval landing between a caller's read of a draft (notify off) and
// its UpdateForm must not be undone: without a notify change the store
// keeps the stored value, whatever the stale form says.
func TestUpdateFormNilNotifyKeepsApproval(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, subAt("s0", formsNow))
	stale, err := db.GetForm(ctx, 1, "contact")
	if err != nil || stale.Notify {
		t.Fatalf("draft: %+v, %v", stale, err)
	}
	if err := db.ApproveForm(ctx, 1, "contact", []string{"email"}, formsNow, formAudit); err != nil {
		t.Fatal(err)
	}
	stale.Purpose, stale.ExpectedFields = "leads", nil
	if err := db.UpdateForm(ctx, stale, nil, nil, formAudit); err != nil {
		t.Fatal(err)
	}
	if f, _ := db.GetForm(ctx, 1, "contact"); !f.Notify || f.Purpose != "leads" {
		t.Fatalf("after a stale UpdateForm: %+v, want notify kept on", f)
	}
	off := false
	if err := db.UpdateForm(ctx, stale, &off, nil, formAudit); err != nil {
		t.Fatal(err)
	}
	if f, _ := db.GetForm(ctx, 1, "contact"); f.Notify {
		t.Fatal("notify still on after an explicit change to off")
	}
}

func TestExpireDraftsNotifies(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	old := formsNow.Add(-10 * 24 * time.Hour)
	for _, name := range []string{"a", "b", "kept"} {
		n := subAt("s-"+name, old)
		n.Submission.Form = name
		n.DraftUntil = old.Add(7 * 24 * time.Hour)
		if name == "kept" {
			n.DraftUntil = formsNow.Add(time.Hour)
		}
		mustWrite(t, db, n)
	}
	if n, err := db.ExpireDrafts(ctx, formsNow); err != nil || n != 2 {
		t.Fatalf("expired %d, err %v", n, err)
	}
	ns := notificationsOf(t, db, store.NotifyFormDraftDiscarded)
	if len(ns) != 2 || ns[0].Subject != "a" || ns[0].Fields["form"] != "a" || ns[1].Subject != "b" ||
		ns[0].Fields["project"] != "site" || !ns[0].CreatedAt.Equal(formsNow) {
		t.Fatalf("discarded = %+v", ns)
	}
	// Archiving by hand notifies nothing.
	if err := db.SetFormArchived(ctx, 1, "kept", true, time.Time{}, formAudit); err != nil {
		t.Fatal(err)
	}
	if ns := notificationsOf(t, db, store.NotifyFormDraftDiscarded); len(ns) != 2 {
		t.Fatalf("after a manual archive = %+v", ns)
	}
}

// spamDB writes one submission per id to "contact" (a draft: no event
// waits) and returns the db.
func spamDB(t *testing.T, ids ...string) *DB {
	t.Helper()
	db := newFormsDB(t)
	for _, id := range ids {
		mustWrite(t, db, newSub(id, map[string]string{"email": id + "@x.io"}))
	}
	attributeAll(t, db, nil)
	return db
}

func submissionIDs(t *testing.T, db *DB, v store.SubmissionView) []string {
	t.Helper()
	ids, err := queryColumn[string](context.Background(), db.db,
		`SELECT s.id FROM submissions s WHERE s.project_id=1 AND `+viewPredicate(v)+` ORDER BY s.id`)
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

var spamAudit = store.AuditEntry{Actor: "agent", Subject: "project/1", Detail: "ids"}

func TestSubmissionViewsAreExclusive(t *testing.T) {
	db := spamDB(t, "in", "arch", "spam", "archspam")
	ctx := context.Background()
	if _, err := db.SetSubmissionsArchived(ctx, 1, []string{"arch", "archspam"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetSubmissionsSpam(ctx, 1, []string{"spam", "archspam"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	fs, err := db.ListForms(ctx, 1, false)
	if err != nil || len(fs) != 1 {
		t.Fatalf("forms = %+v, %v", fs, err)
	}
	if f := fs[0]; f.Submissions != 1 || f.NewSubmissions != 1 || f.ArchivedSubmissions != 1 || f.SpamSubmissions != 2 {
		t.Fatalf("counts inbox/new/archived/spam = %d/%d/%d/%d, want 1/1/1/2",
			f.Submissions, f.NewSubmissions, f.ArchivedSubmissions, f.SpamSubmissions)
	}
	for v, want := range map[store.SubmissionView][]string{
		store.ViewInbox: {"in"}, store.ViewArchived: {"arch"}, store.ViewSpam: {"archspam", "spam"}} {
		if got := submissionIDs(t, db, v); !reflect.DeepEqual(got, want) {
			t.Errorf("view %s = %v, want %v", v, got, want)
		}
	}
	// The spam row keeps its archived_at and reads back with its state.
	s, err := db.GetSubmission(ctx, 1, "contact", "archspam")
	if err != nil || s.ArchivedAt == nil || s.Spam.At == nil || s.Spam.By != "user" {
		t.Fatalf("archspam = %+v, %v", s, err)
	}
}

// The SQL views are defined once in store.ViewPredicate; the SQLite
// constants (which sqlcheck can read) must not drift from it.
func TestViewPredicateMatchesStore(t *testing.T) {
	for _, v := range []store.SubmissionView{store.ViewInbox, store.ViewArchived, store.ViewSpam} {
		if got, want := viewPredicate(v), store.ViewPredicate(v, "s"); got != want {
			t.Errorf("view %s: sqlite %q != store %q", v, got, want)
		}
	}
}

func TestParseSubmissionView(t *testing.T) {
	for in, want := range map[string]store.SubmissionView{"": store.ViewInbox, "inbox": store.ViewInbox, "archived": store.ViewArchived, "spam": store.ViewSpam} {
		if got, err := store.ParseSubmissionView(in); err != nil || got != want {
			t.Errorf("Parse(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := store.ParseSubmissionView("trash"); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("Parse(trash) err = %v, want ErrInvalid", err)
	}
}

func TestMarkSpamThenNotSpamReturnsToInbox(t *testing.T) {
	db := spamDB(t, "s1")
	ctx := context.Background()
	if _, err := db.SetSubmissionsArchived(ctx, 1, []string{"s1"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if n, err := db.SetSubmissionsSpam(ctx, 1, []string{"s1", "missing"}, true, spamAudit); err != nil || n != 1 {
		t.Fatalf("mark = %d, %v", n, err)
	}
	if n, err := db.SetSubmissionsSpam(ctx, 1, []string{"s1"}, true, spamAudit); err != nil || n != 0 {
		t.Fatalf("mark twice = %d, %v; want 0", n, err)
	}
	if n, err := db.SetSubmissionsSpam(ctx, 1, []string{"s1"}, false, spamAudit); err != nil || n != 1 {
		t.Fatalf("not spam = %d, %v", n, err)
	}
	s, err := db.GetSubmission(ctx, 1, "contact", "s1")
	if err != nil || s.ArchivedAt != nil || s.Spam.At != nil || s.Spam.By != "user" {
		t.Fatalf("after not spam = %+v, %v; want inbox, spam_by user", s, err)
	}
	if got := submissionIDs(t, db, store.ViewInbox); !reflect.DeepEqual(got, []string{"s1"}) {
		t.Fatalf("inbox = %v", got)
	}
	if rows := auditRows(t, db, "submission.spam"); len(rows) != 2 || rows[0].Detail != "ids (1 spam)" || rows[1].Detail != "ids (0 spam)" {
		t.Fatalf("spam audit = %+v", rows)
	}
	if rows := auditRows(t, db, "submission.not_spam"); len(rows) != 1 || rows[0].Detail != "ids (1 not spam)" {
		t.Fatalf("not_spam audit = %+v", rows)
	}
}

func TestArchiveSpamRowDropsHeldEvent(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, newSub("s0", nil))
	approve(t, db, `[]`)
	mustWrite(t, db, newSub("s1", nil)) // approved on arrival: its event is held in pending_event
	execAll(t, db, `UPDATE submissions SET spam_at='2026-10-06T12:00:00Z', spam_by='ai', held_notice=3 WHERE id='s1'`)
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE id='s1' AND pending_event IS NOT NULL`); c != 1 {
		t.Fatal("setup: s1 holds no pending event")
	}
	if n, err := db.SetSubmissionsArchived(ctx, 1, []string{"s1"}, true, spamAudit); err != nil || n != 1 {
		t.Fatalf("archive = %d, %v", n, err)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE id='s1' AND spam_at IS NULL
		AND archived_at IS NOT NULL AND pending_event IS NULL AND held_notice=0`); c != 1 {
		t.Fatal("archived spam row: want spam_at cleared, archived_at set, pending_event NULL, held_notice 0")
	}
	if got := submissionIDs(t, db, store.ViewArchived); !reflect.DeepEqual(got, []string{"s1"}) {
		t.Fatalf("archived view = %v", got)
	}
}

// An ordinary archive keeps the held event of an inbox row.
func TestArchiveInboxRowKeepsItsHeldEvent(t *testing.T) {
	db := newFormsDB(t)
	mustWrite(t, db, newSub("s0", nil))
	approve(t, db, `[]`)
	mustWrite(t, db, newSub("s1", nil))
	if _, err := db.SetSubmissionsArchived(context.Background(), 1, []string{"s1"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE id='s1' AND pending_event IS NOT NULL`); c != 1 {
		t.Fatal("archiving an inbox row dropped its pending event")
	}
}

func TestUserActionSettlesAPendingCheck(t *testing.T) {
	db := spamDB(t, "a", "b", "c")
	ctx := context.Background()
	execAll(t, db, `UPDATE submissions SET spam_check='pending'`)
	if _, err := db.SetSubmissionsSpam(ctx, 1, []string{"a"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetSubmissionsArchived(ctx, 1, []string{"b"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE spam_check='done'`); c != 2 {
		t.Fatalf("%d settled, want a and b", c)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE id='c' AND spam_check='pending'`); c != 1 {
		t.Fatal("untouched row lost its pending check")
	}
}

// heldAt is subAt held for a spam check.
func heldAt(id string, at time.Time) store.NewSubmission {
	n := subAt(id, at)
	n.Hold = true
	return n
}

// notifyingDB has "contact" approved with notify on, after one submission
// (s0, which created the draft and announced it).
func notifyingDB(t *testing.T) *DB {
	t.Helper()
	db := newFormsDB(t)
	mustWrite(t, db, subAt("s0", formsNow.Add(-time.Hour)))
	if err := db.ApproveForm(context.Background(), 1, "contact", []string{"email"}, formsNow.Add(-time.Hour), formAudit); err != nil {
		t.Fatal(err)
	}
	attributeAll(t, db, nil)
	return db
}

// heldNotice is the submission's held_notice and spam_check (Valid false
// for NULL).
func heldNotice(t *testing.T, db *DB, id string) (int, sql.NullString) {
	t.Helper()
	var bits int
	var check sql.NullString
	if err := db.db.QueryRow(`SELECT held_notice, spam_check FROM submissions WHERE project_id=1 AND id=?`, id).
		Scan(&bits, &check); err != nil {
		t.Fatal(err)
	}
	return bits, check
}

// The spam_check values heldNotice returns.
var (
	checkPending = sql.NullString{String: "pending", Valid: true}
	checkDone    = sql.NullString{String: "done", Valid: true}
)

func draftAnnounced(t *testing.T, db *DB, form string) int {
	t.Helper()
	return countRows(t, db, `SELECT draft_announced FROM forms WHERE project_id=1 AND name=?`, form)
}

// A held write notifies nothing: it records what it owes (bit 1, a
// submission notice under today's condition; bit 2, it created the draft)
// and leaves a draft it created unannounced.
func TestHeldWriteNotifiesNothing(t *testing.T) {
	db := newFormsDB(t)
	mustWrite(t, db, heldAt("s1", formsNow))
	if c := countRows(t, db, `SELECT COUNT(*) FROM notifications`); c != 0 {
		t.Fatalf("%d notifications after a held write that created its draft, want 0", c)
	}
	if bits, check := heldNotice(t, db, "s1"); bits != 2 || check != checkPending {
		t.Fatalf("held_notice, spam_check = %d, %+v; want 2, pending", bits, check)
	}
	if a := draftAnnounced(t, db, "contact"); a != 0 {
		t.Fatalf("draft_announced = %d, want 0", a)
	}
	// A second held write to the unannounced draft owes nothing new.
	mustWrite(t, db, heldAt("s2", formsNow.Add(time.Minute)))
	if bits, _ := heldNotice(t, db, "s2"); bits != 0 {
		t.Fatalf("held_notice of a draft's later submission = %d, want 0", bits)
	}

	db = notifyingDB(t)
	mustWrite(t, db, heldAt("s1", formsNow))
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 0 {
		t.Fatalf("held write to a notifying form notified: %+v", ns)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM form_bursts`); c != 0 {
		t.Fatalf("held write opened a burst window (%d rows)", c)
	}
	if bits, check := heldNotice(t, db, "s1"); bits != 1 || check != checkPending {
		t.Fatalf("held_notice, spam_check = %d, %+v; want 1, pending", bits, check)
	}
	// An unheld write is as before.
	mustWrite(t, db, subAt("s2", formsNow))
	if bits, check := heldNotice(t, db, "s2"); bits != 0 || check.Valid {
		t.Fatalf("unheld write: held_notice, spam_check = %d, %+v; want 0, NULL", bits, check)
	}
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 1 {
		t.Fatalf("unheld write: %d submission notices, want 1", len(ns))
	}
}

// A draft whose first submissions were held and marked spam is announced
// by its first genuine one, once, whatever is released later.
func TestDraftAnnouncedByFirstGenuineSubmission(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	mustWrite(t, db, heldAt("s1", formsNow))
	if _, err := db.SetSubmissionsSpam(ctx, 1, []string{"s1"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if ns := notificationsOf(t, db, store.NotifyFormDraftCreated); len(ns) != 0 {
		t.Fatalf("draft announced by a spam submission: %+v", ns)
	}
	at := formsNow.Add(time.Minute)
	mustWrite(t, db, subAt("s2", at))
	ns := notificationsOf(t, db, store.NotifyFormDraftCreated)
	if len(ns) != 1 || ns[0].Subject != "contact" || ns[0].Fields["form"] != "contact" || !ns[0].CreatedAt.Equal(at) {
		t.Fatalf("draft created = %+v, want one at the genuine write", ns)
	}
	if a := draftAnnounced(t, db, "contact"); a != 1 {
		t.Fatalf("draft_announced = %d, want 1", a)
	}
	mustWrite(t, db, subAt("s3", at.Add(time.Minute)))
	if _, err := db.SetSubmissionsSpam(ctx, 1, []string{"s1"}, false, spamAudit); err != nil {
		t.Fatal(err)
	}
	if ns := notificationsOf(t, db, store.NotifyFormDraftCreated); len(ns) != 1 {
		t.Fatalf("draft announced %d times, want once", len(ns))
	}
	if bits, _ := heldNotice(t, db, "s1"); bits != 0 {
		t.Fatalf("released row keeps held_notice %d", bits)
	}
}

// Nobody was told an unannounced draft existed, so its expiry is silent;
// it is still archived and audited.
func TestExpireUnannouncedDraftIsSilent(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	old := formsNow.Add(-10 * 24 * time.Hour)
	for _, name := range []string{"announced", "unannounced"} {
		n := subAt("s-"+name, old)
		n.Submission.Form = name
		n.DraftUntil = old.Add(7 * 24 * time.Hour)
		n.Hold = name == "unannounced"
		mustWrite(t, db, n)
	}
	if n, err := db.ExpireDrafts(ctx, formsNow); err != nil || n != 2 {
		t.Fatalf("expired %d, err %v; want 2", n, err)
	}
	ns := notificationsOf(t, db, store.NotifyFormDraftDiscarded)
	if len(ns) != 1 || ns[0].Subject != "announced" {
		t.Fatalf("discarded = %+v, want only the announced draft's", ns)
	}
	if rows := auditRows(t, db, "form.expire"); len(rows) != 2 {
		t.Fatalf("form.expire audit rows = %d, want 2", len(rows))
	}
}

// The attribution queue skips spam rows and rows whose check is pending,
// before its LIMIT: older such rows never starve a genuine one.
func TestPendingSubmissionsSkipsSpamAndPending(t *testing.T) {
	db := notifyingDB(t)
	ctx := context.Background()
	mustWrite(t, db, subAt("spam", formsNow.Add(-3*time.Minute)))
	mustWrite(t, db, heldAt("pending", formsNow.Add(-2*time.Minute)))
	mustWrite(t, db, subAt("normal", formsNow.Add(-time.Minute)))
	if _, err := db.SetSubmissionsSpam(ctx, 1, []string{"spam"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	for _, limit := range []int{10, 1} {
		ps, err := db.PendingSubmissions(ctx, formsNow, limit)
		if err != nil {
			t.Fatal(err)
		}
		if len(ps) != 1 || ps[0].ID != "normal" {
			t.Fatalf("limit %d: pending = %+v, want only normal", limit, ps)
		}
	}
	// A settled check is no longer pending.
	execAll(t, db, `UPDATE submissions SET spam_check='done' WHERE id='pending'`)
	if ps, err := db.PendingSubmissions(ctx, formsNow, 10); err != nil || len(ps) != 2 || ps[0].ID != "pending" {
		t.Fatalf("after the check settled: %+v, %v", ps, err)
	}
}

// Both sides of the outbox cutoff: a row marked spam after it was read for
// attribution but before its write keeps its held event (the write changes
// nothing); a row marked spam once its event is in the outbox keeps it
// there. Not spam makes the first eligible again, with its receipt time.
func TestOutboxCutoff(t *testing.T) {
	db := notifyingDB(t)
	ctx := context.Background()
	mustWrite(t, db, subAt("before", formsNow.Add(-2*time.Minute)))
	mustWrite(t, db, subAt("after", formsNow.Add(-time.Minute)))
	ps, err := db.PendingSubmissions(ctx, formsNow, 10)
	if err != nil || len(ps) != 2 {
		t.Fatalf("pending = %+v, %v", ps, err)
	}
	if err := db.AttributeSubmission(ctx, ps[1], ps[1].Event); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetSubmissionsSpam(ctx, 1, []string{"before", "after"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if err := db.AttributeSubmission(ctx, ps[0], ps[0].Event); err != nil {
		t.Fatal(err)
	}
	if c := countRows(t, db, `SELECT COUNT(*) FROM submissions WHERE id='before'
		AND pending_event IS NOT NULL AND pending_write=1 AND unlogged_event IS NULL`); c != 1 {
		t.Fatal("a row marked spam before its attribution write lost its held event")
	}
	us, err := db.UnloggedEvents(ctx, 10)
	if err != nil || len(us) != 1 || us[0].ID != "after" {
		t.Fatalf("outbox = %+v, %v; want after, kept though marked spam later", us, err)
	}
	if _, err := db.SetSubmissionsSpam(ctx, 1, []string{"before"}, false, spamAudit); err != nil {
		t.Fatal(err)
	}
	ps, err = db.PendingSubmissions(ctx, formsNow, 10)
	if err != nil || len(ps) != 1 || ps[0].ID != "before" || !ps[0].Event.TS.Equal(formsNow.Add(-2*time.Minute)) {
		t.Fatalf("after not spam: pending = %+v, %v; want before at its receipt time", ps, err)
	}
}

// Archive drops what a held row owes, so a later restore sends no
// submission notice; restore still announces a draft nobody was told of.
func TestArchiveDropsHeldNotice(t *testing.T) {
	db := notifyingDB(t)
	ctx := context.Background()
	mustWrite(t, db, heldAt("s1", formsNow))
	if _, err := db.SetSubmissionsArchived(ctx, 1, []string{"s1"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if bits, check := heldNotice(t, db, "s1"); bits != 0 || check != checkDone {
		t.Fatalf("archived held row: held_notice, spam_check = %d, %+v; want 0, done", bits, check)
	}
	if _, err := db.SetSubmissionsArchived(ctx, 1, []string{"s1"}, false, spamAudit); err != nil {
		t.Fatal(err)
	}
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 0 {
		t.Fatalf("restore after archive notified: %+v", ns)
	}

	db = newFormsDB(t)
	mustWrite(t, db, heldAt("d1", formsNow))
	if _, err := db.SetSubmissionsArchived(ctx, 1, []string{"d1"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetSubmissionsArchived(ctx, 1, []string{"d1"}, false, spamAudit); err != nil {
		t.Fatal(err)
	}
	if ns := notificationsOf(t, db, store.NotifyFormDraftCreated); len(ns) != 1 {
		t.Fatalf("restore: %d draft announcements, want 1", len(ns))
	}
}

// The attribution queue's partial index carries the query's spam terms,
// so spam rows holding their event for weeks are not walked every pass,
// and the planner uses it for PendingSubmissions.
func TestPendingSubmissionsUsesItsIndex(t *testing.T) {
	db := newFormsDB(t)
	var def string
	if err := db.db.QueryRow(`SELECT sql FROM sqlite_master WHERE type='index' AND name='submissions_pending'`).
		Scan(&def); err != nil {
		t.Fatal(err)
	}
	if want := `WHERE pending_event IS NOT NULL AND spam_at IS NULL AND spam_check IS NOT 'pending'`; !strings.Contains(def, want) {
		t.Fatalf("submissions_pending = %s; want its WHERE to be %s", def, want)
	}
	rows, err := db.db.Query(`EXPLAIN QUERY PLAN `+pendingSubmissionsSQL, fmtTime(formsNow), 10)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(plan, func(d string) bool { return strings.Contains(d, "USING INDEX submissions_pending") }) {
		t.Fatalf("PendingSubmissions plan = %q, want it to use submissions_pending", plan)
	}
}
