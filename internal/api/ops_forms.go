package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/manage"
	"github.com/dmtrkzntsv/twillingate/internal/reporting"
	"github.com/dmtrkzntsv/twillingate/internal/shared/readsql"
	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// Forms and their submissions (spec D8). A submission's table runs SQL
// the server builds (manage.QuerySubmissions) on h.subs, the handle that
// may read submissions; custom SQL never reaches them.

type formIn struct {
	ProjectID int64  `json:"project_id" jsonschema:"project id; call list_projects first"`
	Name      string `json:"name" jsonschema:"form name, as list_forms shows it"`
}

type listFormsIn struct {
	ProjectID int64 `json:"project_id" jsonschema:"project id; call list_projects first"`
	Archived  bool  `json:"archived,omitempty" jsonschema:"true lists the archived forms instead of the active ones"`
}

type formOut struct {
	Name            string   `json:"name"`
	Status          string   `json:"status" jsonschema:"draft or approved"`
	Purpose         string   `json:"purpose"`
	ReturnURL       string   `json:"return_url"`
	Fields          []string `json:"fields" jsonschema:"every field name submissions have sent, sorted"`
	ExpectedFields  []string `json:"expected_fields,omitempty" jsonschema:"the fields an approved form keeps; absent on a draft"`
	CreatedAt       string   `json:"created_at"`
	DraftUntil      string   `json:"draft_until,omitempty" jsonschema:"a draft is archived at this time unless approved"`
	ApprovedAt      string   `json:"approved_at,omitempty"`
	ClosesAt        string   `json:"closes_at,omitempty" jsonschema:"submissions from this time on are refused"`
	Submissions     int      `json:"submissions"`
	LastSubmittedAt string   `json:"last_submitted_at,omitempty"`
	NewSubmissions  int      `json:"new_submissions" jsonschema:"submissions received after seen_at (all of them when never seen)"`
	ArchivedSubs    int      `json:"archived_submissions" jsonschema:"archived submissions, purged RETENTION_ARCHIVED_DAYS after archiving unless restored"`
	SpamSubs        int      `json:"spam_submissions" jsonschema:"submissions in the spam view, purged RETENTION_SPAM_DAYS after being marked unless marked not spam"`
	SeenAt          string   `json:"seen_at,omitempty" jsonschema:"how far the console has read this form's submissions; absent when never"`
	Notify          bool     `json:"notify_submissions" jsonschema:"an approved, active form notifies on each submission (bursts within 15 minutes fold into one follow-up); approval turns it on"`
	Archived        bool     `json:"archived"`
	ArchivedAt      string   `json:"archived_at,omitempty"`
}

type markSeenIn struct {
	ProjectID int64  `json:"project_id" jsonschema:"project id"`
	Name      string `json:"name" jsonschema:"form name"`
	Until     string `json:"until" jsonschema:"RFC 3339 time: the form's last_submitted_at as the page loaded it"`
}

type listFormsOut struct {
	Forms []formOut `json:"forms"`
	// ActionBase is where a plain HTML form posts: the collector's public
	// URL (INGEST_URL) + /ingest/forms, so a form's action is
	// <action_base>/<name>?key=<key>. Empty when INGEST_URL is not set.
	ActionBase string `json:"action_base" jsonschema:"INGEST_URL + /ingest/forms, where a plain HTML form posts (<action_base>/<name>?key=<key>); empty when INGEST_URL is not configured"`
}

type approveFormIn struct {
	ProjectID      int64    `json:"project_id" jsonschema:"project id; call list_projects first"`
	Name           string   `json:"name" jsonschema:"a draft form's name"`
	ExpectedFields []string `json:"expected_fields" jsonschema:"the fields to keep, one or more; pick them from list_forms' fields"`
}

type createFormIn struct {
	ProjectID      int64    `json:"project_id" jsonschema:"project id; call list_projects first"`
	Name           string   `json:"name" jsonschema:"the form's name: 1 to 64 of a-z, 0-9, _ and -; the page posts to /ingest/forms/<name>. A name the project already has, archived forms included, is a conflict"`
	Purpose        string   `json:"purpose,omitempty" jsonschema:"what the form is for, shown in the console; may be empty"`
	ExpectedFields []string `json:"expected_fields" jsonschema:"the fields to keep, one or more"`
	ReturnURL      string   `json:"return_url,omitempty" jsonschema:"where a plain HTML form sends the visitor back when it sets no $redirect: an absolute http(s) URL whose origin is in the project's allowed_origins; omit for none"`
}

type moveFormIn struct {
	ProjectID int64  `json:"project_id" jsonschema:"project id; call list_projects first"`
	Name      string `json:"name" jsonschema:"a live form's name"`
	After     string `json:"after" jsonschema:"the live form to go right after; empty first"`
}

