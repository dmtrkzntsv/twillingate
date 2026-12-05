package manage

import (
	"context"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// Store is the slice of store.Store this package uses: the registry rows,
// their audited mutations, and the post-delete vacuum. Declared here so a
// new aggregation method on the store never touches manage, and so a test
// can hand Ops a fake that implements only this.
type Store interface {
	LoadRegistry(ctx context.Context) ([]store.RegistryProject, []store.RegistryKey, error)
	ConfigVersion(ctx context.Context) (int64, error)
	CreateProject(ctx context.Context, p store.RegistryProject, a store.AuditEntry) (int64, error)
	CreateProjectWithKey(ctx context.Context, p store.RegistryProject, k store.RegistryKey, projectAudit, keyAudit store.AuditEntry) (int64, error)
	UpdateProject(ctx context.Context, p store.RegistryProject, a store.AuditEntry) error
	SetProjectArchived(ctx context.Context, id int64, archived bool, a store.AuditEntry) error
	SetProjectSortKeys(ctx context.Context, keys []store.ProjectSortKey, a store.AuditEntry) error
	InsertIngestKey(ctx context.Context, k store.RegistryKey, a store.AuditEntry) error
	SetIngestKeyDisabled(ctx context.Context, projectID int64, label string, disabled bool, a store.AuditEntry) error
	DeleteProjectData(ctx context.Context, id int64, a store.AuditEntry) error
	IncrementalVacuum(ctx context.Context) error

	// Event rules: audited by the store from the AuditEntry passed, with a
	// config bump so other processes reload the snapshot.
	LoadEventRules(ctx context.Context) ([]store.EventRule, error)
	RenameEvent(ctx context.Context, projectID int64, family store.Family, from, to string, a store.AuditEntry) error
	BlockEvent(ctx context.Context, projectID int64, family store.Family, name string, a store.AuditEntry) error
	RemoveEventRule(ctx context.Context, projectID int64, family store.Family, name string, a store.AuditEntry) error

	// Attribute rules: the same, for custom attribute keys.
	LoadAttributeRules(ctx context.Context) ([]store.AttributeRule, error)
	RenameAttribute(ctx context.Context, projectID int64, from, to string, a store.AuditEntry) error
	BlockAttribute(ctx context.Context, projectID int64, key string, a store.AuditEntry) error
	RemoveAttributeRule(ctx context.Context, projectID int64, key string, a store.AuditEntry) error

	// Forms: audited by the store from the AuditEntry passed, no config
	// bump (forms are not in the registry snapshot).
	ListForms(ctx context.Context, projectID int64, archived bool) ([]store.Form, error)
	GetForm(ctx context.Context, projectID int64, name string) (store.Form, error)
	MarkFormSeen(ctx context.Context, projectID int64, name string, until time.Time) error
	CreateForm(ctx context.Context, f store.Form, a store.AuditEntry) (store.Form, error)
	ApproveForm(ctx context.Context, projectID int64, name string, expected []string, now time.Time, a store.AuditEntry) error
	UpdateForm(ctx context.Context, f store.Form, notify *bool, add []string, a store.AuditEntry) error
	SetFormArchived(ctx context.Context, projectID int64, name string, archived bool, draftUntil time.Time, a store.AuditEntry) error
	MoveForm(ctx context.Context, projectID int64, name, after string, a store.AuditEntry) error
	SetSubmissionsArchived(ctx context.Context, projectID int64, ids []string, archived bool, a store.AuditEntry) (int, error)
	SetSubmissionsSpam(ctx context.Context, projectID int64, ids []string, spam bool, a store.AuditEntry) (int, error)
	FindSubmissions(ctx context.Context, projectID int64, search string, limit int, after string) ([]store.Submission, string, error)
	SubmissionIDsMatching(ctx context.Context, projectID int64, search string) ([]string, error)
	GetSubmission(ctx context.Context, projectID int64, form, id string) (store.Submission, error)

	// Notifications: console state, not audited.
	ListNotifications(ctx context.Context, f store.NotificationFilter) ([]store.Notification, error)
	CountActiveNotifications(ctx context.Context) (int, error)
	SetNotificationsArchived(ctx context.Context, ids []int64, all, archived bool, at time.Time) (int, error)

	// Availability monitors: settings are audited by the store from the
	// AuditEntry passed, no config bump (monitors are not in the snapshot).
	ListMonitors(ctx context.Context, projectID int64) ([]store.Monitor, error)
	ListMonitorDomains(ctx context.Context, projectID int64) ([]store.MonitorDomain, error)
	SetMonitor(ctx context.Context, projectID int64, origin string, s store.MonitorSettings, eligible func(allowedOrigins []string) []string, a store.AuditEntry) (store.Monitor, error)
	RequestMonitorCheck(ctx context.Context, projectID int64, origin, at string, cooldown time.Duration, a store.AuditEntry) error
}
