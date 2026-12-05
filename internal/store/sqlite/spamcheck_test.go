package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// spamState is a submission's spam columns as stored.
type spamState struct {
	at, by, check, claimed sql.NullString
	score                  sql.NullFloat64
}

func spamOf(t *testing.T, db *DB, id string) spamState {
	t.Helper()
	var s spamState
	if err := db.db.QueryRow(`SELECT spam_at, spam_by, spam_check, spam_claimed_at, spam_score
		FROM submissions WHERE project_id=1 AND id=?`, id).Scan(&s.at, &s.by, &s.check, &s.claimed, &s.score); err != nil {
		t.Fatal(err)
	}
	return s
}

// heldEventAt is heldAt with the page's country and referrer set.
func heldEventAt(id string, at time.Time) store.NewSubmission {
	n := heldAt(id, at)
	n.Event.Country, n.Event.ReferrerSource = "DE", "news.example.org"
	return n
}

func claim(t *testing.T, db *DB, now time.Time, limit int) []store.ClaimedCheck {
	t.Helper()
	cs, err := db.ClaimSpamCheck(context.Background(), now, limit)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func ids(cs []store.ClaimedCheck) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return out
}

// A claim takes pending, unclaimed rows within the deadline, oldest first
// and at most limit, once; it carries what the classifier is shown.
func TestClaimSpamCheckClaimsEachPendingRowOnce(t *testing.T) {
	db := notifyingDB(t)
	execAll(t, db, `UPDATE forms SET purpose='Sales enquiries' WHERE name='contact'`)
	mustWrite(t, db, heldEventAt("old", formsNow.Add(-store.SpamCheckDeadline))) // at the deadline: overdue
	// Three seconds left: too close to the deadline to take a slot.
	mustWrite(t, db, heldEventAt("edge", formsNow.Add(-store.SpamCheckDeadline+store.SpamClaimMinLeft)))
	mustWrite(t, db, heldEventAt("a", formsNow.Add(-store.SpamCheckDeadline+store.SpamClaimMinLeft+time.Second)))
	mustWrite(t, db, heldEventAt("b", formsNow.Add(-30*time.Second)))
	mustWrite(t, db, heldEventAt("c", formsNow.Add(-10*time.Second)))
	mustWrite(t, db, subAt("plain", formsNow.Add(-20*time.Second))) // never held

	got := claim(t, db, formsNow, 2)
	if !slices.Equal(ids(got), []string{"a", "b"}) {
		t.Fatalf("claimed %v, want the two oldest with time left", ids(got))
	}
	c := got[0]
	want := store.ClaimedCheck{ProjectID: 1, ID: "a", Form: "contact",
		ReceivedAt: formsNow.Add(-store.SpamCheckDeadline + store.SpamClaimMinLeft + time.Second), ClaimedAt: formsNow,
		Site: "example.com", Page: "/contact", Referrer: "news.example.org", Country: "DE",
		Purpose: "Sales enquiries", ExpectedFields: []string{"email"}, Fields: map[string]string{"email": "a@x.io"}}
	if c.ProjectID != want.ProjectID || c.ID != want.ID || c.Form != want.Form || !c.ReceivedAt.Equal(want.ReceivedAt) ||
		!c.ClaimedAt.Equal(want.ClaimedAt) || c.Site != want.Site || c.Page != want.Page || c.Referrer != want.Referrer ||
		c.Country != want.Country || c.Purpose != want.Purpose || !slices.Equal(c.ExpectedFields, want.ExpectedFields) ||
		!maps.Equal(c.Fields, want.Fields) {
		t.Fatalf("claimed %+v\nwant %+v", c, want)
	}
	if s := spamOf(t, db, "a"); s.claimed.String != fmtTime(formsNow) || s.check.String != "pending" {
		t.Fatalf("claimed row = %+v, want claimed at now and still pending", s)
	}
	if got := claim(t, db, formsNow.Add(time.Second), 10); !slices.Equal(ids(got), []string{"c"}) {
		t.Fatalf("second claim = %v, want only the row nobody claimed", ids(got))
	}
	if got := claim(t, db, formsNow.Add(2*time.Second), 10); len(got) != 0 {
		t.Fatalf("third claim = %v, want none", ids(got))
	}
}

// A held event that does not read leaves the page empty; the claim still
// goes through, so the row is checked on its fields.
func TestClaimSpamCheckWithUnreadableEvent(t *testing.T) {
	db := newFormsDB(t)
	mustWrite(t, db, heldAt("s1", formsNow))
	execAll(t, db, `UPDATE submissions SET pending_event='not json' WHERE id='s1'`)
	got := claim(t, db, formsNow, 10)
	if len(got) != 1 || got[0].Site != "" || got[0].Page != "" || got[0].Fields["email"] != "s1@x.io" ||
		got[0].ExpectedFields != nil {
		t.Fatalf("claimed %+v, want s1 with an empty page and its fields", got)
	}
}