type updateFormIn struct {
	ProjectID      int64        `json:"project_id" jsonschema:"project id; call list_projects first"`
	Name           string       `json:"name" jsonschema:"form name"`
	Purpose        *string      `json:"purpose,omitempty" jsonschema:"what the form is for, shown in the console; omit to keep"`
	ReturnURL      *string      `json:"return_url,omitempty" jsonschema:"where a plain HTML form sends the visitor back when it sets no $redirect: an absolute http(s) URL whose origin is in the project's allowed_origins; empty clears it; omit to keep"`
	ClosesAt       optionalTime `json:"closes_at,omitempty" jsonschema:"RFC 3339 time from which submissions are refused; null reopens; omit to keep"`
	ExpectedFields *[]string    `json:"expected_fields,omitempty" jsonschema:"approved forms only: replaces the fields kept, one or more; omit to keep"`
	AddFields      []string     `json:"add_fields,omitempty" jsonschema:"field names to add before any submission sends them: they join fields, and an approved form keeps them (appended to expected_fields, after any expected_fields given)"`
	Notify         *bool        `json:"notify_submissions,omitempty" jsonschema:"true or false: notify on each submission to the approved, active form (never the field values); approval turns it on; omit to keep"`
}

// optionalTime is a JSON field that tells absent (set false), null (set,
// at nil) and a time apart: update_form's closes_at, where null reopens.
type optionalTime struct {
	set bool
	at  *time.Time
}

func (o *optionalTime) UnmarshalJSON(b []byte) error {
	o.set, o.at = true, nil
	if string(b) == "null" {
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return invalidf("must be an RFC 3339 time or null")
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return invalidf("%q is not an RFC 3339 time such as 2026-10-09T17:00:00Z", s)
	}
	t = t.UTC()
	o.at = &t
	return nil
}

type listSubmissionsIn struct {
	ProjectID int64  `json:"project_id" jsonschema:"project id; call list_projects first"`
	Name      string `json:"name" jsonschema:"form name"`
	View      string `json:"view,omitempty" jsonschema:"inbox (the default), archived (with an Archived column) or spam"`
	Archived  bool   `json:"archived,omitempty" jsonschema:"alias of view archived; disagreeing with view is refused"`
	Filters   string `json:"filters,omitempty" jsonschema:"a JSON list of {column, op, value} on the table's columns; op is =, !=, <, >, in or not in; in/not in take a list. As widget_data's"`
	Sort      string `json:"sort,omitempty" jsonschema:"<column>:asc or <column>:desc; newest first without one"`
	Distinct  string `json:"distinct,omitempty" jsonschema:"return [value, rows] for this column among rows matching the other filters, most frequent first, instead of the rows"`
	Offset    int    `json:"offset,omitempty" jsonschema:"rows to skip"`
	Limit     int    `json:"limit,omitempty" jsonschema:"page size, 1 to CONSOLE_QUERY_ROWS_MAX (the default)"`
}

type submissionsOut struct {
	Columns []string           `json:"columns"`
	Rows    [][]string         `json:"rows"`
	IDs     []string           `json:"ids,omitzero" jsonschema:"each row's submission id, in row order; absent with distinct"`
	Spam    map[string]spamOut `json:"spam,omitempty" jsonschema:"spam state by submission id, for the rows that have any (marked as spam, or checked by the AI or waiting for it); absent with distinct"`
	Matched int                `json:"matched" jsonschema:"rows (with distinct, values) passing the filters"`
	Total   int                `json:"total" jsonschema:"the form's submissions before any filter"`
	Offset  int                `json:"offset"`
	Limit   int                `json:"limit"`
}

// spamOut is a submission's spam state.
type spamOut struct {
	At    string   `json:"at,omitempty" jsonschema:"when it was marked as spam (RFC 3339); absent while it is not spam"`
	By    string   `json:"by,omitempty" jsonschema:"ai or user: who made the latest spam or not-spam call"`
	Score *float64 `json:"score,omitempty" jsonschema:"the AI's probability that it is spam, 0 to 1, when the AI answered"`
	Check string   `json:"check,omitempty" jsonschema:"pending (waiting for the AI), done or failed (the AI gave up); absent when it was never checked"`
}

// toSpamOut is nil for a submission with no spam state at all.
func toSpamOut(s store.SpamInfo) *spamOut {
	if s.At == nil && s.By == "" && s.Score == nil && s.Check == "" {
		return nil
	}
	return &spamOut{At: fmtOptTime(s.At), By: s.By, Score: s.Score, Check: s.Check}
}

