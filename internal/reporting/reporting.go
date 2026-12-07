// Package reporting is the reporting surface (spec 2026-09-25): one
// package, at rank 1, holding the models, their validation, the
// dashboard and widget operations on top of Store, the system-definition
// migrator that keeps components and system dashboards in sync with the
// release, the cache, and the embedded UI. It is one package rather than several because those parts
// share the same types (Component, Source, Params) and the same
// refusals — splitting them would either duplicate that vocabulary or
// force an import cycle between the pieces that build it and the pieces
// that check it.
//
// This file holds the pieces every other file in the package depends on:
// the slice of the store reporting needs (Store, declared here rather
// than importing store.Store whole, per CLAUDE.md's "each consumer
// declares the slice it uses"), and Service, the composition root the
// surfaces above this package call into.
package reporting

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// Store is the slice of store.Store reporting reads and writes:
// components, dashboards and widgets, project tabs, plus the sync that
// keeps the system definition current.
type Store interface {
	ListComponents(ctx context.Context) ([]store.Component, error)
	ListDashboards(ctx context.Context) ([]store.Dashboard, error)
	GetDashboard(ctx context.Context, id int64) (store.Dashboard, error)
	ListWidgets(ctx context.Context, dashboardID int64) ([]store.Widget, error)
	GetWidget(ctx context.Context, id int64) (store.Widget, error)
	InsertDashboard(ctx context.Context, d store.Dashboard, ws []store.Widget, a store.AuditEntry) (int64, error)
	UpdateDashboard(ctx context.Context, d store.Dashboard, a store.AuditEntry) error
	SetDashboardView(ctx context.Context, d store.Dashboard) error
	MoveDashboards(ctx context.Context, ks []store.DashboardKey, rekey store.GroupRekey, a store.AuditEntry) error
	SetGroupTitle(ctx context.Context, groupID int64, title string, a store.AuditEntry) error
	InsertDashboardGroup(ctx context.Context, ds []store.Dashboard, ws [][]store.Widget, a store.AuditEntry) ([]int64, error)
	SetDashboardsArchived(ctx context.Context, ids []int64, archived bool, a store.AuditEntry) error
	InsertWidget(ctx context.Context, w store.Widget, a store.AuditEntry) (int64, error)
	UpdateWidget(ctx context.Context, w store.Widget, cols store.WidgetColumns, a store.AuditEntry) error
	SetWidgetArchived(ctx context.Context, id int64, archived bool, a store.AuditEntry) error
	ListProjectTabs(ctx context.Context, projectID int64) ([]store.ProjectTabRow, error)
	InsertProjectTab(ctx context.Context, r store.ProjectTabRow, a store.AuditEntry) error
	DeleteProjectTab(ctx context.Context, projectID, dashboardID int64, a store.AuditEntry) error
	MoveProjectTab(ctx context.Context, r store.ProjectTabRow, a store.AuditEntry) error
	SetDashboardsSidebar(ctx context.Context, ids []int64, sidebar bool, a store.AuditEntry) error
	ReportingHash(ctx context.Context) (string, error)
	SyncReporting(ctx context.Context, s store.ReportingSync) error
	InsertWidgetShare(ctx context.Context, n store.NewWidgetShare, a store.AuditEntry) (store.WidgetShare, error)
	GetWidgetShare(ctx context.Context, id string) (store.WidgetShare, error)
	WidgetShareImage(ctx context.Context, id string, twoX bool) ([]byte, error)
	ListWidgetShares(ctx context.Context, f store.WidgetShareFilter) ([]store.WidgetShare, error)
	SetWidgetShareArchiveAt(ctx context.Context, id, archiveAt, now string, a store.AuditEntry) (store.WidgetShare, error)
	SetWidgetShareArchived(ctx context.Context, id string, archived bool, archiveAt string, a store.AuditEntry) (store.WidgetShare, error)
}

