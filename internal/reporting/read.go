package reporting

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// DashboardInfo is one dashboard as list_dashboards returns it: the row,
// its stored project and its live widget count, without the widgets.
type DashboardInfo struct {
	ID         int64  `json:"dashboard_id"`
	Title      string `json:"title"`
	Owner      string `json:"owner"`
	GroupID    int64  `json:"group_id"`              // the group it is a tab of: its first dashboard's id, or a number reserved for one that left a group
	GroupTitle string `json:"group_title,omitempty"` // the group's name; omitted when it has none and the first live tab's title stands in
	ProjectID  int64  `json:"project_id,omitempty"`  // the viewer's last project
	Widgets    int    `json:"widgets"`               // live widgets
	ArchivedAt string `json:"archived_at,omitempty"`
	Sidebar    bool   `json:"sidebar"`     // its group is in the sidebar (spec 2026-10-05 D3)
	ProjectTab bool   `json:"project_tab"` // a new project gets it as a tab; built-ins only, from the release
	// Selectors are the pickers its page shows above the widgets, in
	// order; always non-nil.
	Selectors []Selector `json:"selectors"`
}

// Dashboards is list_dashboards' answer: every dashboard in sidebar
// order (system first, each group by sort key), and the timezone days
// are grouped in.
type Dashboards struct {
	Timezone       string          `json:"timezone"` // "UTC" (D19)
	Dashboards     []DashboardInfo `json:"dashboards"`
	PurgeAfterDays int             `json:"purge_after_days,omitempty"` // RETENTION_ARCHIVED_DAYS; 0 (omitted): kept forever
	// SpamPurgeAfterDays is RETENTION_SPAM_DAYS: how long a form submission
	// marked as spam is kept; 0 (omitted): kept forever.
	SpamPurgeAfterDays int `json:"spam_purge_after_days,omitempty"`
	// AutoRefreshSeconds is how often the page reloads a dashboard whose
	// viewer turned auto-refresh on: the longer of REPORTING_CACHE_MAX_AGE
	// and REPORTING_REFRESH_MAX_AGE, so a reload never comes back with the
	// answer it already has. 0 (omitted, both off): no auto-refresh.
	AutoRefreshSeconds int `json:"auto_refresh_seconds,omitempty"`
	// ConsoleURL is CONSOLE_URL, where /mcp is. Empty (omitted) when it is
	// not set: the address of the page reading this is then the best there is.
	ConsoleURL string `json:"console_url,omitempty"`
}

// WidgetInfo is one widget as the API returns it. Component is nil when
// the component was removed from the code (D14).
type WidgetInfo struct {
	ID             int64           `json:"widget_id"`
	DashboardID    int64           `json:"dashboard_id"`
	Name           string          `json:"name"`
	Component      *string         `json:"component"` // null: removed from the code
	Title          string          `json:"title,omitempty"`
	Width          int             `json:"width"`
	Height         int             `json:"height"`
	Props          json.RawMessage `json:"props"`
	Source         Source          `json:"source"`
	FollowsProject bool            `json:"follows_project"`
	FollowsRange   bool            `json:"follows_range"`
	// FollowsSelectors are the names of its dashboard's selectors it
	// narrows by (followedSelectors), in their order; always non-nil.
	FollowsSelectors []string `json:"follows_selectors"`
	ArchivedAt       string   `json:"archived_at,omitempty"`
}

// DashboardDetail is get_dashboard's answer: the dashboard, which
// switchers its page shows, and its live widgets in order.
type DashboardDetail struct {
	DashboardInfo
	FollowsProject bool         `json:"follows_project"` // any live widget does: show the project switcher
	FollowsRange   bool         `json:"follows_range"`
	Tabs           []Tab        `json:"tabs"`    // the group's live members in order, the same from every member; always non-nil
	Widgets        []WidgetInfo `json:"widgets"` // live, in order; each carries width and height (the layout)
}

// Tab is one entry of a group's tab bar.
type Tab struct {
	ID    int64  `json:"dashboard_id"`
	Title string `json:"title"`
}