type submissionIn struct {
	ProjectID int64  `json:"project_id" jsonschema:"project id; call list_projects first"`
	Name      string `json:"name" jsonschema:"form name"`
	ID        string `json:"id" jsonschema:"submission id, from list_submissions' ids"`
}

type submissionOut struct {
	ID         string            `json:"id"`
	Form       string            `json:"form"`
	ReceivedAt string            `json:"received_at"`
	Fields     map[string]string `json:"fields"`
	ArchivedAt string            `json:"archived_at,omitempty" jsonschema:"when the submission was archived; absent while active"`
	Spam       *spamOut          `json:"spam,omitempty" jsonschema:"spam state: at, by, score, check; absent when it has none"`
	// The page, the visitor and the environment are on the $form_submit
	// event, which has the same id.
	Attribution store.Attribution `json:"attribution" jsonschema:"where the visit the submission arrived in came from: its last non-direct visit within ATTRIBUTION_DAYS (default 7), or the $referrer/$utm_* it sent: referrer, utm_source, utm_medium, utm_campaign, each left out when empty; {} until the attribution job has run (about a minute after arrival) and when the visit was direct"`
}

type findSubmissionsIn struct {
	ProjectID int64  `json:"project_id" jsonschema:"project id; call list_projects first"`
	Search    string `json:"search" jsonschema:"text a field value contains, at least 2 characters, ASCII case-insensitive (an email, a name)"`
	Limit     int    `json:"limit,omitempty" jsonschema:"page size, 1 to 500; default 100"`
	Cursor    string `json:"cursor,omitempty" jsonschema:"next_cursor from the previous page; omit for the first"`
}

// foundSubmission is a submission find_submissions found, with whether
// it or its form is archived: a search reaches both.
type foundSubmission struct {
	submissionOut
	Archived bool `json:"archived" jsonschema:"it or its form is archived: hidden from the active tables, purged RETENTION_ARCHIVED_DAYS after archiving unless restored"`
}

type findSubmissionsOut struct {
	Submissions []foundSubmission `json:"submissions"`
	NextCursor  string            `json:"next_cursor,omitempty" jsonschema:"pass as cursor for the next page; absent on the last"`
}

// submissionsSelectorIn chooses submissions for archive_submissions and
// restore_submissions.
type submissionsSelectorIn struct {
	ProjectID int64    `json:"project_id" jsonschema:"project id; call list_projects first"`
	IDs       []string `json:"ids,omitempty" jsonschema:"submission ids"`
	Form      string   `json:"form,omitempty" jsonschema:"with filters: the form whose table the filters apply to"`
	View      string   `json:"view,omitempty" jsonschema:"with form and filters: the view whose table the filters apply to (inbox, archived or spam); the default is inbox for archive_submissions and mark_spam, archived for restore_submissions, spam for mark_not_spam; ids and search ignore it"`
	Filters   string   `json:"filters,omitempty" jsonschema:"with form: list_submissions' filters, at least one; every row they match"`
	Search    string   `json:"search,omitempty" jsonschema:"as find_submissions: every submission it finds"`
}

type archiveSubmissionsOut struct {
	Archived int `json:"archived"`
}

type restoreSubmissionsOut struct {
	Restored int `json:"restored"`
}

type markSpamOut struct {
	Marked int `json:"marked"`
}

type markNotSpamOut struct {
	Unmarked int `json:"unmarked"`
}

type exportSubmissionsIn struct {
	ProjectID int64  `json:"project_id" jsonschema:"project id"`
	Name      string `json:"name" jsonschema:"form name"`
	View      string `json:"view,omitempty" jsonschema:"as list_submissions"`
	Archived  bool   `json:"archived,omitempty" jsonschema:"as list_submissions"`
	Filters   string `json:"filters,omitempty" jsonschema:"as list_submissions"`
	Sort      string `json:"sort,omitempty" jsonschema:"as list_submissions"`
}

func fmtTime(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func fmtOptTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return fmtTime(*t)
}

// toFormOut and toSubmissionOut carry the store's lists and maps as they
// are: forms.fields is always a JSON list and submissions.fields always an
// object, so neither is ever nil.
func toFormOut(f store.Form) formOut {
	return formOut{Name: f.Name, Status: f.Status, Purpose: f.Purpose, ReturnURL: f.ReturnURL,
		Fields: f.Fields, ExpectedFields: f.ExpectedFields, CreatedAt: fmtTime(f.CreatedAt),
		DraftUntil: fmtOptTime(f.DraftUntil), ApprovedAt: fmtOptTime(f.ApprovedAt), ClosesAt: fmtOptTime(f.ClosesAt),
		Submissions: f.Submissions, LastSubmittedAt: fmtOptTime(f.LastSubmittedAt),
		NewSubmissions: f.NewSubmissions, ArchivedSubs: f.ArchivedSubmissions, SpamSubs: f.SpamSubmissions, SeenAt: fmtOptTime(f.SeenAt), Notify: f.Notify,
		Archived: f.ArchivedAt != nil, ArchivedAt: fmtOptTime(f.ArchivedAt)}
}