// Options configures a Service.
type Options struct {
	// CacheAge and RefreshAge come from REPORTING_CACHE_MAX_AGE and
	// REPORTING_REFRESH_MAX_AGE: an ordinary request reuses a sql widget's
	// loaded value up to CacheAge old; a fresh=true request instead
	// reuses one only up to the (normally shorter) RefreshAge old. There
	// is no background refresh and nothing is ever served stale past its
	// own age — a request past its age simply loads again. CacheAge 0
	// turns the cache off outright.
	CacheAge, RefreshAge time.Duration
	// ArchivedDays is RETENTION_ARCHIVED_DAYS, echoed by list_dashboards
	// as purge_after_days so a client can show when an archived user
	// dashboard will be deleted. 0 means kept forever.
	ArchivedDays int
	// SpamDays is RETENTION_SPAM_DAYS, echoed as spam_purge_after_days
	// beside purge_after_days. 0 means kept forever.
	SpamDays int
	// ConsoleURL is CONSOLE_URL as set, without falling back to INGEST_URL;
	// the dashboards list hands it to the page, which falls back to its own
	// address.
	ConsoleURL string
	// ShareBaseURL is CONSOLE_URL without a trailing slash: the origin the
	// public share links are built on. Empty turns CreateWidgetShare off.
	ShareBaseURL string
	// Native answers query widgets; nil refuses them when they load
	// ("structured queries are not available").
	Native Native
	// Rules are the event and attribute rules a query or sql widget reads
	// with; nil applies none.
	Rules RulesFunc
	// EventsDir is DATA_DIR: the table spec a sql widget's query sends
	// names its files relative to it, and the projects a sql widget is
	// checked on are read from their names.
	EventsDir string
	// Live reports whether a project is live, for the projects a sql
	// widget is checked on; nil counts every project with files.
	Live LiveFunc
	// QueryTimeout is CONSOLE_QUERY_TIMEOUT, each sql query's and query
	// widget load's deadline; 0 sets none.
	QueryTimeout time.Duration
	// QueryMaxRows is CONSOLE_QUERY_ROWS_MAX, the rows a sql or query
	// widget loads and a remote table's largest page; 0 caps none.
	QueryMaxRows int
	// Now stands in for time.Now in tests; nil means time.Now.
	Now func() time.Time
}

// LiveFunc reports whether project is live (not archived).
type LiveFunc func(ctx context.Context, project int64) bool

// Service is the reporting surface's composition root: the store slice
// it reads and writes, the external SQL engine sql widgets run on, the
// registered source types content is checked and run against, and the
// two-age cache their loaded values are served from.
type Service struct {
	st           Store
	sql          *sqlEngine // nil: no engine, and sql is no source type
	queryRows    int        // CONSOLE_QUERY_ROWS_MAX
	sources      map[string]SourceType
	now          func() time.Time
	cache        *cache
	archivedDays int
	spamDays     int
	shareBase    string
	consoleURL   string
	shares       *shareCache // the public /share/ routes' reads (share_cache.go)

	parsedMu sync.Mutex
	parsed   map[store.Component]Component // parsedComponents' memo

	// placeMu serialises dashboard placement (placeDashboards in
	// place.go). Each one reads the user order, computes keys and group
	// ids from it, and writes them back in a later transaction; two
	// interleaved in this process can write from a stale read (a title
	// change putting back the key a concurrent group move just replaced)
	// and split a group without any key colliding, which retryConflict
	// cannot see. Other processes (the CLI) are still caught only by it.
	// Project tab writes take it too (placeTabs in project_tabs.go).
	placeMu sync.Mutex
}

// New builds a Service. sql is the external SQL engine sql widgets run
// on, nil when none is configured; widgets are validated with a sample
// query, so New registers sql (when there is an engine) with sampleRows
// true.
func New(st Store, sql SQL, opt Options) *Service {
	s := newService(st, sql, true, opt)
	s.cache = newCache(opt.CacheAge, opt.RefreshAge, s.now)
	s.archivedDays = opt.ArchivedDays
	s.spamDays = opt.SpamDays
	s.shareBase = strings.TrimRight(opt.ShareBaseURL, "/")
	s.consoleURL = strings.TrimRight(opt.ConsoleURL, "/")
	s.shares = newShareCache(s.now, shareImageBytes)
	return s
}

// newService is the part of a Service that loads and checks widgets: its
// store, engine, guards and source types; sampleRows as newSources takes
// it. New adds the cache and the shares; Migrate and CheckUserWidgets use
// it as it is.
func newService(st Store, sql SQL, sampleRows bool, opt Options) *Service {
	now := opt.Now
	if now == nil {
		now = time.Now
	}
	eng := newSQLEngine(sql, opt)
	return &Service{
		st:        st,
		sql:       eng,
		queryRows: opt.QueryMaxRows,
		sources:   newSources(eng, sampleRows, now, opt),
		now:       now,
	}
}
