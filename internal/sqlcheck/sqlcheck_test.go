// Package sqlcheck holds only tests. They find every SQL string the
// binary runs, read from the source under internal/, and check it against
// a database migrated to the current schema: each statement prepares,
// binds as many parameters as its call passes, and returns as many
// columns as its Scan reads. SQL built at run time cannot be checked, so
// each function that builds some is listed in dynamic, with the reason.
package sqlcheck

import (
	"context"
	"database/sql"
	"path/filepath"
	"sort"
	"testing"

	_ "github.com/dmtrkzntsv/twillingate/internal/shared/readsql" // registers tw_cell and tw_num, which fixed SQL may call
	"github.com/dmtrkzntsv/twillingate/internal/store/storetest"
)

// dynamic lists the functions whose SQL is built at run time, keyed
// file:Func with the file relative to internal/, and why it cannot be a
// constant. TestDynamicSitesAreListed checks it both ways: a function
// that builds SQL needs an entry, and an entry needs such a function.
var dynamic = map[string]string{
	"shared/readsql/page.go:QueryPage":       "wraps the caller's query in the page's filters, sort and window",
	"shared/readsql/page.go:countWhenEmpty":  "wraps the caller's query to count its rows",
	"shared/readsql/readsql.go:QueryLimit":   "wraps the caller's query to cap its rows",
	"store/sqlite/migrate.go:apply":          "runs each embedded migration file as read; every test that migrates runs them",
	"store/sqlite/reporting.go:UpdateWidget": "the SET list holds only the columns being written",
}

// minSites guards the scan: finding far fewer SQL sites than the tree
// holds means the scan broke, not that the code lost its queries.
const minSites = 150

// scanInternal returns the SQL sites under internal/.
func scanInternal(t *testing.T) []site {
	t.Helper()
	sites, err := scanSource("..")
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) < minSites {
		t.Fatalf("found only %d SQL sites under internal/, want at least %d: the scan is broken, not the code", len(sites), minSites)
	}
	return sites
}

// openMigrated opens a copy of the database storetest migrates once per
// test binary.
func openMigrated(t *testing.T) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "check.db")
	storetest.Copy(t, path)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}

func TestEverySQLStringPrepares(t *testing.T) {
	sites := scanInternal(t)
	db := openMigrated(t)
	for _, s := range sites {
		for _, p := range problems(context.Background(), db, s) {
			t.Errorf("%s: %s", s.pos, p)
		}
	}
}

// unlisted compares the dynamic sites with the listed functions: missing
// holds the sites whose function has no entry, stale the entries (sorted)
// whose function builds no SQL at run time.
func unlisted(sites []site, listed map[string]string) (missing []site, stale []string) {
	found := map[string]bool{}
	for _, s := range sites {
		if s.sqls != nil {
			continue
		}
		found[s.key] = true
		if _, ok := listed[s.key]; !ok {
			missing = append(missing, s)
		}
	}
	for key := range listed {
		if !found[key] {
			stale = append(stale, key)
		}
	}
	sort.Strings(stale)
	return missing, stale
}

func TestDynamicSitesAreListed(t *testing.T) {
	missing, stale := unlisted(scanInternal(t), dynamic)
	for _, s := range missing {
		t.Errorf("%s: SQL built at run time (%s). Make it resolve (a constant, a local, placeholders), add %q to dynamic with the reason, or, if the call is not SQL at all, rename the function so it does not share a SQL wrapper's name", s.pos, s.why, s.key)
	}
	for _, key := range stale {
		t.Errorf("dynamic lists %s, which builds no SQL at run time any more: remove the entry", key)
	}
}