func toSubmissionOut(s store.Submission) submissionOut {
	return submissionOut{ID: s.ID, Form: s.Form, ReceivedAt: fmtTime(s.ReceivedAt), Fields: s.Fields,
		ArchivedAt: fmtOptTime(s.ArchivedAt), Spam: toSpamOut(s.Spam), Attribution: s.Attribution}
}

func (h *host) listForms(ctx context.Context, in listFormsIn) (listFormsOut, error) {
	fs, err := h.ops.ListForms(ctx, in.ProjectID, in.Archived)
	if err != nil {
		return listFormsOut{}, h.projectErr(ctx, in.ProjectID, err)
	}
	out := listFormsOut{Forms: []formOut{}}
	if h.ingestURL != "" {
		out.ActionBase = h.ingestURL + "/ingest/forms"
	}
	for _, f := range fs {
		out.Forms = append(out.Forms, toFormOut(f))
	}
	return out, nil
}

func (h *host) markFormSeen(ctx context.Context, in markSeenIn) (okOut, error) {
	until, err := time.Parse(time.RFC3339, in.Until)
	if err != nil {
		return okOut{}, invalidf("until %q is not an RFC 3339 time such as 2026-10-08T10:00:00Z", in.Until)
	}
	// Not projectErr: an unknown form is as likely as an unknown project,
	// and the store's refusal names which.
	return okWith("seen", h.ops.MarkFormSeen(ctx, in.ProjectID, in.Name, until))
}

func (h *host) createForm(ctx context.Context, in createFormIn) (formOut, error) {
	f, err := h.ops.CreateForm(ctx, actorFrom(ctx), in.ProjectID, manage.NewForm{Name: in.Name, Purpose: in.Purpose,
		ExpectedFields: in.ExpectedFields, ReturnURL: in.ReturnURL})
	if err != nil {
		return formOut{}, h.projectErr(ctx, in.ProjectID, err)
	}
	return toFormOut(f), nil
}

func (h *host) moveForm(ctx context.Context, in moveFormIn) (okOut, error) {
	// Not projectErr: an unknown form is as likely as an unknown project,
	// and the store's refusal names which.
	return okWith("moved", h.ops.MoveForm(ctx, actorFrom(ctx), in.ProjectID, in.Name, in.After))
}

func (h *host) approveForm(ctx context.Context, in approveFormIn) (okOut, error) {
	return okWith("approved; new submissions keep only the expected fields and each writes a $form_submit event about a minute after it arrives", h.ops.ApproveForm(ctx, actorFrom(ctx), in.ProjectID, in.Name, in.ExpectedFields))
}

func (h *host) updateForm(ctx context.Context, in updateFormIn) (okOut, error) {
	spec := manage.FormSpec{Purpose: in.Purpose, ReturnURL: in.ReturnURL, ExpectedFields: in.ExpectedFields, AddFields: in.AddFields, Notify: in.Notify}
	if in.ClosesAt.set {
		spec.ClosesAt = &in.ClosesAt.at
	}
	return okWith("updated", h.ops.UpdateForm(ctx, actorFrom(ctx), in.ProjectID, in.Name, spec))
}

func (h *host) archiveForm(ctx context.Context, in formIn) (okOut, error) {
	return okWith("archived; submissions refused and hidden, reversible with restore_form, purged after RETENTION_ARCHIVED_DAYS", h.ops.ArchiveForm(ctx, actorFrom(ctx), in.ProjectID, in.Name))
}

func (h *host) restoreForm(ctx context.Context, in formIn) (okOut, error) {
	return okWith("restored", h.ops.RestoreForm(ctx, actorFrom(ctx), in.ProjectID, in.Name))
}

// subsErr words a submissions-table failure as the caller's to fix where
// it is: a column the table does not have, a slow query.
func (h *host) subsErr(err error) error {
	switch {
	case errors.Is(err, readsql.ErrTimeout):
		return invalidf("the submissions query exceeded %s; add a filter", h.subs.Timeout())
	case errors.Is(err, readsql.ErrRefused):
		return invalidf("%s", strings.TrimPrefix(err.Error(), readsql.ErrRefused.Error()+": "))
	}
	return err
}

