package store

import (
	"errors"
	"slices"
	"time"
)

// Form statuses.
const (
	FormDraft    = "draft"
	FormApproved = "approved"
)

// FormSubmitEvent is the product event an approved form's submission writes.
const FormSubmitEvent = "$form_submit"

// ErrFormClosed is the refusal of a submission to an archived form, a
// draft past draft_until, or a form past closes_at.
var ErrFormClosed = errors.New("form closed")

// Form is a row of forms: a named place a project's pages post to.
type Form struct {
	ProjectID       int64
	Name            string
	Status          string // FormDraft | FormApproved
	Purpose         string
	ReturnURL       string
	Fields          []string // every field name seen, sorted
	ExpectedFields  []string // nil while draft
	CreatedAt       time.Time
	DraftUntil      *time.Time // nil once approved
	ApprovedAt      *time.Time
	ClosesAt        *time.Time
	LastSubmittedAt *time.Time
	ArchivedAt      *time.Time
	SeenAt          *time.Time // how far the console has read; nil: never
	// Notify is the notify-on-submission setting: an approved, active
	// form with it on adds a form_submission notification per submission
	// (folded into bursts, FormBurstWindow). ApproveForm turns it on.
	Notify         bool
	Submissions    int // the inbox view (neither archived nor spam); filled by ListForms only
	NewSubmissions int // inbox, received after SeenAt; filled by ListForms only
	// ArchivedSubmissions counts the archived ones, purged
	// RETENTION_ARCHIVED_DAYS after archiving; filled by ListForms only.
	ArchivedSubmissions int
	// SpamSubmissions counts the ones in the spam view, purged
	// RETENTION_SPAM_DAYS after being marked; filled by ListForms only.
	SpamSubmissions int
}

// Open reports whether the form accepts a submission at now: not archived,
// a draft not yet past draft_until, and not past closes_at.
func (f Form) Open(now time.Time) bool {
	if f.ArchivedAt != nil {
		return false
	}
	if f.Status == FormDraft && f.DraftUntil != nil && !f.DraftUntil.After(now) {
		return false
	}
	return f.ClosesAt == nil || f.ClosesAt.After(now)
}

// KeepFields returns the fields a submission to f stores: all of them on
// a draft, only the expected ones on an approved form.
func KeepFields(f Form, fields map[string]string) map[string]string {
	if f.Status != FormApproved {
		return fields
	}
	kept := make(map[string]string, len(f.ExpectedFields))
	for k, v := range fields {
		if slices.Contains(f.ExpectedFields, k) {
			kept[k] = v
		}
	}
	return kept
}

// Attribution is where the visit a submission arrived in came from: the
// referrer and campaign of the submitter's last non-direct visit. The
// submission keeps it, as a JSON object with empty values left out, for as
// long as it is kept, so a new key is a new field here and no migration;
// its $form_submit event carries the same values.
type Attribution struct {
	Referrer    string `json:"referrer,omitempty"`
	UTMSource   string `json:"utm_source,omitempty"`
	UTMMedium   string `json:"utm_medium,omitempty"`
	UTMCampaign string `json:"utm_campaign,omitempty"`
}

// Submission is a row of submissions: what the visitor typed and where the
// visit came from. Everything else about it (the page, the visitor, the
// environment) is on its $form_submit event, which has the same id.
type Submission struct {
	ProjectID   int64
	ID          string
	Form        string
	ReceivedAt  time.Time
	Fields      map[string]string // as sent (after flattening); WriteSubmission applies KeepFields
	Attribution Attribution
	// ArchivedAt is when the submission itself was archived, nil while
	// active; set by GetSubmission and FindSubmissions.
	ArchivedAt *time.Time
	// FormArchived: its form is archived; set by FindSubmissions only.
	FormArchived bool
	// Spam is the spam state; set by GetSubmission and FindSubmissions.
	Spam SpamInfo
}

// SpamInfo is a submission's spam state (migration 053). At is set while
// the submission is in the spam view.
type SpamInfo struct {
	At    *time.Time
	By    string   // "ai" or "user": who made the latest call; "" if none
	Score *float64 // the AI's probability (0-1), when it answered
	Check string   // "pending", "done", "failed"; "" = never subject to a check
}

// SubmissionView is one of the three views a submission is in, exactly
// one at a time: the latest action wins.
type SubmissionView string

const (
	ViewInbox    SubmissionView = "inbox"    // neither spam nor archived
	ViewArchived SubmissionView = "archived" // archived and not spam
	ViewSpam     SubmissionView = "spam"     // spam, archived or not
)

// ViewPredicate is the SQL condition for a submission being in view v, over
// a submissions table known as alias ("" for none). It is the one
// definition of the views: the SQLite store's viewPredicate must equal it
// (a test binds them), and code that reads submissions through the
// read-only engine (the activity count, a form's table) builds from it.
func ViewPredicate(v SubmissionView, alias string) string {
	if alias != "" {
		alias += "."
	}
	switch v {
	case ViewArchived:
		return "(" + alias + "spam_at IS NULL AND " + alias + "archived_at IS NOT NULL)"
	case ViewSpam:
		return "(" + alias + "spam_at IS NOT NULL)"
	}
	return "(" + alias + "spam_at IS NULL AND " + alias + "archived_at IS NULL)"
}