func TestApplySpamVerdictSpamIsSilent(t *testing.T) {
	db := notifyingDB(t)
	mustWrite(t, db, heldAt("s1", formsNow))
	c := claim(t, db, formsNow, 1)[0]
	score := 0.93
	at := formsNow.Add(5 * time.Second)
	ok, err := db.ApplySpamVerdict(context.Background(), c, store.SpamVerdict{Spam: true, Score: &score}, at)
	if err != nil || !ok {
		t.Fatalf("apply = %v, %v; want applied", ok, err)
	}
	s := spamOf(t, db, "s1")
	if s.at.String != fmtTime(at) || s.by.String != "ai" || s.check.String != "done" || s.score.Float64 != 0.93 {
		t.Fatalf("spam row = %+v", s)
	}
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 0 {
		t.Fatalf("a spam verdict notified: %+v", ns)
	}
	if bits, _ := heldNotice(t, db, "s1"); bits != heldSubmissionNotice {
		t.Fatalf("held_notice = %d, want kept for a later Not spam", bits)
	}
}

func TestApplySpamVerdictNotSpamReleases(t *testing.T) {
	db := notifyingDB(t)
	mustWrite(t, db, heldAt("s1", formsNow))
	mustWrite(t, db, heldAt("s2", formsNow))
	cs := claim(t, db, formsNow, 2)
	ctx := context.Background()
	score := 0.1
	at := formsNow.Add(5 * time.Second)
	if ok, err := db.ApplySpamVerdict(ctx, cs[0], store.SpamVerdict{Score: &score}, at); err != nil || !ok {
		t.Fatalf("apply = %v, %v", ok, err)
	}
	s := spamOf(t, db, cs[0].ID)
	if s.at.Valid || s.check.String != "done" || s.score.Float64 != 0.1 || s.by.Valid {
		t.Fatalf("not-spam row = %+v", s)
	}
	ns := notificationsOf(t, db, store.NotifyFormSubmission)
	if len(ns) != 1 || !ns[0].CreatedAt.Equal(at) {
		t.Fatalf("released notifications = %+v, want one stamped at the verdict", ns)
	}
	// Not answered: no score, still released and settled.
	if ok, err := db.ApplySpamVerdict(ctx, cs[1], store.SpamVerdict{}, at); err != nil || !ok {
		t.Fatalf("apply unanswered = %v, %v", ok, err)
	}
	if s := spamOf(t, db, cs[1].ID); s.score.Valid || s.check.String != "done" {
		t.Fatalf("unanswered row = %+v, want no score, done", s)
	}
	if bits, _ := heldNotice(t, db, cs[1].ID); bits != 0 {
		t.Fatalf("held_notice = %d after release", bits)
	}
}