// parseView reads a view argument and the archived alias of view archived:
// "" and false is the inbox, and both given must agree.
func parseView(view string, archived bool) (store.SubmissionView, error) {
	v, err := store.ParseSubmissionView(view)
	if err != nil {
		return "", err
	}
	if archived && view != "" && v != store.ViewArchived {
		return "", invalidf("archived: true is view archived, but view is %q; give one of them", view)
	}
	if archived {
		return store.ViewArchived, nil
	}
	return v, nil
}

// formTable is an active form's submissions table, one view of it, run by
// page.
type formTable struct {
	h    *host
	form store.Form
	view store.SubmissionView
}

// submissionsTable reads the form once and builds its query.
func (h *host) submissionsTable(ctx context.Context, projectID int64, name string, view store.SubmissionView) (formTable, error) {
	f, err := h.ops.ActiveForm(ctx, projectID, name)
	if err != nil {
		return formTable{}, err
	}
	return formTable{h: h, form: f, view: view}, nil
}

// page runs one page of the table; its first column is the id.
func (t formTable) page(ctx context.Context, pg readsql.Page) (readsql.PageResult, error) {
	res, err := manage.QuerySubmissions(ctx, t.h.subs, t.form, t.view, pg)
	if err != nil {
		return readsql.PageResult{}, t.h.subsErr(err)
	}
	return res, nil
}

// ids returns the ids of every row pg's filters match, newest first
// unless pg sorts (manage.AllSubmissions).
func (t formTable) ids(ctx context.Context, pg readsql.Page) ([]string, error) {
	ids, _, _, err := manage.AllSubmissions(ctx, t.h.subs, t.form, t.view, pg)
	if err != nil {
		return nil, t.h.subsErr(err)
	}
	return ids, nil
}

func (h *host) listSubmissions(ctx context.Context, in listSubmissionsIn) (submissionsOut, error) {
	pg, echo, err := reporting.ParsePage(in.Filters, in.Sort, in.Distinct, in.Offset, in.Limit, h.subs.MaxRows())
	if err != nil {
		return submissionsOut{}, err
	}
	view, err := parseView(in.View, in.Archived)
	if err != nil {
		return submissionsOut{}, err
	}
	t, err := h.submissionsTable(ctx, in.ProjectID, in.Name, view)
	if err != nil {
		return submissionsOut{}, err
	}
	res, err := t.page(ctx, pg)
	if err != nil {
		return submissionsOut{}, err
	}
	out := submissionsOut{Columns: res.Columns, Rows: [][]string{}, Matched: res.Matched, Total: res.Total,
		Offset: echo.Offset, Limit: echo.Limit}
	if pg.Distinct != "" {
		out.Rows = append(out.Rows, res.Rows...)
		return out, nil
	}
	out.Columns, out.IDs = res.Columns[1:], []string{}
	for _, r := range res.Rows {
		out.IDs = append(out.IDs, r[0])
		out.Rows = append(out.Rows, r[1:])
	}
	states, err := manage.SpamStates(ctx, h.subs, t.form, out.IDs)
	if err != nil {
		return submissionsOut{}, h.subsErr(err)
	}
	for id, s := range states {
		if out.Spam == nil {
			out.Spam = map[string]spamOut{}
		}
		out.Spam[id] = *toSpamOut(s)
	}
	return out, nil
}

func (h *host) getSubmission(ctx context.Context, in submissionIn) (submissionOut, error) {
	s, err := h.ops.GetSubmission(ctx, in.ProjectID, in.Name, in.ID)
	if err != nil {
		return submissionOut{}, err
	}
	return toSubmissionOut(s), nil
}

func (h *host) findSubmissions(ctx context.Context, in findSubmissionsIn) (findSubmissionsOut, error) {
	subs, next, err := h.ops.FindSubmissions(ctx, in.ProjectID, in.Search, in.Limit, in.Cursor)
	if err != nil {
		return findSubmissionsOut{}, err
	}
	out := findSubmissionsOut{Submissions: []foundSubmission{}, NextCursor: next}
	for _, s := range subs {
		out.Submissions = append(out.Submissions, foundSubmission{toSubmissionOut(s), s.FormArchived || s.ArchivedAt != nil})
	}
	return out, nil
}

