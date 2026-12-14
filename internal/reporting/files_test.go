package reporting

import (
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

func mapFile(content string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte(content)}
}

// TestLoadDashboardRefusals: a dashboard directory that does not hold
// together is refused, and the error names the file where want says so.
func TestLoadDashboardRefusals(t *testing.T) {
	const (
		oneWidget = `{"id":1,"title":"DD","sidebar":true,"project_tab":true,"layout":[{"widget":"a"}]}`
		noWidgets = `{"id":1,"title":"DD","sidebar":true,"project_tab":true,"layout":[]}`
		note      = `{"component":"markdown","title":"A"}`
	)
	for _, c := range []struct {
		name  string
		files map[string]string
		want  []string // each is in the error
	}{
		{"a config with no data file", map[string]string{"dashboard.json": oneWidget, "a.json": note}, nil},
		{"a config with two data files", map[string]string{"dashboard.json": oneWidget, "a.json": note, "a.md": "hi", "a.sql": "select 1"}, nil},
		{"a data file with no config", map[string]string{"dashboard.json": noWidgets, "a.md": "hi"}, nil},
		{"a stray file with an unexpected extension", map[string]string{ // typo: .sq, not .sql
			"dashboard.json": `{"id":1,"title":"DD","sidebar":true,"project_tab":true,"layout":[{"widget":"visitors"}]}`,
			"visitors.json":  `{"component":"stat","title":"Visitors"}`, "visitors.sq": "select 1 as value"},
			[]string{"unexpected file", "visitors.sq"}},
		{"layout names a missing widget", map[string]string{
			"dashboard.json": `{"id":1,"title":"DD","sidebar":true,"project_tab":true,"layout":[{"widget":"missing"}]}`}, nil},
		{"layout names a widget twice", map[string]string{
			"dashboard.json": `{"id":1,"title":"DD","sidebar":true,"project_tab":true,"layout":[{"widget":"a"},{"widget":"a"}]}`,
			"a.json":         note, "a.md": "hi"}, nil},
		{"a widget the layout leaves out", map[string]string{"dashboard.json": noWidgets, "a.json": note, "a.md": "hi"}, nil},
		{"broken dashboard JSON", map[string]string{"dashboard.json": `{"id":1,`}, []string{"dashboard.json"}},
		{"broken widget JSON", map[string]string{"dashboard.json": oneWidget, "a.json": `{"component":`, "a.md": "hi"}, []string{"a.json"}},
		{"unknown key in dashboard.json", map[string]string{
			"dashboard.json": `{"id":1,"title":"DD","sidebar":true,"project_tab":true,"layout":[],"bogus":true}`}, nil},
		{"unknown key in a widget config", map[string]string{
			"dashboard.json": oneWidget, "a.json": `{"component":"markdown","title":"A","bogus":true}`, "a.md": "hi"}, nil},
		{"a one-character title", map[string]string{
			"dashboard.json": `{"id":1,"title":"x","sidebar":true,"project_tab":true,"layout":[]}`}, nil},
	} {
		fsys := fstest.MapFS{}
		for name, content := range c.files {
			fsys["d/"+name] = mapFile(content)
		}
		_, err := loadDashboard(fsys, "d")
		if err == nil {
			t.Errorf("%s: want an error", c.name)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: error = %q, want it to hold %q", c.name, err, w)
			}
		}
	}
}