// ListedWidget is one list_widgets row: the widget, its dashboard, and
// its place there.
type ListedWidget struct {
	WidgetInfo
	Dashboard DashboardInfo `json:"dashboard"`
	Position  int           `json:"position"` // 1-based among the dashboard's widgets, archived included
}

// SourceTypes lists the registered source type names, sorted.
func (s *Service) SourceTypes() []string { return sortedSourceNames(s.sources) }

// parsedComponents lists the registered components, by name. Each row's parse
// is memoised keyed by the row itself: resolving a props schema is the
// costly part of every widget_data call, rows change only when a
// release's migration rewrites them (a changed row is a new key, so a
// stale parse is never served), and the map holds a handful of rows.
func (s *Service) parsedComponents(ctx context.Context) ([]Component, error) {
	rows, err := s.st.ListComponents(ctx)
	if err != nil {
		return nil, err
	}
	s.parsedMu.Lock()
	defer s.parsedMu.Unlock()
	if s.parsed == nil {
		s.parsed = map[store.Component]Component{}
	}
	out := make([]Component, 0, len(rows))
	for _, r := range rows {
		c, ok := s.parsed[r]
		if !ok {
			if c, err = fromRow(r); err != nil {
				return nil, err
			}
			s.parsed[r] = c
		}
		out = append(out, c)
	}
	return out, nil
}

// ListedComponents is parsedComponents as a client sees them: each one's
// accepts holds only the source types this process registers, so without
// an engine nothing advertises sql (list_components, the reporting
// guide).
func (s *Service) ListedComponents(ctx context.Context) ([]Component, error) {
	cs, err := s.parsedComponents(ctx)
	if err != nil {
		return nil, err
	}
	return withSourceTypes(cs, s.SourceTypes()), nil
}

// withSourceTypes is comps with each one's accepts cut to sourceTypes, in
// copies: the stored components keep theirs.
func withSourceTypes(comps []Component, sourceTypes []string) []Component {
	out := make([]Component, len(comps))
	for i, c := range comps {
		accepts := make([]string, 0, len(c.Accepts))
		for _, a := range c.Accepts {
			if slices.Contains(sourceTypes, a) {
				accepts = append(accepts, a)
			}
		}
		c.Accepts = accepts
		out[i] = c
	}
	return out
}

// components is parsedComponents keyed by name: what one operation loads once
// and checks every widget it writes against.
func (s *Service) components(ctx context.Context) (map[string]Component, error) {
	cs, err := s.parsedComponents(ctx)
	if err != nil {
		return nil, err
	}
	return compIndex(cs), nil
}

// compIndex keys comps by name, for validateWidget and storeWidget.
func compIndex(comps []Component) map[string]Component {
	out := make(map[string]Component, len(comps))
	for _, c := range comps {
		out[c.Name] = c
	}
	return out
}

// Dashboards lists every dashboard, archived ones included, in sidebar
// order.
func (s *Service) Dashboards(ctx context.Context) (Dashboards, error) {
	ds, err := s.st.ListDashboards(ctx)
	if err != nil {
		return Dashboards{}, err
	}
	out := Dashboards{
		Timezone: "UTC", Dashboards: make([]DashboardInfo, 0, len(ds)), PurgeAfterDays: s.archivedDays, SpamPurgeAfterDays: s.spamDays,
		AutoRefreshSeconds: int(max(s.cache.cacheAge, s.cache.refreshAge) / time.Second),
		ConsoleURL:         s.consoleURL,
	}
	for _, d := range ds {
		out.Dashboards = append(out.Dashboards, dashboardInfo(d))
	}
	return out, nil
}