// selectSubmissions resolves exactly one selector to ids, and names its
// kind for the audit ("ids", "search", "filters: <form>"), never the
// search text or filter values: they are usually the erased person's
// email. Filters are those of a form's table in the view the selector
// names (in.View, else def): every row they match, paged through, so the
// action reaches exactly what the table showed. ids and search ignore the
// view.
func (h *host) selectSubmissions(ctx context.Context, in submissionsSelectorIn, def store.SubmissionView) ([]string, string, error) {
	given := 0
	for _, g := range []bool{len(in.IDs) > 0, in.Form != "" || in.Filters != "", in.Search != ""} {
		if g {
			given++
		}
	}
	if given != 1 {
		return nil, "", invalidf("give exactly one of ids, form with filters, or search")
	}
	switch {
	case len(in.IDs) > 0:
		return in.IDs, "ids", nil
	case in.Search != "":
		ids, err := h.ops.SubmissionIDsMatching(ctx, in.ProjectID, in.Search)
		return ids, "search", err
	}
	if in.Form == "" || in.Filters == "" {
		return nil, "", invalidf("form and filters go together: the filters of that form's table")
	}
	pg, _, err := reporting.ParsePage(in.Filters, "", "", 0, 0, h.subs.MaxRows())
	if err != nil {
		return nil, "", err
	}
	if len(pg.Filters) == 0 {
		return nil, "", invalidf("filters must hold at least one filter; to set a whole form aside, archive the form")
	}
	view := def
	if in.View != "" {
		var err error
		if view, err = store.ParseSubmissionView(in.View); err != nil {
			return nil, "", err
		}
	}
	t, err := h.submissionsTable(ctx, in.ProjectID, in.Form, view)
	if err != nil {
		return nil, "", err
	}
	ids, err := t.ids(ctx, pg)
	if err != nil {
		return nil, "", err
	}
	return ids, "filters: " + in.Form, nil
}

func (h *host) archiveSubmissions(ctx context.Context, in submissionsSelectorIn) (archiveSubmissionsOut, error) {
	ids, selector, err := h.selectSubmissions(ctx, in, store.ViewInbox)
	if err != nil {
		return archiveSubmissionsOut{}, err
	}
	n, err := h.ops.ArchiveSubmissions(ctx, actorFrom(ctx), in.ProjectID, ids, selector)
	if err != nil {
		return archiveSubmissionsOut{}, err
	}
	return archiveSubmissionsOut{Archived: n}, nil
}

func (h *host) restoreSubmissions(ctx context.Context, in submissionsSelectorIn) (restoreSubmissionsOut, error) {
	ids, selector, err := h.selectSubmissions(ctx, in, store.ViewArchived)
	if err != nil {
		return restoreSubmissionsOut{}, err
	}
	n, err := h.ops.RestoreSubmissions(ctx, actorFrom(ctx), in.ProjectID, ids, selector)
	if err != nil {
		return restoreSubmissionsOut{}, err
	}
	return restoreSubmissionsOut{Restored: n}, nil
}

func (h *host) markSpam(ctx context.Context, in submissionsSelectorIn) (markSpamOut, error) {
	ids, selector, err := h.selectSubmissions(ctx, in, store.ViewInbox)
	if err != nil {
		return markSpamOut{}, err
	}
	n, err := h.ops.MarkSpam(ctx, actorFrom(ctx), in.ProjectID, ids, selector)
	if err != nil {
		return markSpamOut{}, err
	}
	return markSpamOut{Marked: n}, nil
}

func (h *host) markNotSpam(ctx context.Context, in submissionsSelectorIn) (markNotSpamOut, error) {
	ids, selector, err := h.selectSubmissions(ctx, in, store.ViewSpam)
	if err != nil {
		return markNotSpamOut{}, err
	}
	n, err := h.ops.MarkNotSpam(ctx, actorFrom(ctx), in.ProjectID, ids, selector)
	if err != nil {
		return markNotSpamOut{}, err
	}
	return markNotSpamOut{Unmarked: n}, nil
}

func (h *host) exportSubmissions(ctx context.Context, in exportSubmissionsIn) (csvFile, error) {
	pg, _, err := reporting.ParsePage(in.Filters, in.Sort, "", 0, 0, h.subs.MaxRows())
	if err != nil {
		return csvFile{}, err
	}
	view, err := parseView(in.View, in.Archived)
	if err != nil {
		return csvFile{}, err
	}
	// subsErr leaves ActiveForm's refusals as they are: none is readsql's.
	header, rows, err := h.ops.ExportSubmissions(ctx, h.subs, in.ProjectID, in.Name, view, pg)
	if err != nil {
		return csvFile{}, h.subsErr(err)
	}
	return csvFile{Name: in.Name + "-submissions.csv", Header: header, Rows: rows}, nil
}

