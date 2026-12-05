package store

import (
	"context"
	"database/sql/driver"
	"fmt"
	"net/url"
	"time"
)

// Family names the kind of event a row is: a view (views_overview,
// views_breakdown), a product event (product_events, product_attributes),
// a measure (measures) or a check, an availability probe the server writes
// (only the native table checks reads it). Ingest decides it from the event's family, or
// from its name when family is absent; nothing holds a list of families.
type Family string

const (
	FamilyViews    Family = "views"
	FamilyProduct  Family = "product"
	FamilyMeasures Family = "measures"
	FamilyChecks   Family = "checks"
)

// The kinds a measure declares, each with a fixed unit: time in
// milliseconds, size in bytes, number unitless. The unit follows from the
// kind and is never stored.
const (
	MeasureTime   = "time"
	MeasureSize   = "size"
	MeasureNumber = "number"
)

// MeasureKinds lists every kind a measure may declare.
var MeasureKinds = []string{MeasureTime, MeasureSize, MeasureNumber}

// ReservedMetrics are the Web Vitals names, each with the one kind it may
// be sent as. Their thresholds live only in the system dashboard's SQL.
var ReservedMetrics = map[string]string{
	"$lcp":  MeasureTime,
	"$inp":  MeasureTime,
	"$cls":  MeasureNumber,
	"$fcp":  MeasureTime,
	"$ttfb": MeasureTime,
}

// Event is one row of the event files: a view ($page_view,
// $screen_view), a product event or a measure, told apart by Family.
// Kind is the client-declared surface ("web", "app", "cli", …); empty on a
// product event that declared none. ActorKind records how the actor was
// identified and is what retention cohorts on.
//
// Platform is the surface the product is used through (web, ios, electron,
// …); OS is the operating system it runs on. They coincide for a native
// app and diverge everywhere else. OSName is the free-form name the client
// reported, kept beside an OS of other so the bucket stays investigable.
// Attributes holds the custom (non-$) keys, for every family alike.
//
// Value, Measure and SampleRate belong to a measure: Value is nil on every
// other family (stored as NULL), Measure is one of MeasureKinds, and
// SampleRate is the share of occurrences the client sent, in (0, 1]; 0
// means unset and is stored as 1.
type Event struct {
	ID                                             string
	ProjectID                                      int64
	Family                                         Family
	EventName                                      string
	TS, ReceivedAt                                 time.Time
	Kind                                           string
	ActorID, ActorKind, UserID, GroupID, SessionID string
	// InstallID is the client's $install_id, also when a $user_id outranks
	// it as the actor; UserName and GroupName name UserID and GroupID, each
	// kept only beside its id (raw-first D17, D18).
	InstallID, UserName, GroupName       string
	Host, Path, ReferrerSource           string
	UTMSource, UTMMedium, UTMCampaign    string
	Platform, OS, OSVersion, OSName      string
	Browser, BrowserVersion              string
	AppVersion, AppLocale, BrowserLocale string
	Device, DeviceModel                  string
	DisplayWidth, DisplayHeight          int
	Country                              string
	Consent                              Consent
	Attributes                           map[string]string
	Value                                *float64
	Measure                              string
	SampleRate                           float64
}

// Consent is the client's answer, when it sent the row, to "may anything
// be kept on this device" ($consent). The zero value is ConsentUnknown,
// so a row built without it never claims an answer nobody recorded.
type Consent int8

const (
	ConsentUnknown Consent = iota // stored as NULL
	ConsentGiven                  // stored as 1
	ConsentNone                   // stored as 0
)

// Value implements driver.Valuer: unknown is NULL, the answers 1 and 0.
func (c Consent) Value() (driver.Value, error) {
	switch c {
	case ConsentGiven:
		return int64(1), nil
	case ConsentNone:
		return int64(0), nil
	}
	return nil, nil
}

// The usage_history keys the daily pass writes. A new stat is a new
// constant here, measured in internal/store/sqlite/usage_history.go, never
// a migration.
const (
	// Server-wide (project 0), on the day measured: the database file's
	// size, page_count × page_size.
	StatDatabaseBytes = "database_bytes"
	// Per project, on the day measured: the bytes of its event files
	// (archive.Sizes), written by the pass of the process that keeps them.
	StatFileBytes = "file_bytes"
)

// Actor kinds: how an actor id was derived. Only user and install actors
// are stable enough to cohort; a connection hash rotates with the salt.
const (
	ActorUser       = "user"
	ActorInstall    = "install"
	ActorConnection = "connection"
)