// TestLoadDashboardsRefusals: ids are unique and within 1-999.
func TestLoadDashboardsRefusals(t *testing.T) {
	for name, fsys := range map[string]fstest.MapFS{
		"a duplicate id": {
			"a/dashboard.json": mapFile(`{"id":1,"title":"AA","sidebar":true,"project_tab":true,"layout":[]}`),
			"b/dashboard.json": mapFile(`{"id":1,"title":"BB","sidebar":true,"project_tab":true,"layout":[]}`),
		},
		"an id outside 1-999": {"a/dashboard.json": mapFile(`{"id":1000,"title":"AA","sidebar":true,"project_tab":true,"layout":[]}`)},
		"no id":               {"a/dashboard.json": mapFile(`{"title":"AA","sidebar":true,"project_tab":true,"layout":[]}`)},
	} {
		if _, err := loadDashboards(fsys); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestLoadDashboardHappyPath(t *testing.T) {
	fsys := fstest.MapFS{
		"d/dashboard.json": mapFile(`{"id":5,"title":"DD","sidebar":false,"project_tab":true,
			"layout":[{"widget":"a","width":4,"height":3},{"widget":"b"}]}`),
		"d/a.json": mapFile(`{"component":"stat","title":"A","props":{"format":"number"}}`),
		"d/a.sql":  mapFile("select 1 as value"),
		"d/b.json": mapFile(`{"component":"markdown","title":"B"}`),
		"d/b.md":   mapFile("hello"),
	}
	fd, err := loadDashboard(fsys, "d")
	if err != nil {
		t.Fatal(err)
	}
	if fd.ID != 5 || fd.Title != "DD" || fd.Sidebar || !fd.ProjectTab {
		t.Errorf("dashboard = %+v", fd)
	}
	if len(fd.Widgets) != 2 {
		t.Fatalf("widgets = %d, want 2", len(fd.Widgets))
	}
	a := fd.Widgets[0]
	if a.Name != "a" || a.Component != "stat" || a.Title != "A" || a.Width != 4 || a.Height != 3 {
		t.Errorf("widget a = %+v", a)
	}
	if a.SourceType != "sql" || a.Source != "select 1 as value" {
		t.Errorf("widget a source = %+v", a)
	}
	if string(a.Props) != `{"format":"number"}` {
		t.Errorf("widget a props = %s", a.Props)
	}
	b := fd.Widgets[1]
	if b.Name != "b" || b.SourceType != "md" || b.Source != "hello" {
		t.Errorf("widget b = %+v", b)
	}
	if b.Width != 0 || b.Height != 0 {
		t.Errorf("widget b size = %dx%d, want 0x0 (component default)", b.Width, b.Height)
	}
}

// Spec 2026-10-05 D6: sidebar and project_tab are required, like range:
// the release states its choice rather than relying on a default.
func TestLoadDashboardMissingPlacementFlag(t *testing.T) {
	for field, doc := range map[string]string{
		"sidebar":     `{"id":1,"title":"DD","project_tab":true,"layout":[]}`,
		"project_tab": `{"id":1,"title":"DD","sidebar":true,"layout":[]}`,
	} {
		_, err := loadDashboard(fstest.MapFS{"d/dashboard.json": mapFile(doc)}, "d")
		if err == nil {
			t.Fatalf("no %s: want error", field)
		}
		if !strings.Contains(err.Error(), "d/dashboard.json") || !strings.Contains(err.Error(), `"`+field+`"`) {
			t.Errorf("no %s: error = %q, want it to name d/dashboard.json and %q", field, err, field)
		}
	}
}

func TestLoadDashboardParsesGroup(t *testing.T) {
	fsys := fstest.MapFS{
		"d/dashboard.json": mapFile(`{"id":2,"title":"DD","sidebar":true,"project_tab":true,"group":1,"layout":[]}`),
	}
	fd, err := loadDashboard(fsys, "d")
	if err != nil {
		t.Fatal(err)
	}
	if fd.Group != 1 {
		t.Errorf("Group = %d, want 1", fd.Group)
	}
}

func TestLoadDashboardGroupDefaultsToZero(t *testing.T) {
	fsys := fstest.MapFS{
		"d/dashboard.json": mapFile(`{"id":1,"title":"DD","sidebar":true,"project_tab":true,"layout":[]}`),
	}
	fd, err := loadDashboard(fsys, "d")
	if err != nil {
		t.Fatal(err)
	}
	if fd.Group != 0 {
		t.Errorf("Group = %d, want 0 (no \"group\" key)", fd.Group)
	}
}

func TestLoadDashboardAcceptsNoID(t *testing.T) {
	fsys := fstest.MapFS{
		"d/dashboard.json": mapFile(`{"title":"DD","sidebar":true,"project_tab":true,"layout":[]}`),
	}
	fd, err := loadDashboard(fsys, "d")
	if err != nil {
		t.Fatal(err)
	}
	if fd.ID != 0 {
		t.Errorf("ID = %d, want 0", fd.ID)
	}
}

func TestLoadDashboardsSortsByID(t *testing.T) {
	fsys := fstest.MapFS{
		"b/dashboard.json": mapFile(`{"id":2,"title":"BB","sidebar":true,"project_tab":true,"layout":[]}`),
		"a/dashboard.json": mapFile(`{"id":1,"title":"AA","sidebar":true,"project_tab":true,"layout":[]}`),
	}
	fds, err := loadDashboards(fsys)
	if err != nil {
		t.Fatal(err)
	}
	if len(fds) != 2 || fds[0].ID != 1 || fds[1].ID != 2 {
		t.Fatalf("loadDashboards order = %+v", fds)
	}
}

func TestLoadDashboardGroupTitle(t *testing.T) {
	short := fstest.MapFS{
		"d/dashboard.json": mapFile(`{"id":1,"title":"DD","group_title":"é","sidebar":true,"project_tab":true,"layout":[]}`),
	}
	if _, err := loadDashboard(short, "d"); err == nil {
		t.Error("want error: a one-character group_title")
	}
	ok := fstest.MapFS{
		"d/dashboard.json": mapFile(`{"id":1,"title":"DD","group_title":"Ops","sidebar":true,"project_tab":true,"layout":[]}`),
	}
	fd, err := loadDashboard(ok, "d")
	if err != nil {
		t.Fatal(err)
	}
	if fd.GroupTitle != "Ops" {
		t.Errorf("GroupTitle = %q, want \"Ops\"", fd.GroupTitle)
	}
}

func TestSystemLoaderReadsQuery(t *testing.T) {
	const q = `{"query":{"from":"events"}}`
	fsys := fstest.MapFS{
		"d/dashboard.json": mapFile(`{"id":1,"title":"DD","sidebar":true,"project_tab":true,"layout":[{"widget":"a"}]}`),
		"d/a.json":         mapFile(`{"component":"stat","title":"A"}`),
		"d/a.query":        mapFile(q),
	}
	d, err := loadDashboard(fsys, "d")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Widgets) != 1 || d.Widgets[0].SourceType != "query" || d.Widgets[0].Source != q {
		t.Errorf("widgets = %+v, want one query widget with the file's content", d.Widgets)
	}
}

func TestSystemLoaderRefusesTwoSources(t *testing.T) {
	fsys := fstest.MapFS{
		"d/dashboard.json": mapFile(`{"id":1,"title":"DD","sidebar":true,"project_tab":true,"layout":[{"widget":"a"}]}`),
		"d/a.json":         mapFile(`{"component":"stat","title":"A"}`),
		"d/a.sql":          mapFile("select 1"),
		"d/a.query":        mapFile(`{"query":{}}`),
	}
	_, err := loadDashboard(fsys, "d")
	if err == nil || !strings.Contains(err.Error(), `"a"`) {
		t.Fatalf("err = %v, want a refusal naming widget a", err)
	}
}

func TestLoadDashboardSelectors(t *testing.T) {
	doc := func(sels string) fstest.MapFS {
		return fstest.MapFS{
			"d/dashboard.json": mapFile(`{"id":1,"title":"DD","sidebar":true,"project_tab":true,"selectors":` + sels + `,"layout":[]}`),
		}
	}
	fd, err := loadDashboard(doc(`[{"name":"host","label":"Host","column":"host"},{"name":"src","column":"utm_source"}]`), "d")
	if err != nil {
		t.Fatal(err)
	}
	want := []Selector{{Name: "host", Label: "Host", Column: "host"}, {Name: "src", Label: "utm_source", Column: "utm_source"}}
	if !reflect.DeepEqual(fd.Selectors, want) {
		t.Errorf("Selectors = %+v, want %+v", fd.Selectors, want)
	}

	_, err = loadDashboard(doc(`[{"name":"d","column":"day"}]`), "d")
	if err == nil || !strings.Contains(err.Error(), "d/dashboard.json") {
		t.Errorf("a day column: err = %v, want one naming d/dashboard.json", err)
	}
}