// ParseSubmissionView reads a view name; "" is the inbox. Anything else
// is ErrInvalid.
func ParseSubmissionView(s string) (SubmissionView, error) {
	switch v := SubmissionView(s); v {
	case ViewInbox, ViewArchived, ViewSpam:
		return v, nil
	case "":
		return ViewInbox, nil
	}
	return "", Refuse(ErrInvalid, "unknown view %q (inbox, archived or spam)", s)
}

// NewSubmission is what ingest hands the store: the submission, the
// draft_until a newly created form gets, and the event as the request
// knows it (StoredEvent gives its final shape). The store keeps it with
// the submission, pending, and AttributeSubmission writes it once the
// source is found, only on a form approved on arrival.
type NewSubmission struct {
	Submission Submission
	DraftUntil time.Time
	Event      Event
	// ConnectionID is the connection hash of the request (the actor a
	// view sent without an id gets), whatever actor Event has: the lookup
	// follows it to the views sent before consent gave the visitor an id.
	ConnectionID string
	// Hold queues the submission for a spam check (spam_check 'pending'):
	// the write notifies nothing and records what it owes instead, and its
	// event waits for the verdict.
	Hold bool
}

// StoredEvent is the $form_submit event an approved form's submission is
// stored as: the submission's id, project and instant (a later delete
// finds the event by them), the product family, and the form's name as
// its only attribute; the rest (session, environment) as ingest set it.
func (n NewSubmission) StoredEvent() Event {
	ev, sub := n.Event, n.Submission
	ev.ID, ev.ProjectID, ev.TS = sub.ID, sub.ProjectID, sub.ReceivedAt
	ev.Family, ev.EventName = FamilyProduct, FormSubmitEvent
	ev.Attributes = map[string]string{"form": sub.Form}
	if ev.ReceivedAt.IsZero() {
		ev.ReceivedAt = sub.ReceivedAt
	}
	return ev
}

// PendingSubmission is a submission waiting for its attribution: the
// $form_submit event the request built (StoredEvent's shape: the actor,
// the page, the country, what the client sent of its source), and
// whether to write it, decided by the form being approved on arrival.
type PendingSubmission struct {
	ProjectID    int64
	ID           string
	ReceivedAt   time.Time
	Event        Event
	WriteEvent   bool
	ConnectionID string // NewSubmission.ConnectionID, "" if none
	// Err is why the stored event could not be read; Event is zero and
	// WriteEvent false when it is set. The submission is still listed, so
	// the job can clear it rather than meet it again every minute.
	Err error
}

// UnloggedEvent is a submission's $form_submit event written to SQLite
// and not yet to the event files: the outbox the attribution job flushes.
// MarkLogged reads only ProjectID and ID.
type UnloggedEvent struct {
	ProjectID int64
	ID        string
	Event     Event
	// Err is why the stored event could not be read; Event is zero when
	// it is set. It is still listed, so the job can mark it logged.
	Err error
}

// SpamCheckDeadline is how long after its receipt a held submission waits
// for its spam check. Past it the check is given up (spam_check 'failed')
// and the submission released as genuine: the filter fails open, so a
// slow or absent model never loses a lead.
const SpamCheckDeadline = 2 * time.Minute

// SpamClaimMinLeft is the least time to its deadline a held submission
// must have to be claimed for a check: one closer is left to the
// deadline's give-up rather than take a slot for a call that cannot end.
const SpamClaimMinLeft = 3 * time.Second

// ClaimedCheck is a held submission a spam checker claimed
// (ClaimSpamCheck): what the classifier is shown of it, and the claim
// (ClaimedAt) that every later write for it must still match.
type ClaimedCheck struct {
	ProjectID  int64
	ID         string
	Form       string
	ReceivedAt time.Time
	ClaimedAt  time.Time
	// Site is the page's host, Page its path, Referrer the referrer's
	// host and Country the visitor's, from the held $form_submit event;
	// empty when it does not read.
	Site, Page, Referrer, Country string
	// Purpose and ExpectedFields are the form's (its description, written
	// by the owner, and the field names it keeps).
	Purpose        string
	ExpectedFields []string
	Fields         map[string]string // as stored
	// Err is why the row does not read (its stored fields or received_at;
	// never their values). The claim is taken all the same, and the
	// checker releases the row unchecked; only ProjectID, ID, Form and
	// ClaimedAt are set.
	Err error
}

// SpamVerdict is a spam check's outcome as the store writes it: Spam moves
// the submission to the spam view silently, else it is released. Score is
// the model's probability, nil when it did not answer.
type SpamVerdict struct {
	Spam  bool
	Score *float64
}