// Dashboard returns dashboard id with its group's tabs, its live
// widgets in order, and the projects that have it as a tab.
func (s *Service) Dashboard(ctx context.Context, id int64) (DashboardDetail, error) {
	d, err := s.st.GetDashboard(ctx, id)
	if err != nil {
		return DashboardDetail{}, err
	}
	ws, err := s.st.ListWidgets(ctx, id)
	if err != nil {
		return DashboardDetail{}, err
	}
	ds, err := s.st.ListDashboards(ctx)
	if err != nil {
		return DashboardDetail{}, err
	}
	out := DashboardDetail{DashboardInfo: dashboardInfo(d), Tabs: []Tab{}, Widgets: []WidgetInfo{}}
	// An archived dashboard is not a tab, but its detail still shows the
	// tabs of the group it belongs to.
	for _, x := range groupOf(ds, d) {
		if x.ArchivedAt == "" {
			out.Tabs = append(out.Tabs, Tab{ID: x.ID, Title: x.Title})
		}
	}
	for _, w := range ws {
		if w.ArchivedAt != "" {
			continue
		}
		info := s.widgetInfo(w, out.Selectors)
		out.FollowsProject = out.FollowsProject || info.FollowsProject
		out.FollowsRange = out.FollowsRange || info.FollowsRange
		out.Widgets = append(out.Widgets, info)
	}
	return out, nil
}

// Widgets lists widgets, archived ones included, each with its dashboard
// and position: every widget when dashboardID is 0 and component "",
// otherwise only those on that dashboard and/or naming that component.
func (s *Service) Widgets(ctx context.Context, dashboardID int64, component string) ([]ListedWidget, error) {
	if dashboardID != 0 {
		if _, err := s.st.GetDashboard(ctx, dashboardID); err != nil {
			return nil, err
		}
	}
	ds, err := s.st.ListDashboards(ctx)
	if err != nil {
		return nil, err
	}
	dashboards := make(map[int64]DashboardInfo, len(ds))
	for _, d := range ds {
		dashboards[d.ID] = dashboardInfo(d)
	}
	ws, err := s.st.ListWidgets(ctx, dashboardID)
	if err != nil {
		return nil, err
	}
	out := []ListedWidget{}
	positions := map[int64]int{}
	for _, w := range ws { // by dashboard, then sort key: positions count up per dashboard
		positions[w.DashboardID]++
		if component != "" && w.Component != component {
			continue
		}
		out = append(out, ListedWidget{
			WidgetInfo: s.widgetInfo(w, dashboards[w.DashboardID].Selectors),
			Dashboard:  dashboards[w.DashboardID],
			Position:   positions[w.DashboardID],
		})
	}
	return out, nil
}

func dashboardInfo(d store.Dashboard) DashboardInfo {
	return DashboardInfo{
		ID: d.ID, Title: d.Title, Owner: d.Owner, GroupID: d.GroupID, GroupTitle: d.GroupTitle,
		ProjectID: d.LastProjectID,
		Widgets:   d.LiveWidgets, ArchivedAt: d.ArchivedAt, Sidebar: d.Sidebar, ProjectTab: d.ProjectTab,
		Selectors: storedSelectors(d.Selectors),
	}
}

// widgetInfo is w as the API returns it; sels are its dashboard's
// selectors.
func (s *Service) widgetInfo(w store.Widget, sels []Selector) WidgetInfo {
	info := WidgetInfo{
		ID: w.ID, DashboardID: w.DashboardID, Name: w.Name, Title: w.Title,
		Width: w.Width, Height: w.Height, Props: json.RawMessage(w.Props),
		Source:     Source{Type: w.SourceType, Content: w.Source},
		ArchivedAt: w.ArchivedAt,
	}
	if w.Component != "" {
		info.Component = &w.Component
	}
	if len(info.Props) == 0 {
		info.Props = json.RawMessage(`{}`)
	}
	info.FollowsProject, info.FollowsRange = s.follows(w)
	info.FollowsSelectors = followedSelectors(w, sels)
	return info
}

// follows reports which switchers w's content reads; a source type this
// build does not register follows neither.
func (s *Service) follows(w store.Widget) (project, rng bool) {
	if st, ok := s.sources[w.SourceType]; ok {
		return st.Follows(w.Source)
	}
	if w.SourceType == "sql" { // no engine: what it would follow, from its text
		return sqlFollows(w.Source)
	}
	return false, false
}
