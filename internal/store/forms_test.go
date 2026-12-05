package store

import (
	"database/sql/driver"
	"errors"
	"maps"
	"testing"
	"time"
)

// These pure helpers are exercised through the server and the sqlite
// store, but that coverage is not attributed to this package without
// -coverpkg, so they get their own direct tests.
func TestFormOpen(t *testing.T) {
	now := time.Date(2026, 10, 6, 12, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Hour), now.Add(time.Hour)
	cases := []struct {
		name string
		f    Form
		want bool
	}{
		{"draft in window", Form{Status: FormDraft, DraftUntil: &future}, true},
		{"draft past its window", Form{Status: FormDraft, DraftUntil: &past}, false},
		{"draft expiring now", Form{Status: FormDraft, DraftUntil: &now}, false},
		{"approved, no close", Form{Status: FormApproved}, true},
		{"approved, closes later", Form{Status: FormApproved, ClosesAt: &future}, true},
		{"approved, closed", Form{Status: FormApproved, ClosesAt: &past}, false},
		{"archived", Form{Status: FormApproved, ArchivedAt: &past}, false},
	}
	for _, c := range cases {
		if got := c.f.Open(now); got != c.want {
			t.Errorf("%s: Open = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestKeepFields(t *testing.T) {
	in := map[string]string{"email": "a@b.c", "note": "hi", "extra": "x"}
	if got := KeepFields(Form{Status: FormDraft}, in); !maps.Equal(got, in) {
		t.Errorf("draft keeps everything, got %v", got)
	}
	got := KeepFields(Form{Status: FormApproved, ExpectedFields: []string{"email", "note", "absent"}}, in)
	if want := map[string]string{"email": "a@b.c", "note": "hi"}; !maps.Equal(got, want) {
		t.Errorf("approved keeps expected only: got %v, want %v", got, want)
	}
}

func TestStoredEventIsTheSubmissionsShape(t *testing.T) {
	at := time.Date(2026, 10, 12, 9, 0, 0, 0, time.UTC)
	n := NewSubmission{
		Submission: Submission{ProjectID: 4, ID: "sub-1", Form: "contact", ReceivedAt: at},
		Event:      Event{ID: "other", ProjectID: 9, EventName: "x", Path: "/contact", Attributes: map[string]string{"a": "b"}},
	}
	e := n.StoredEvent()
	if e.ID != "sub-1" || e.ProjectID != 4 || !e.TS.Equal(at) || !e.ReceivedAt.Equal(at) ||
		e.Family != FamilyProduct || e.EventName != FormSubmitEvent || e.Path != "/contact" ||
		len(e.Attributes) != 1 || e.Attributes["form"] != "contact" {
		t.Fatalf("StoredEvent = %+v", e)
	}
}

func TestViewPredicate(t *testing.T) {
	for _, c := range []struct {
		view  SubmissionView
		alias string
		want  string
	}{
		{ViewInbox, "", "(spam_at IS NULL AND archived_at IS NULL)"},
		{ViewArchived, "", "(spam_at IS NULL AND archived_at IS NOT NULL)"},
		{ViewSpam, "", "(spam_at IS NOT NULL)"},
		{ViewInbox, "s", "(s.spam_at IS NULL AND s.archived_at IS NULL)"},
		{ViewArchived, "s", "(s.spam_at IS NULL AND s.archived_at IS NOT NULL)"},
		{ViewSpam, "s", "(s.spam_at IS NOT NULL)"},
		{"unknown", "", "(spam_at IS NULL AND archived_at IS NULL)"}, // the inbox, the safe default
	} {
		if got := ViewPredicate(c.view, c.alias); got != c.want {
			t.Errorf("ViewPredicate(%q, %q) = %q, want %q", c.view, c.alias, got, c.want)
		}
	}
}

func TestParseSubmissionView(t *testing.T) {
	for in, want := range map[string]SubmissionView{
		"": ViewInbox, "inbox": ViewInbox, "archived": ViewArchived, "spam": ViewSpam,
	} {
		if got, err := ParseSubmissionView(in); err != nil || got != want {
			t.Errorf("ParseSubmissionView(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"Spam", "trash", " inbox"} {
		if _, err := ParseSubmissionView(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("ParseSubmissionView(%q): err = %v, want ErrInvalid", in, err)
		}
	}
}

func TestConsentValue(t *testing.T) {
	for c, want := range map[Consent]driver.Value{ConsentUnknown: nil, ConsentGiven: int64(1), ConsentNone: int64(0)} {
		if got, err := c.Value(); err != nil || got != want {
			t.Errorf("Consent(%d).Value() = %v, %v; want %v", c, got, err, want)
		}
	}
}