// RegistryProject represents a project configuration from the registry.
type RegistryProject struct {
	ID             int64 // 0 on create; assigned by the store
	Name           string
	AllowedOrigins string // JSON array, "[]" if none
	Archived       bool
	ArchivedAt     string // RFC 3339 UTC, "" = live
	SortKey        string // its place in the order (migration 034)
	// SpamFilter (migration 053): loaded always non-nil. On a write, nil
	// keeps the stored value (a new project gets the default, on) and a
	// value sets it.
	SpamFilter *bool
	// MonitorOrigins, on UpdateProject only, is nil when the origins did not
	// change, else the origins a monitor may now use (none: empty, not nil).
	// A monitor on any other is deleted in the same transaction (audited
	// monitor.remove, "origin removed: <origin>"), and with it a domain reading no
	// monitor left uses. Never read back.
	MonitorOrigins []string
}

// EventRule is one event rule (rules with kind 'event', migration 040): a rename (To set)
// or a block of one event name in one project and family.
type EventRule struct {
	ProjectID int64
	Family    Family // FamilyProduct or FamilyMeasures
	Name      string
	Action    string // EventRuleRename or EventRuleBlock
	To        string // the new name; "" for a block
	CreatedAt string // RFC 3339 UTC
}

const (
	EventRuleRename = "rename"
	EventRuleBlock  = "block"
)

// AttributeRule is an attribute rule (rules.kind = 'attribute', family
// 'event'): a rename of Key to To, or a block of Key (To "").
type AttributeRule struct {
	ProjectID int64
	Key       string
	Action    string // EventRuleRename or EventRuleBlock: the same two actions
	To        string
	CreatedAt string // RFC 3339 UTC
}

// AttributeRuleSet is one project's attribute rules as the write path
// applies them: Renamed maps a key to its target, Blocked holds the
// blocked keys. The zero value maps nothing.
type AttributeRuleSet struct {
	Renamed map[string]string
	Blocked map[string]bool
}

// Empty reports whether the set maps nothing, the fast path.
func (r AttributeRuleSet) Empty() bool { return len(r.Renamed) == 0 && len(r.Blocked) == 0 }

// ProjectSortKey is one project's place in the order (migration 034).
type ProjectSortKey struct {
	ID      int64
	SortKey string
}

// RegistryKey represents an API key in the registry.
type RegistryKey struct {
	Key       string
	ProjectID int64
	Label     string
	Disabled  bool
}

// AuditEntry represents a single audit log entry.
type AuditEntry struct {
	Actor, Action, Subject, Detail string
}

