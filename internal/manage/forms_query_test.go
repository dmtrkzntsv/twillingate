package manage

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/dmtrkzntsv/twillingate/internal/store"
)

func TestSubmissionsQueryColumns(t *testing.T) {
	draft := store.Form{Status: store.FormDraft, Fields: []string{"email", "note"}}
	_, cols := submissionsQuery(draft, store.ViewInbox)
	if want := []string{"Received", "email", "note"}; !reflect.DeepEqual(cols, want) {
		t.Errorf("draft columns = %q, want %q", cols, want)
	}
	// An approved form shows its expected fields, in their order, not every field seen.
	approved := store.Form{Status: store.FormApproved, Fields: []string{"email", "note", "spam"},
		ExpectedFields: []string{"note", "email"}}
	_, cols = submissionsQuery(approved, store.ViewInbox)
	if want := []string{"Received", "note", "email"}; !reflect.DeepEqual(cols, want) {
		t.Errorf("approved columns = %q, want %q", cols, want)
	}
	// A field named Received or id is shown as "<name> (field)"; so is one
	// that differs only in case, since SQLite's column names are
	// case-insensitive and the two would read one column. Page or a UTM
	// name is a field like any other.
	clash := store.Form{Status: store.FormDraft, Fields: []string{"Page", "ID", "utm source", "received"}}
	q, cols := submissionsQuery(clash, store.ViewInbox)
	want := []string{"Received", "Page", "ID (field)", "utm source", "received (field)"}
	if !reflect.DeepEqual(cols, want) {
		t.Errorf("clash columns = %q, want %q", cols, want)
	}
	// Renamed names stay unique too.
	for _, c := range []struct{ fields, want []string }{
		{[]string{"id", "id (field)"}, []string{"id (field)", "id (field) (field)"}},
		{[]string{"Email", "email"}, []string{"Email", "email (field)"}},
	} {
		_, cols := submissionsQuery(store.Form{Status: store.FormDraft, Fields: c.fields}, store.ViewInbox)
		if got := cols[1 : 1+len(c.fields)]; !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: columns %q, want %q", c.fields, got, c.want)
		}
	}
	if !strings.HasPrefix(q, "SELECT id AS c0,") || !strings.Contains(q, "WHERE project_id = ? AND form = ?") {
		t.Errorf("query shape: %s", q)
	}
}

// TestSubmissionsQueryArchived: the archived table holds only archived
// submissions and shows when each was archived, second; the active one
// holds only active ones and has no such column, so a field may take it.
func TestSubmissionsQueryArchived(t *testing.T) {
	f := store.Form{Status: store.FormDraft, Fields: []string{"archived", "email"}}
	q, cols := submissionsQuery(f, store.ViewArchived)
	if want := []string{"Received", "Archived", "archived (field)", "email"}; !reflect.DeepEqual(cols, want) {
		t.Errorf("archived columns = %q, want %q", cols, want)
	}
	if !strings.Contains(q, "archived_at AS c2") || !strings.Contains(q, "AND archived_at IS NOT NULL") {
		t.Errorf("archived query: %s", q)
	}
	q, cols = submissionsQuery(f, store.ViewInbox)
	if want := []string{"Received", "archived", "email"}; !reflect.DeepEqual(cols, want) {
		t.Errorf("active columns = %q, want %q", cols, want)
	}
	if !strings.Contains(q, "AND archived_at IS NULL") {
		t.Errorf("active query: %s", q)
	}
}

func TestSubmissionsQueryQuotesNames(t *testing.T) {
	f := store.Form{Status: store.FormDraft, Fields: []string{`a"b`, "it's", "x.y"}}
	q, cols := submissionsQuery(f, store.ViewInbox)
	for _, want := range []string{`AS c2`, `AS c3`, `'$."x.y"'`, `key = 'a"b'`, `'$."it''s"'`} {
		if !strings.Contains(q, want) {
			t.Errorf("query lacks %s:\n%s", want, q)
		}
	}
	if cols[1] != `a"b` || cols[2] != "it's" {
		t.Errorf("columns = %q", cols)
	}
}

func TestCSVSafe(t *testing.T) {
	for in, want := range map[string]string{
		"=1+1": "'=1+1", "+x": "'+x", "-y": "'-y", "@z": "'@z", "\tt": "'\tt", "\rr": "'\rr",
		"plain": "plain", "": "", "a=b": "a=b", " =x": " =x",
	} {
		if got := csvSafe(in); got != want {
			t.Errorf("csvSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCSVSafeTable(t *testing.T) {
	h, rows := csvSafeTable([]string{"=a", "b"}, [][]string{{"x", "@y"}, {"-z", ""}})
	if !reflect.DeepEqual(h, []string{"'=a", "b"}) ||
		!reflect.DeepEqual(rows, [][]string{{"x", "'@y"}, {"'-z", ""}}) {
		t.Fatalf("got %q %q", h, rows)
	}
}

// TestSubmissionsQueryNamesColumnsByPosition: no display name, and so no
// field name, is ever an SQL identifier; a field reaches the SQL only in
// a quoted JSON path. readsql refuses meta, dbstat, sqlite_* and pragma_*
// as names, so a field called that would otherwise break its table.
func TestSubmissionsQueryNamesColumnsByPosition(t *testing.T) {
	f := store.Form{Status: store.FormDraft, Fields: []string{"Meta", "dbstat", "meta", "pragma_y", "sqlite_x"}}
	q, cols := submissionsQuery(f, store.ViewInbox)
	if want := []string{"Received", "Meta", "dbstat", "meta (field)", "pragma_y", "sqlite_x"}; !reflect.DeepEqual(cols[:6], want) {
		t.Fatalf("columns = %q", cols)
	}
	for i := range len(cols) + 1 {
		if want := fmt.Sprintf(" AS c%d", i); !strings.Contains(q, want) {
			t.Errorf("query lacks %q:\n%s", want, q)
		}
	}
	for _, c := range cols {
		if strings.Contains(q, `"`+c+`"`) && !strings.Contains(q, `'$."`+c+`"'`) {
			t.Errorf("query names %q outside a JSON path:\n%s", c, q)
		}
	}
	if strings.Contains(q, "AS \"") {
		t.Errorf("query quotes an identifier:\n%s", q)
	}
}

// Neither list of a form's submissions holds spam: the views are exclusive.
func TestSubmissionsQueryExcludesSpam(t *testing.T) {
	for _, view := range []store.SubmissionView{store.ViewInbox, store.ViewArchived} {
		q, _ := submissionsQuery(store.Form{Status: store.FormDraft}, view)
		if !strings.Contains(q, "spam_at IS NULL AND archived_at IS ") {
			t.Errorf("%s query lacks the spam exclusion:\n%s", view, q)
		}
	}
	q, cols := submissionsQuery(store.Form{Status: store.FormDraft}, store.ViewSpam)
	if !strings.Contains(q, store.ViewPredicate(store.ViewSpam, "")) || len(cols) != 1 {
		t.Errorf("spam query = %s, columns %v", q, cols)
	}
}