func (h *host) registerForms(r *registrar) {
	const p = "/api/projects/{project_id}"
	const f = p + "/forms/{name}"

	expose(r, spec{Name: "list_forms", Annotations: ro, Method: "GET", Path: p + "/forms",
		Description: "A project's forms, in the project's order (move_form changes it; a new form comes last; archived: true lists the archived ones instead): name, status (draft or approved), purpose, return_url, fields (every field name sent), expected_fields (what an approved form keeps), draft_until, approved_at, closes_at, submissions (count of active ones), last_submitted_at, new_submissions (active, received after seen_at), archived_submissions (count, purged RETENTION_ARCHIVED_DAYS after archiving), spam_submissions (count in the spam view, purged RETENTION_SPAM_DAYS after being marked), seen_at (how far the console has read the form; reading over MCP never moves it), notify_submissions (whether each submission raises a notification), archived; and action_base, INGEST_URL + /ingest/forms (empty when INGEST_URL is not configured), so a plain HTML form's action is <action_base>/<name>?key=<key>. A form is created approved with create_form, or as a draft by its first submission to POST /ingest/forms/{name}; a draft keeps every field for RETENTION_FORMS_DRAFT_DAYS, then is archived unless approved, and its submissions never count as conversions. Approve one with approve_form."},
		h.listForms)
	expose(r, spec{Name: "create_form", Annotations: write, Method: "POST", Path: p + "/forms", Status: http.StatusCreated,
		Description: "Create a form before anything is sent to it, already approved: name (1 to 64 of a-z, 0-9, _ and -; the page posts to /ingest/forms/<name>), purpose (may be empty), expected_fields (one or more: the fields its submissions keep, and its fields), return_url (optional; as update_form's). From its first submission on, each writes a $form_submit conversion and notify_submissions is on, as on an approved draft. It comes last in list_forms. A name the project already has, archived forms included, is refused (conflict). Returns the form as list_forms shows it."},
		h.createForm)
	expose(r, spec{Name: "move_form", Annotations: idem, Method: "POST", Path: f + "/move",
		Description: "Put a live form right after another live form of the project (after: its name; empty first) in the order list_forms and the console show. An unknown form is refused (not found), an archived one (either) is invalid: restore it first. An archived form keeps its place, and a restore brings it back there."},
		h.moveForm)
	expose(r, spec{Name: "approve_form", Annotations: write, Method: "POST", Path: f + "/approve",
		Description: "Approve a draft form with expected_fields (one or more, from list_forms' fields): from now on its submissions keep only those fields, and each writes a $form_submit product event (attribute form = the name), its conversion, about a minute after it arrives. Submissions taken while it was a draft never count as conversions. Approving an approved form is refused (conflict; change its fields with update_form), and approval does not reopen a closed form."},
		h.approveForm)
	expose(r, spec{Name: "update_form", Annotations: write, Method: "PATCH", Path: f,
		Description: "Change a form: purpose; return_url (where a plain HTML form sends the visitor back without $redirect: an absolute http(s) URL whose origin is in the project's allowed_origins; empty clears it); closes_at (RFC 3339; submissions from then on are refused; null reopens); on an approved form, expected_fields (never empty); add_fields, field names to add before any submission sends them (a field the page added later): they join fields, and an approved form keeps them from now on; and notify_submissions, true or false: whether each submission to the approved, active form raises a form_submission notification (in the inbox and on NOTIFY_URL; never the field values; submissions within 15 minutes of one fold into a single follow-up). Approving a draft (approve_form) turns it on, whatever value the draft had. A field that arrives on its own already joins fields, not kept until it is in expected_fields. Fields you omit are kept. expected_fields on a draft is refused: approve it instead."},
		h.updateForm)
	expose(r, spec{Name: "archive_form", Annotations: idem, Method: "POST", Path: f + "/archive",
		Description: "Archive a form: it refuses submissions, and it and its submissions leave every list, table and export (find_submissions still finds them, marked archived, for an erasure request). Reversible with restore_form; purged with its submissions RETENTION_ARCHIVED_DAYS (default 30) after archiving unless restored; their $form_submit conversions stay in the event files."},
		h.archiveForm)
	expose(r, spec{Name: "restore_form", Annotations: idem, Method: "POST", Path: f + "/restore",
		Description: "Restore an archived form with its submissions. A restored draft accepts submissions for another RETENTION_FORMS_DRAFT_DAYS."},
		h.restoreForm)
	restOnly(r, spec{Name: "mark_form_seen", Method: "POST", Path: f + "/seen",
		Description: "The console has read this form's submissions up to until (RFC 3339; the form's last_submitted_at as the page loaded it). seen_at only moves forward. Console state: not audited, not an MCP tool."},
		h.markFormSeen)
	expose(r, spec{Name: "list_submissions", Annotations: ro, Method: "GET", Path: f + "/submissions",
		Description: "One active form's submissions as a table: the inbox (default), the archived ones (view archived, or archived: true, its alias; the two disagreeing is refused) or the spam (view spam). A submission is in exactly one view. Submissions hold personal data visitors typed. Columns: Received, Archived (the archived view only, when each was archived), then one per field (an approved form's expected fields in order, a draft's every field); a field named Received, Archived or id is shown as \"<name> (field)\". ids are the rows' submission ids, in order, for get_submission, archive_submissions, restore_submissions, mark_spam and mark_not_spam; spam is a map by id of {at, by, score, check} for the rows that have a spam state (marked as spam, or checked by the AI or waiting for it: check pending, done or failed), absent with distinct. Takes widget_data's remote-table arguments (filters, sort, distinct, offset, limit), applied in SQL: matched counts the rows passing the filters, total the table's submissions. Newest first without a sort; every submission regardless of date (filter Received to narrow). A draft's submissions never count as conversions."},
		h.listSubmissions)
	expose(r, spec{Name: "get_submission", Annotations: ro, Method: "GET", Path: f + "/submissions/{id}",
		Description: "One submission of an active form, archived or not: every stored field (also ones the form no longer expects), received_at, archived_at (absent while active), spam ({at, by, score, check}: when it was marked as spam, by ai or user, the AI's probability, and the check state pending, done or failed; absent when it has no spam state), and attribution (where the visit it arrived in came from: the last non-direct visit of the visitor within ATTRIBUTION_DAYS (default 7), or the $referrer/$utm_* it sent; referrer, utm_source, utm_medium, utm_campaign, each left out when empty; {} until the attribution job has run, about a minute after arrival, and when the visit was direct). The page, the visitor and their environment are on its $form_submit event, which has the submission's id (approved forms only). Personal data."},
		h.getSubmission)
	expose(r, spec{Name: "find_submissions", Annotations: ro, Method: "GET", Path: p + "/submissions",
		Description: "Find one person's submissions across every form of a project, archived ones and archived forms' included, for an access or erasure request: each submission with a field value containing search (at least 2 characters; ASCII case-insensitive, so É and é differ), newest first, with its form, fields, attribution, spam (as get_submission), archived_at (when it was archived) and archived (true when it or its form is archived). Pages of limit (default 100, at most 500); pass next_cursor back as cursor. Personal data. archive_submissions with the same search archives exactly these."},
		h.findSubmissions)
	expose(r, spec{Name: "archive_submissions", Annotations: idem, Method: "POST", Path: p + "/submissions/archive",
		Description: "Archive submissions chosen by exactly one of: ids; form with filters (list_submissions' filters, archiving every row that table shows, in view: inbox by default, or archived or spam); or search (as find_submissions, across every form, archived ones included). This is how submissions are removed, an erasure request included: an archived submission leaves its form's table, counts and export, is reversible with restore_submissions, and is purged for good RETENTION_ARCHIVED_DAYS (default 30) after archiving. Its $form_submit conversion stays in the event files: it holds no field, and the conversion counts stay. The audit log records the selector's kind (ids, search, or filters with the form's name) and the number actually archived (0 included), never the search text, the filter values or the submissions' contents. Returns how many were archived."},
		h.archiveSubmissions)
	expose(r, spec{Name: "restore_submissions", Annotations: idem, Method: "POST", Path: p + "/submissions/restore",
		Description: "Restore archived submissions into their form's table, chosen as archive_submissions chooses them (form with filters applies to the form's archived table, or to the view you name), before RETENTION_ARCHIVED_DAYS purges them. Audited as archive_submissions is. Returns how many were restored."},
		h.restoreSubmissions)
	expose(r, spec{Name: "mark_spam", Annotations: idem, Method: "POST", Path: p + "/submissions/spam",
		Description: "Move submissions to the spam view, chosen as archive_submissions chooses them: exactly one of ids; form with filters (list_submissions' filters, on the table of view, inbox unless view says archived or spam); or search (every form, every view). A spam submission leaves the inbox, counts and export, is purged RETENTION_SPAM_DAYS (default 30; 0 keeps spam forever) after being marked, and is reversible with mark_not_spam. An archived submission keeps its archived time. Its event and notices it still owes wait: mark_not_spam releases them. Rows already spam are skipped. Audited submission.spam with the selector's kind and the count marked (0 included), never the search text or filter values. Returns how many were marked."},
		h.markSpam)
	expose(r, spec{Name: "mark_not_spam", Annotations: idem, Method: "POST", Path: p + "/submissions/not-spam",
		Description: "Take submissions out of the spam view and back into the inbox, chosen as mark_spam chooses them (form with filters applies to the spam table unless view says otherwise). Releases the notification and the $form_submit event a held submission still owed. Rows that are not spam are skipped. Audited submission.not_spam with the selector's kind and the count. Returns how many were unmarked."},
		h.markNotSpam)
	restCSV(r, spec{Name: "export_submissions", Method: "GET", Path: f + "/submissions.csv",
		Description: "One active form's submissions table as CSV: list_submissions' columns without ids, with its view (or archived), filters and sort, every matching row."},
		h.exportSubmissions)
}