// Store defines the interface for analytics data storage.
type Store interface {
	Migrate(ctx context.Context) error
	// Event rules (migration 039): LoadEventRules reads them all; the
	// three mutations are audited from a in the same transaction.
	LoadEventRules(ctx context.Context) ([]EventRule, error)
	RenameEvent(ctx context.Context, projectID int64, family Family, from, to string, a AuditEntry) error
	BlockEvent(ctx context.Context, projectID int64, family Family, name string, a AuditEntry) error
	RemoveEventRule(ctx context.Context, projectID int64, family Family, name string, a AuditEntry) error
	// Attribute rules: the same two actions on custom attribute keys,
	// audited the same way.
	LoadAttributeRules(ctx context.Context) ([]AttributeRule, error)
	RenameAttribute(ctx context.Context, projectID int64, from, to string, a AuditEntry) error
	BlockAttribute(ctx context.Context, projectID int64, key string, a AuditEntry) error
	RemoveAttributeRule(ctx context.Context, projectID int64, key string, a AuditEntry) error
	IncrementalVacuum(ctx context.Context) error
	// RecordUsageHistory writes now's UTC day of usage_history, replacing
	// that day's rows and keeping earlier days as history: the database's
	// size, and each project's file bytes when fileBytes is non-nil (a
	// process with no event files passes nil and leaves them alone).
	RecordUsageHistory(ctx context.Context, now time.Time, fileBytes map[int64]int64) error
	GetMeta(ctx context.Context, key string) (string, error) // "" if absent
	SetMeta(ctx context.Context, key, value string) error
	LoadRegistry(ctx context.Context) ([]RegistryProject, []RegistryKey, error)
	ConfigVersion(ctx context.Context) (int64, error)
	// CreateProject and CreateProjectWithKey return the id SQLite assigned.
	// The store fills the audit subjects itself (the id, and id/label),
	// because the caller cannot know the id before the insert.
	CreateProject(ctx context.Context, p RegistryProject, a AuditEntry) (int64, error)
	CreateProjectWithKey(ctx context.Context, p RegistryProject, k RegistryKey, projectAudit, keyAudit AuditEntry) (int64, error)
	UpdateProject(ctx context.Context, p RegistryProject, a AuditEntry) error // p.ID selects the row
	SetProjectArchived(ctx context.Context, id int64, archived bool, a AuditEntry) error
	// SetProjectSortKeys writes each project's sort key in one
	// transaction. An unknown id is ErrNotFound and changes nothing.
	SetProjectSortKeys(ctx context.Context, keys []ProjectSortKey, a AuditEntry) error
	InsertIngestKey(ctx context.Context, k RegistryKey, a AuditEntry) error
	SetIngestKeyDisabled(ctx context.Context, projectID int64, label string, disabled bool, a AuditEntry) error
	DeleteProjectData(ctx context.Context, id int64, a AuditEntry) error

	// Reporting rows (migration 021): components, dashboards and widgets.
	ListComponents(ctx context.Context) ([]Component, error)
	ListDashboards(ctx context.Context) ([]Dashboard, error)
	GetDashboard(ctx context.Context, id int64) (Dashboard, error)
	ListWidgets(ctx context.Context, dashboardID int64) ([]Widget, error)
	GetWidget(ctx context.Context, id int64) (Widget, error)
	InsertDashboard(ctx context.Context, d Dashboard, ws []Widget, a AuditEntry) (int64, error)
	// UpdateDashboard writes d's title, sort_key, group_id, sidebar and
	// selectors (an empty Selectors is written as "[]"): a row read from the
	// store keeps its sidebar and selectors.
	UpdateDashboard(ctx context.Context, d Dashboard, a AuditEntry) error
	SetDashboardView(ctx context.Context, d Dashboard) error
	// MoveDashboards rewrites group_id and sort_key of every row in ks in
	// one transaction, with one audit row a (Subject "dashboard/<first
	// id>"). A non-zero rekey first moves the group-name row from
	// rekey.From to rekey.To, in the same transaction.
	MoveDashboards(ctx context.Context, ks []DashboardKey, rekey GroupRekey, a AuditEntry) error
	// SetGroupTitle names group groupID (upsert) and audits it under
	// Subject "group/<groupID>". The caller has validated the title.
	SetGroupTitle(ctx context.Context, groupID int64, title string, a AuditEntry) error
	// InsertDashboardGroup inserts dashboards as one new group, in one
	// transaction: the first gets group_id = its own id, the rest that
	// id. ws[i] are dashboards[i]'s widgets. Returns the new ids in
	// order.
	InsertDashboardGroup(ctx context.Context, ds []Dashboard, ws [][]Widget, a AuditEntry) ([]int64, error)
	// SetDashboardsArchived archives (only rows currently live) or
	// restores (only rows currently archived, a user row back in the
	// sidebar) ids in one transaction,
	// one audit row per id. Unknown ids are ErrNotFound and nothing is
	// written.
	SetDashboardsArchived(ctx context.Context, ids []int64, archived bool, a AuditEntry) error
	InsertWidget(ctx context.Context, w Widget, a AuditEntry) (int64, error)
	// UpdateWidget writes only the columns cols names (and updated_at), so
	// an update never puts back a column another writer changed since w
	// was read. An empty selection is ErrInvalid, a name or sort key
	// taken on the dashboard ErrConflict, an unknown id ErrNotFound.
	UpdateWidget(ctx context.Context, w Widget, cols WidgetColumns, a AuditEntry) error
	SetWidgetArchived(ctx context.Context, id int64, archived bool, a AuditEntry) error
	// Project tabs and dashboard placement (migration 032).
	// ListProjectTabs is ErrNotFound for an unknown project.
	// SetDashboardsSidebar writes one audit row per id; unknown ids are
	// ErrNotFound and nothing is written.
	ListProjectTabs(ctx context.Context, projectID int64) ([]ProjectTabRow, error)
	InsertProjectTab(ctx context.Context, r ProjectTabRow, a AuditEntry) error
	DeleteProjectTab(ctx context.Context, projectID, dashboardID int64, a AuditEntry) error
	MoveProjectTab(ctx context.Context, r ProjectTabRow, a AuditEntry) error
	SetDashboardsSidebar(ctx context.Context, ids []int64, sidebar bool, a AuditEntry) error
	// InsertWidgetShare writes a share, copying the project's name, and
	// audits it under Subject "widget_share/<id>". An unknown project is
	// ErrNotFound and nothing is written.
	InsertWidgetShare(ctx context.Context, n NewWidgetShare, a AuditEntry) (WidgetShare, error)
	GetWidgetShare(ctx context.Context, id string) (WidgetShare, error)
	// WidgetShareImage is the 1x (or, with twoX, the 2x) PNG. Unknown id
	// is ErrNotFound.
	WidgetShareImage(ctx context.Context, id string, twoX bool) ([]byte, error)
	// ListWidgetShares: live shares newest created first, archived ones
	// most recently archived first. An unknown State is ErrInvalid.
	ListWidgetShares(ctx context.Context, f WidgetShareFilter) ([]WidgetShare, error)
	// SetWidgetShareArchiveAt changes when a live share archives ("" =
	// project lifetime). An archived or already due share (archive_at at
	// or before now) is ErrConflict.
	SetWidgetShareArchiveAt(ctx context.Context, id, archiveAt, now string, a AuditEntry) (WidgetShare, error)
	// SetWidgetShareArchived archives (idempotent, no audit row when
	// already archived) or restores a share; a restore also sets
	// archive_at to archiveAt ("" = project lifetime).
	SetWidgetShareArchived(ctx context.Context, id string, archived bool, archiveAt string, a AuditEntry) (WidgetShare, error)
	// ArchiveDueWidgetShares archives every share whose archive_at is at
	// or before now, one widget_share.archive audit row each (actor
	// "retention"), and returns how many.
	ArchiveDueWidgetShares(ctx context.Context, now time.Time) (int, error)
	// WriteSubmission records a form submission, creating the form as a
	// draft on its first one, and on an approved form writes n.Event in
	// the same transaction. It returns the form as it stands after the
	// write and whether a row was inserted (false for an id already
	// stored: nothing changes, no second event). A form that is archived,
	// a draft past draft_until or past closes_at at the submission's
	// ReceivedAt refuses with ErrFormClosed, returned beside the form as
	// it stands, and writes nothing. With n.Hold the submission waits for
	// a spam check (spam_check 'pending') and notifies nothing: what it
	// owes (held_notice) is delivered when a verdict or a person clears
	// it. An unheld write announces a draft no earlier write announced.
	WriteSubmission(ctx context.Context, n NewSubmission) (Form, bool, error)
	// ListForms lists a project's active forms (archived false) or its
	// archived ones (true) by sort key (see MoveForm), each
	// with its submission count.
	ListForms(ctx context.Context, projectID int64, archived bool) ([]Form, error)
	// CreateForm writes f (its ProjectID, Name, Status, Purpose,
	// ReturnURL, Fields, ExpectedFields, CreatedAt, ApprovedAt) as a new
	// form, last in the project's order, and returns it as stored.
	// ErrConflict when the project has a form of that name, archived or
	// not.
	CreateForm(ctx context.Context, f Form, a AuditEntry) (Form, error)
	// MoveForm places a live form right after the live form after, or
	// first when after is "", with one new sort key between its
	// neighbours (archived forms keep theirs, and their place). Moving a
	// form after itself changes nothing and writes no audit row.
	// ErrNotFound for an unknown form or after, ErrInvalid when either is
	// archived.
	MoveForm(ctx context.Context, projectID int64, name, after string, a AuditEntry) error
	// GetForm reads one form (Submissions is not filled); ErrNotFound for
	// an unknown (project, name).
	GetForm(ctx context.Context, projectID int64, name string) (Form, error)
	// MarkFormSeen moves a form's seen_at forward to until (never back);
	// ErrNotFound for an unknown form. Not audited.
	MarkFormSeen(ctx context.Context, projectID int64, name string, until time.Time) error
	// ApproveForm turns a draft into an approved form keeping expected,
	// stamped now, with notify on, and clears draft_until. ErrConflict when it is already
	// approved, ErrNotFound when unknown.
	ApproveForm(ctx context.Context, projectID int64, name string, expected []string, now time.Time, a AuditEntry) error
	// UpdateForm writes f's Purpose, ReturnURL and ClosesAt exactly as
	// given (merging is the caller's), notify when non-nil and
	// ExpectedFields when non-nil (nil keeps the stored value, so an
	// approval between the caller's read and this write stands; f.Notify is
	// ignored); ErrNotFound when the row is absent.
	// add are field names recorded as if a submission had sent them; on an
	// approved form each one not yet kept is appended to the expected
	// fields, after ExpectedFields is written. Expected names always join
	// Fields, here and in ApproveForm.
	UpdateForm(ctx context.Context, f Form, notify *bool, add []string, a AuditEntry) error
	// SetFormArchived archives or restores a form. Archiving an archived
	// form and restoring an active one change nothing and write no audit
	// row. Either keeps the form's sort key. Restoring a draft sets
	// draft_until to draftUntil; an approved form ignores it.
	SetFormArchived(ctx context.Context, projectID int64, name string, archived bool, draftUntil time.Time, a AuditEntry) error
	// ExpireDrafts archives every active draft whose draft_until is at or
	// before now, one audit row each (actor "retention", action
	// "form.expire", subject "form/<project_id>/<name>"), and returns how
	// many. A draft never announced (all its submissions held) expires
	// without a form_draft_discarded notification.
	ExpireDrafts(ctx context.Context, now time.Time) (int, error)
	// Availability monitors (migration 044), one per project and origin.
	// ListMonitors reads a project's rows by origin. SetMonitor upserts one's
	// settings, audited, merging the fields given (not nil) over the row in the same
	// transaction, writing and auditing nothing when none changes, with the audit
	// detail ("origin=... enabled=false contains") built there from what changed,
	// and clears its certificate's check time when it goes
	// from disabled to enabled. It refuses with ErrInvalid, in the write, an origin
	// that eligible (given the project's allowed origins as they stand) does not
	// keep, unless it only turns off a monitor that has a row; turning one off
	// ends a pending manual check as one that did not run. ListEnabledMonitors lists the enabled monitors
	// of live projects by project id and origin. SetMonitorCert stores a
	// reading, SetMonitorCertError only why a certificate could not be read,
	// SetMonitorRedirects the hop count of the last check that got an answer, written only when it differs,
	// SetMonitorLast the result of any availability check.
	// All four are unaudited and do nothing when the monitor is gone.
	ListMonitors(ctx context.Context, projectID int64) ([]Monitor, error)
	SetMonitor(ctx context.Context, projectID int64, origin string, s MonitorSettings, eligible func(allowedOrigins []string) []string, a AuditEntry) (Monitor, error)
	ListEnabledMonitors(ctx context.Context) ([]Monitor, error)
	SetMonitorCert(ctx context.Context, projectID int64, origin string, c CertState) error
	SetMonitorCertError(ctx context.Context, projectID int64, origin, msg string) error
	SetMonitorRedirects(ctx context.Context, projectID int64, origin string, n int) error
	SetMonitorLast(ctx context.Context, projectID int64, origin string, r MonitorResult) error
	// ListMonitorDomains reads a project's domain readings by domain, which its
	// monitors on one main domain share. SetMonitorDomain stores one, unaudited,
	// unless no monitor of the project has an origin on that domain any more.
	ListMonitorDomains(ctx context.Context, projectID int64) ([]MonitorDomain, error)
	SetMonitorDomain(ctx context.Context, projectID int64, domain string, d DomainState) error
	// RequestMonitorCheck records a manual check of one monitor for the runner
	// to serve, audited: ErrNotFound for an unknown project, ErrInvalid for a
	// monitor not enabled, ErrBusy while one is pending or when the last request is less than cooldown before at. It clears the finish time. FinishMonitorCheck
	// ends it unless the monitor is gone or its request is no longer the one at requestedAt; not audited.
	RequestMonitorCheck(ctx context.Context, projectID int64, origin, at string, cooldown time.Duration, a AuditEntry) error
	FinishMonitorCheck(ctx context.Context, projectID int64, origin, requestedAt, finishedAt string) error
	// Alerts (migration 052), every mutation audited in its transaction.
	// CreateAlert refuses a taken live name and a project already holding max
	// live alerts with ErrConflict, an unknown project with ErrNotFound; the new
	// alert asks for a check at now. UpdateAlert changes the alert's name,
	// definition, pause or snooze: a change to the last three resets what the
	// evaluations left and bumps the revision; an edit that changes nothing
	// writes nothing; an archived alert is ErrInvalid. SetAlertArchived
	// archives or restores (a restore refuses like CreateAlert). Neither leaves
	// a check request that nothing would serve. RequestAlertCheck asks for a
	// check at now: false, and nothing written, while one is pending; ErrInvalid
	// for an alert the runner would not evaluate.
	CreateAlert(ctx context.Context, a Alert, max int, now time.Time, au AuditEntry) (Alert, error)
	GetAlert(ctx context.Context, projectID, id int64) (Alert, error)
	ListAlerts(ctx context.Context, projectID int64, archived bool) ([]Alert, error)
	UpdateAlert(ctx context.Context, projectID, id int64, e AlertEdit, now time.Time, au AuditEntry) (Alert, error)
	SetAlertArchived(ctx context.Context, projectID, id int64, archived bool, max int, now time.Time, au AuditEntry) (Alert, error)
	RequestAlertCheck(ctx context.Context, projectID, id int64, now time.Time, au AuditEntry) (Alert, bool, error)
	// RecordAlertEvaluation stores r.Eval in the alert's history and writes
	// its outcome to the row, in one transaction, only while the alert is
	// live at r.Revision in a live project; otherwise it writes nothing and
	// reports false. ListAlertEvaluations lists newest first, the ones with
	// an id below before when it is > 0. RecentAlertEvaluations maps each
	// alert to its n newest (none: absent). ListEvaluableAlerts lists the
	// live alerts of live projects, paused and snoozed included;
	// ListCheckPendingAlerts those of them whose check is pending
	// (Alert.CheckPending). PruneAlertEvaluations deletes
	// the evaluations made before the given time and counts them.
	RecordAlertEvaluation(ctx context.Context, r AlertResult) (bool, error)
	ListAlertEvaluations(ctx context.Context, alertID int64, limit int, before int64) ([]AlertEvaluation, error)
	RecentAlertEvaluations(ctx context.Context, ids []int64, n int) (map[int64][]AlertEvaluation, error)
	ListEvaluableAlerts(ctx context.Context) ([]Alert, error)
	ListCheckPendingAlerts(ctx context.Context) ([]Alert, error)
	PruneAlertEvaluations(ctx context.Context, before time.Time) (int, error)
	// SetSubmissionsArchived archives (archived true) or restores the
	// project's submissions with these ids and returns how many changed:
	// ids that match nothing, an archived one being archived and an active
	// one being restored are skipped. An archived submission leaves its
	// form's table and counts and is purged RETENTION_ARCHIVED_DAYS after
	// archiving (PurgeArchived); its $form_submit event stays in the event
	// files. The audit row's detail is a.Detail (how the ids were chosen)
	// followed by " (<n> archived)" or " (<n> restored)", written even
	// when n is 0.
	//
	// Archiving a row in the spam view takes it out of it: it moves to
	// archived, its held $form_submit event is discarded and its held
	// notices cleared; archiving any row drops the notices it owes.
	// Restoring delivers what a row still owes. Any user action on a row
	// whose spam_check is pending sets it to done.
	SetSubmissionsArchived(ctx context.Context, projectID int64, ids []string, archived bool, a AuditEntry) (int, error)
	// SetSubmissionsSpam marks (spam true) or un-marks the project's
	// submissions with these ids as spam and returns how many changed;
	// ids that match nothing, a spam one being marked and a non-spam one
	// being un-marked are skipped. Marking sets spam_at and spam_by 'user'
	// and keeps archived_at (the purge clock keeps running); un-marking
	// clears spam_at and archived_at (back to the inbox) and delivers the
	// notices the row still owes, stamped now. Both settle a pending
	// check. The audit action is submission.spam or
	// submission.not_spam, the detail a.Detail followed by " (<n> spam)"
	// or " (<n> not spam)", written even when n is 0.
	SetSubmissionsSpam(ctx context.Context, projectID int64, ids []string, spam bool, a AuditEntry) (int, error)
	// PurgeSpam deletes the submissions marked as spam more than days ago,
	// one transaction and one audit row (retention, submission.purge) per
	// project, and returns how many went. days <= 0 purges nothing. A
	// row whose $form_submit event still waits is kept for a later pass.
	PurgeSpam(ctx context.Context, days int) (int, error)
	// FindSubmissions returns, newest first, the project's submissions with
	// a field value containing search, archived ones and archived forms'
	// included, with ArchivedAt and FormArchived (an erasure request must
	// reach them) (case-insensitive;
	// % _ and \ are literal). after is the cursor a previous page returned
	// ("" starts); the cursor returned is the last id of a page that has
	// more after it, "" at the end. limit <= 0 means 100. An empty search
	// is ErrInvalid; an unknown cursor is ErrNotFound.
	FindSubmissions(ctx context.Context, projectID int64, search string, limit int, after string) ([]Submission, string, error)
	// GetSubmission reads one submission of the project's form, every
	// stored field, its attribution and ArchivedAt, archived or not;
	// ErrNotFound when absent or when the form is archived.
	GetSubmission(ctx context.Context, projectID int64, form, id string) (Submission, error)
	// SubmissionIDsMatching returns every id FindSubmissions would, newest
	// first, for archive-by-search.
	SubmissionIDsMatching(ctx context.Context, projectID int64, search string) ([]string, error)
	// PendingSubmissions lists up to limit submissions received at or
	// before `before` and not yet attributed, oldest first, leaving out
	// spam rows and rows whose spam check is pending (before the limit).
	// A row whose stored event does not read is listed with Err set and a
	// zero Event, and counts toward limit; only a failed read is an error.
	PendingSubmissions(ctx context.Context, before time.Time, limit int) ([]PendingSubmission, error)
	// ClaimSpamCheck claims up to limit held submissions, oldest first,
	// for a spam check: those pending, unclaimed and with at least
	// SpamClaimMinLeft to their deadline (SpamCheckDeadline after receipt).
	// A row that does not read is claimed with Err set (it never fails the
	// batch). A claim sets spam_claimed_at to now and is
	// never taken again, so a second claimant never pays for the same row;
	// a claim left by a crash is given up at the deadline.
	ClaimSpamCheck(ctx context.Context, now time.Time, limit int) ([]ClaimedCheck, error)
	// ApplySpamVerdict writes v for c in one transaction, only while c is
	// still pending under the same claim and within the deadline at now
	// (false, and nothing written, otherwise: a person's call, a give-up
	// or a late verdict stands). Spam sets spam_at (now) and spam_by 'ai'
	// and notifies nothing; not spam releases what the row owes. Both
	// record the score and settle the check (done).
	ApplySpamVerdict(ctx context.Context, c ClaimedCheck, v SpamVerdict, now time.Time) (bool, error)
	// GiveUpSpamChecks settles up to limit held submissions whose deadline
	// has passed at now as failed and releases what they owe, in one
	// transaction, and returns how many.
	GiveUpSpamChecks(ctx context.Context, now time.Time, limit int) (int, error)
	// ReleaseUnchecked releases c without a check (spam_check NULL: never
	// subject to one), only while it is pending under the same claim and
	// within the deadline: the project turned its filter off, or AI is
	// unavailable.
	ReleaseUnchecked(ctx context.Context, c ClaimedCheck, now time.Time) error
	// ProjectSpamFilter reads a live project's spam_filter from the
	// database; ErrNotFound for an unknown or archived project.
	ProjectSpamFilter(ctx context.Context, projectID int64) (bool, error)

	// The cloud AI connection (spec §6.1, ai.go). AIConnection reads the
	// one row, the zero value when AI was never connected.
	AIConnection(ctx context.Context) (AIConnection, error)
	// AddAIAttempt stores a connect attempt and deletes those expired at now.
	AddAIAttempt(ctx context.Context, a AIAttempt, now time.Time) error
	// TakeAIAttempt consumes the attempt named state, only when sub
	// started it and it has not expired at now; false when none is.
	TakeAIAttempt(ctx context.Context, state, sub string, now time.Time) (AIAttempt, bool, error)
	// InstallAIConnection writes c as the connection at generation gen+1,
	// only while the generation is gen (false, nothing written,
	// otherwise), and returns the connection it replaced.
	InstallAIConnection(ctx context.Context, gen int64, c AIConnection) (AIConnection, bool, error)
	// RotateAIRefresh stores a rotated refresh token, and grant as the
	// grant id unless it is empty, only while the connection is at gen,
	// holds a token and is not broken.
	RotateAIRefresh(ctx context.Context, gen int64, refresh, grant string, now time.Time) (bool, error)
	// LeaseAIRedeem takes the lease on redeeming a handoff until until,
	// when nobody holds one at now (making the row, at generation 0 and
	// not connected, when there is none); false when it is held.
	LeaseAIRedeem(ctx context.Context, now, until time.Time) (bool, error)
	// ReleaseAIRedeem gives up the lease taken until until; another
	// holder's is left alone.
	ReleaseAIRedeem(ctx context.Context, until time.Time) error
	// BreakAIConnection marks the connection at gen broken with reason,
	// and on the transition from not broken writes one ai_disconnected
	// notification in the same transaction; true on that transition.
	BreakAIConnection(ctx context.Context, gen int64, reason string, now time.Time) (bool, error)
	// SetAIError records msg as the connection's last error, only at gen
	// and while not broken.
	SetAIError(ctx context.Context, gen int64, msg string) error
	// DisconnectAI bumps the generation, clears the credential and the
	// account, deletes every attempt, and returns the connection it
	// cleared.
	DisconnectAI(ctx context.Context) (AIConnection, error)
	// DeleteExpiredAIAttempts deletes the attempts expired at now.
	DeleteExpiredAIAttempts(ctx context.Context, now time.Time) (int, error)
	// AttributeSubmission stores ev's referrer and UTMs as p's attribution
	// and, when p.WriteEvent, leaves ev in the outbox (UnloggedEvents),
	// all in one write. A submission no longer pending (deleted, or
	// attributed already), marked spam or held for a check changes
	// nothing.
	AttributeSubmission(ctx context.Context, p PendingSubmission, ev Event) error
	// UnloggedEvents lists up to limit events AttributeSubmission wrote
	// and MarkLogged has not cleared yet, oldest first. A row that does
	// not read is listed with Err set and a zero Event.
	UnloggedEvents(ctx context.Context, limit int) ([]UnloggedEvent, error)
	// UnloggedCount is how many events wait in the outbox: the backlog
	// a failed log write reports.
	UnloggedCount(ctx context.Context) (int, error)
	// MarkLogged takes these (ProjectID, ID) events out of the outbox, in
	// one transaction, once they are in the event files.
	MarkLogged(ctx context.Context, keys []UnloggedEvent) error
	// ReportingHash is the hash of the latest reporting_migrations row, ""
	// if none has run yet. SyncReporting makes components and system
	// dashboards (with their widgets) match s in one transaction.
	ReportingHash(ctx context.Context) (string, error)
	SyncReporting(ctx context.Context, s ReportingSync) error
	// AddNotification inserts one notification, pending delivery, with
	// Fields["project"] the project's name when ProjectID != 0 and the
	// caller set none; ErrNotFound for an unknown project.
	AddNotification(ctx context.Context, n NewNotification) (int64, error)
	// ListNotifyStates reads every tracker state. PutNotifyState upserts
	// s and, when n is not nil, inserts n, in one transaction.
	// DeleteNotifyState deletes one; an absent one is not an error.
	ListNotifyStates(ctx context.Context) ([]NotifyState, error)
	PutNotifyState(ctx context.Context, s NotifyState, n *NewNotification) error
	DeleteNotifyState(ctx context.Context, projectID int64, kind, subject string) error
	// ListNotifications lists the active (f.Archived false) or archived
	// notifications f selects, newest (highest id) first.
	// CountActiveNotifications counts the active ones.
	ListNotifications(ctx context.Context, f NotificationFilter) ([]Notification, error)
	CountActiveNotifications(ctx context.Context) (int, error)
	// SetNotificationsArchived archives (stamped at) or restores the
	// notifications with these ids, or with all every active one, and
	// returns how many changed; ids matching nothing or already in the
	// target state are skipped. all with archived false is ErrInvalid.
	SetNotificationsArchived(ctx context.Context, ids []int64, all, archived bool, at time.Time) (int, error)
	// PendingDeliveries lists up to limit notifications pending delivery
	// whose next attempt is due at now (or unset), oldest first.
	// SetDelivery records an attempt's outcome (ErrInvalid for an unknown
	// delivery, ErrNotFound for an unknown id).
	PendingDeliveries(ctx context.Context, now time.Time, limit int) ([]Notification, error)
	SetDelivery(ctx context.Context, id int64, delivery, errText string, attempts int, next *time.Time) error
	// PurgeArchivedNotifications deletes the notifications archived before
	// now - days (days <= 0: none) and returns how many went.
	PurgeArchivedNotifications(ctx context.Context, now time.Time, days int) (int, error)
	// FlushFormBursts adds one form_submission notification (count the
	// pending number, at now) per form whose burst window ended at now
	// with submissions pending, and drops quiet rows over a day old;
	// returns the notifications added.
	FlushFormBursts(ctx context.Context, now time.Time) (int, error)
	// PurgeArchived deletes every project, dashboard, widget and widget
	// share archived more than days ago, each in its own transaction with
	// an audit row (actor "retention"). days <= 0 purges nothing. An
	// archived form goes with its submissions.
	PurgeArchived(ctx context.Context, days int) (PurgeResult, error)

	Close() error
}

var registry = map[string]func(string) (Store, error){}

// Register registers a backend factory for the given DSN scheme.
func Register(scheme string, fn func(string) (Store, error)) {
	registry[scheme] = fn
}

// Open selects a backend by DSN scheme. sqlite:// is registered by the
// sqlite package's init via Register.
func Open(dsn string) (Store, error) {
	u, err := url.Parse(dsn)
	if err != nil || u.Scheme == "" {
		return nil, fmt.Errorf("store: invalid DSN %q", dsn)
	}
	fn, ok := registry[u.Scheme]
	if !ok {
		return nil, fmt.Errorf("store: unknown backend %q (supported: sqlite)", u.Scheme)
	}
	return fn(dsn)
}
