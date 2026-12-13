package reporting

import (
	"context"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"github.com/dmtrkzntsv/twillingate/internal/native"
	"github.com/dmtrkzntsv/twillingate/internal/shared/golden"
	"github.com/dmtrkzntsv/twillingate/internal/shared/readsql"
)

// TestSystemWidgetValues pins what every system widget the native engine
// answers (a .query) shows on the system fixture as of systemToday, for
// 7d, 30d and 90d: its column names and rows, in order, as
// testdata/TestSystemWidgetValues.golden.json keeps them. TestSystemDashboards
// only asks that a widget loads and has rows; this is the check on the
// values. A widget that replaced a SQL widget is held to that SQL's
// answers (testdata/system-sql/ keeps it as the record), but two the
// native engine shapes differently and whose goldens are its own:
// product/app-versions (other columns) and product/users-by-app-version
// (the same rows in another order). So are those of the widgets that
// never had SQL.
func TestSystemWidgetValues(t *testing.T) {
	ctx := context.Background()
	f := newSystemFixture(t)
	system, err := fs.Sub(systemFS, "system")
	if err != nil {
		t.Fatal(err)
	}
	dirs, err := fs.ReadDir(system, ".")
	if err != nil {
		t.Fatal(err)
	}
	kept := golden.For(t, *updateGolden)
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		fd, err := loadDashboard(system, dir.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, fw := range fd.Widgets {
			if fw.SourceType != "query" {
				continue
			}
			id := systemWidgetOf(t, f.svc, fd.ID, fw.Name)
			for _, preset := range []string{"7d", "30d", "90d"} {
				key := dir.Name() + "/" + fw.Name + " " + preset
				from, to := presetDates(preset, f.today)
				got, err := f.svc.WidgetData(ctx, DataRequest{WidgetID: id, ProjectID: f.project, From: from, To: to})
				if err != nil {
					t.Fatalf("%s: %v", key, err)
				}
				res, ok := got.Data.(readsql.Result)
				if !ok {
					t.Fatalf("%s: returned %T", key, got.Data)
				}
				if want := golden.Get(t, kept, key, res); !golden.Same(want, res) {
					t.Errorf("%s: %s", key, golden.Diff(want, res))
				}
			}
		}
	}
}

// TestSystemStatsOverNoEvents pins what the system dashboards' stats show
// for a project with no events. The differences from their old SQL are
// G2's: an empty metric is blank, where the old SQL read 0 or returned no
// row (the stat component draws a blank figure, not "0").
func TestSystemStatsOverNoEvents(t *testing.T) {
	ctx := context.Background()
	st, files := newTestStoreAndFiles(t, 1000)
	if err := Migrate(ctx, st, files, files.options(Options{})); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	pid := mustCreateProject(t, st, "empty")
	svc := newFilesService(st, files, Options{Native: native.New(native.Options{Dir: files.Dir})})
	from, to := "2026-10-01", "2026-10-07"
	cases := []struct {
		name   string   // <dashboard dir>/<widget>
		native []string // the native row
		old    []string // the old SQL's row, nil for no row: the record
		why    string
	}{
		{"views/visitors", []string{"", ""}, []string{"0", "0"}, "G2: daily_sum over no rows is empty; the SQL COALESCEd it to 0"},
		{"views/bounce-rate", []string{""}, []string{"0"}, "G2: bounce_rate over no sessions is empty; the SQL wrote 0"},
		{"views/avg-session", []string{""}, []string{"0"}, "G2: avg over no sessions is empty; the SQL wrote 0"},
		{"views/consent-share", []string{""}, []string{""}, "none: a ratio over a 0 denominator is empty, as the SQL's NULL"},
		{"product/total-events", []string{"0", "0"}, []string{"0", "0"}, "none: a count over no rows is 0 in both"},
		{"product/peak-dau", []string{""}, []string{""}, "none: daily_max over no days is empty, as the SQL's MAX over no rows"},
		{"product/avg-dau", []string{""}, []string{""}, "none: daily_avg over no days is empty, as the SQL's AVG over no rows"},
		{"users/active-users", []string{"0"}, []string{"0"}, "none: users over no rows is 0 in both"},
		{"users/new-users", []string{"0"}, []string{"0"}, "none: users over no rows is 0 in both"},
		{"users/actions", []string{"0"}, []string{"0"}, "none: a count over no rows is 0 in both"},
		{"users/actions-per-user", []string{""}, []string{"0"}, "G2: a ratio over no users is empty; the SQL wrote 0"},
		{"groups/active-groups", []string{"0"}, []string{"0"}, "none: groups over no rows is 0 in both"},
		{"groups/new-groups", []string{"0"}, []string{"0"}, "none: groups over no rows is 0 in both"},
		{"groups/actions", []string{"0"}, []string{"0"}, "none: a count over no rows is 0 in both"},
		{"groups/actions-per-group", []string{""}, []string{"0"}, "G2: a ratio over no groups is empty; the SQL wrote 0"},
		{"vitals/lcp", []string{""}, nil, "G2: a percentile over no samples is empty; the SQL returned no row"},
		{"vitals/inp", []string{""}, nil, "G2: a percentile over no samples is empty; the SQL returned no row"},
		{"vitals/cls", []string{""}, nil, "G2: a percentile over no samples is empty; the SQL returned no row"},
		{"vitals/fcp", []string{""}, nil, "G2: a percentile over no samples is empty; the SQL returned no row"},
		{"vitals/ttfb", []string{""}, nil, "G2: a percentile over no samples is empty; the SQL returned no row"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, name, _ := strings.Cut(c.name, "/")
			got, err := svc.WidgetData(ctx, DataRequest{WidgetID: systemWidgetOf(t, svc, map[string]int64{"views": 1, "product": 2, "users": 3, "groups": 4, "vitals": 6}[dir], name), ProjectID: pid, From: from, To: to})
			if err != nil {
				t.Fatal(err)
			}
			nat, ok := got.Data.(readsql.Result)
			if !ok || len(nat.Rows) != 1 || !slices.Equal(nat.Rows[0], c.native) {
				t.Errorf("native %v, want one row %q (%s)", got.Data, c.native, c.why)
			}
		})
	}
}