// A verdict stands only for a row still pending under the same claim and
// within the deadline: a person's call, another claim and a late verdict
// all win over it.
func TestApplySpamVerdictIsConditional(t *testing.T) {
	db := notifyingDB(t)
	ctx := context.Background()
	mustWrite(t, db, heldAt("user", formsNow))
	mustWrite(t, db, heldAt("other", formsNow))
	mustWrite(t, db, heldAt("late", formsNow))
	cs := claim(t, db, formsNow, 3)
	byID := map[string]store.ClaimedCheck{}
	for _, c := range cs {
		byID[c.ID] = c
	}
	if _, err := db.SetSubmissionsSpam(ctx, 1, []string{"user"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	foreign := byID["other"]
	foreign.ClaimedAt = formsNow.Add(time.Second)
	spam := store.SpamVerdict{Spam: true}
	for name, tc := range map[string]struct {
		c   store.ClaimedCheck
		now time.Time
	}{
		"user":  {byID["user"], formsNow.Add(time.Second)},
		"other": {foreign, formsNow.Add(time.Second)},
		"late":  {byID["late"], formsNow.Add(store.SpamCheckDeadline)},
	} {
		ok, err := db.ApplySpamVerdict(ctx, tc.c, store.SpamVerdict{}, tc.now)
		if err != nil || ok {
			t.Errorf("%s: not-spam applied = %v, %v; want dropped", name, ok, err)
		}
		if ok, _ := db.ApplySpamVerdict(ctx, tc.c, spam, tc.now); ok {
			t.Errorf("%s: spam applied", name)
		}
	}
	if s := spamOf(t, db, "user"); s.by.String != "user" || s.check.String != "done" {
		t.Errorf("the person's call changed: %+v", s)
	}
	for _, id := range []string{"other", "late"} {
		if s := spamOf(t, db, id); s.check.String != "pending" || s.at.Valid {
			t.Errorf("%s = %+v, want untouched", id, s)
		}
	}
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 0 {
		t.Errorf("a dropped verdict notified: %+v", ns)
	}
}

// The sweep gives up overdue rows, claimed or not, in bounded batches, and
// releases them; a row within its deadline waits.
func TestGiveUpSpamChecksReleasesOverdueRows(t *testing.T) {
	db := notifyingDB(t)
	ctx := context.Background()
	for i, id := range []string{"o1", "o2", "o3"} {
		mustWrite(t, db, heldAt(id, formsNow.Add(-3*time.Minute+time.Duration(i)*time.Second)))
	}
	mustWrite(t, db, heldAt("fresh", formsNow.Add(-time.Minute)))
	claim(t, db, formsNow.Add(-2*time.Minute-50*time.Second), 1) // o1 claimed before its deadline
	for _, want := range []int{2, 1, 0} {
		n, err := db.GiveUpSpamChecks(ctx, formsNow, 2)
		if err != nil || n != want {
			t.Fatalf("gave up %d, %v; want %d", n, err, want)
		}
	}
	for _, id := range []string{"o1", "o2", "o3"} {
		if s := spamOf(t, db, id); s.check.String != "failed" || s.at.Valid {
			t.Errorf("%s = %+v, want failed, not spam", id, s)
		}
	}
	if s := spamOf(t, db, "fresh"); s.check.String != "pending" {
		t.Errorf("fresh = %+v, want still pending", s)
	}
	ns := notificationsOf(t, db, store.NotifyFormSubmission)
	if len(ns) != 1 || ns[0].Fields["count"] != "1" {
		// The first release notifies at once; the two after it join its
		// burst window, sent by FlushFormBursts.
		t.Errorf("notifications = %+v, want the burst's first", ns)
	}
	if c := countRows(t, db, `SELECT pending FROM form_bursts WHERE form='contact'`); c != 2 {
		t.Errorf("burst pending = %d, want 2", c)
	}
	// A given-up row's event is the attribution job's again.
	if ps, err := db.PendingSubmissions(ctx, formsNow, 10); err != nil || len(ps) != 3 {
		t.Errorf("attribution queue = %d rows, %v; want the three released", len(ps), err)
	}
}

func TestReleaseUncheckedClearsTheCheck(t *testing.T) {
	db := notifyingDB(t)
	ctx := context.Background()
	mustWrite(t, db, heldAt("s1", formsNow))
	mustWrite(t, db, heldAt("marked", formsNow))
	mustWrite(t, db, heldAt("late", formsNow))
	cs := claim(t, db, formsNow, 3)
	byID := map[string]store.ClaimedCheck{}
	for _, c := range cs {
		byID[c.ID] = c
	}
	if _, err := db.SetSubmissionsSpam(ctx, 1, []string{"marked"}, true, spamAudit); err != nil {
		t.Fatal(err)
	}
	at := formsNow.Add(time.Second)
	for _, id := range []string{"s1", "marked"} {
		if err := db.ReleaseUnchecked(ctx, byID[id], at); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.ReleaseUnchecked(ctx, byID["late"], formsNow.Add(store.SpamCheckDeadline)); err != nil {
		t.Fatal(err)
	}
	if s := spamOf(t, db, "s1"); s.check.Valid || s.score.Valid {
		t.Fatalf("released row = %+v, want spam_check NULL", s)
	}
	if s := spamOf(t, db, "marked"); s.check.String != "done" || s.by.String != "user" {
		t.Fatalf("a person's call was undone: %+v", s)
	}
	if s := spamOf(t, db, "late"); s.check.String != "pending" {
		t.Fatalf("late = %+v, want left to the sweep", s)
	}
	if ns := notificationsOf(t, db, store.NotifyFormSubmission); len(ns) != 1 {
		t.Fatalf("notifications = %+v, want s1's alone", ns)
	}
}

func TestProjectSpamFilterReadsTheDatabase(t *testing.T) {
	db := newFormsDB(t)
	ctx := context.Background()
	if on, err := db.ProjectSpamFilter(ctx, 1); err != nil || !on {
		t.Fatalf("default = %v, %v; want on", on, err)
	}
	execAll(t, db, `UPDATE projects SET spam_filter=0 WHERE id=1`)
	if on, err := db.ProjectSpamFilter(ctx, 1); err != nil || on {
		t.Fatalf("after turning off = %v, %v", on, err)
	}
	if _, err := db.ProjectSpamFilter(ctx, 99); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("unknown project: %v, want ErrNotFound", err)
	}
	execAll(t, db, `UPDATE projects SET archived_at='2026-01-01T00:00:00Z' WHERE id=2`)
	if _, err := db.ProjectSpamFilter(ctx, 2); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("archived project: %v, want ErrNotFound", err)
	}
}

// The error branches: a row that does not read fails the claim, and a
// write the database refuses (a trigger here, a missing table for the
// release's notification) fails the call, naming the submission.
func TestSpamCheckErrors(t *testing.T) {
	ctx := context.Background()
	// Stored fields or a received_at that do not read: the row is claimed
	// with Err set (naming the column, never the value), the rest of the
	// batch is not held up, and the checker can release it unchecked.
	for name, bad := range map[string]string{
		"fields":      `UPDATE submissions SET fields='nope' WHERE id='s1'`,
		"received_at": `UPDATE submissions SET received_at='2026-10-06T12:00' WHERE id='s1'`,
	} {
		db := notifyingDB(t)
		mustWrite(t, db, heldAt("s1", formsNow))
		mustWrite(t, db, heldAt("s2", formsNow))
		execAll(t, db, bad)
		cs, err := db.ClaimSpamCheck(ctx, formsNow, 10)
		if err != nil || len(cs) != 2 {
			t.Fatalf("%s: claimed %d, %v; want both rows", name, len(cs), err)
		}
		byID := map[string]store.ClaimedCheck{cs[0].ID: cs[0], cs[1].ID: cs[1]}
		if e := byID["s1"].Err; e == nil || strings.Contains(e.Error(), "nope") || strings.Contains(e.Error(), "12:00") {
			t.Errorf("%s: s1 Err = %v, want one naming the column, not its value", name, e)
		}
		if byID["s2"].Err != nil {
			t.Errorf("%s: s2 Err = %v", name, byID["s2"].Err)
		}
		if err := db.ReleaseUnchecked(ctx, byID["s1"], formsNow); err != nil {
			t.Fatal(err)
		}
		if s := spamOf(t, db, "s1"); s.check.Valid {
			t.Errorf("%s: s1 = %+v, want released unchecked", name, s)
		}
	}
	// Unreadable expected fields leave them out; the row is still checked.
	{
		db := notifyingDB(t)
		mustWrite(t, db, heldAt("s1", formsNow))
		execAll(t, db, `UPDATE forms SET expected_fields='nope'`)
		cs := claim(t, db, formsNow, 10)
		if len(cs) != 1 || cs[0].Err != nil || cs[0].ExpectedFields != nil || cs[0].Fields["email"] != "s1@x.io" {
			t.Errorf("claimed %+v, want s1 without expected fields", cs)
		}
	}

	db := notifyingDB(t)
	for _, id := range []string{"s1", "s2", "s3"} {
		mustWrite(t, db, heldAt(id, formsNow))
	}
	cs := claim(t, db, formsNow, 3)
	execAll(t, db, `CREATE TRIGGER refuse BEFORE UPDATE ON submissions BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	if _, err := db.ApplySpamVerdict(ctx, cs[0], store.SpamVerdict{Spam: true}, formsNow); err == nil {
		t.Error("spam verdict written through a refusing trigger")
	}
	if _, err := db.ApplySpamVerdict(ctx, cs[0], store.SpamVerdict{}, formsNow); err == nil {
		t.Error("not-spam verdict written through a refusing trigger")
	}
	if err := db.ReleaseUnchecked(ctx, cs[0], formsNow); err == nil {
		t.Error("unchecked release written through a refusing trigger")
	}
	if _, err := db.GiveUpSpamChecks(ctx, formsNow.Add(time.Hour), 10); err == nil {
		t.Error("give-up written through a refusing trigger")
	}
	mustWrite(t, db, heldAt("s4", formsNow))
	if _, err := db.ClaimSpamCheck(ctx, formsNow, 10); err == nil {
		t.Error("claim written through a refusing trigger")
	}
	execAll(t, db, `DROP TRIGGER refuse`, `DROP TABLE form_bursts`)
	if _, err := db.ApplySpamVerdict(ctx, cs[0], store.SpamVerdict{}, formsNow); err == nil {
		t.Error("not-spam verdict whose release failed was written")
	}
	if err := db.ReleaseUnchecked(ctx, cs[1], formsNow); err == nil {
		t.Error("unchecked release whose notification failed was written")
	}
	if _, err := db.GiveUpSpamChecks(ctx, formsNow.Add(time.Hour), 10); err == nil {
		t.Error("give-up whose release failed was written")
	}
	if s := spamOf(t, db, "s1"); s.check.String != "pending" {
		t.Errorf("a failed write left %+v, want rolled back", s)
	}
	execAll(t, db, `DROP TABLE submissions`)
	if _, err := db.ClaimSpamCheck(ctx, formsNow, 10); err == nil {
		t.Error("claim without a submissions table succeeded")
	}
	if _, err := db.GiveUpSpamChecks(ctx, formsNow, 10); err == nil {
		t.Error("give-up without a submissions table succeeded")
	}
}
