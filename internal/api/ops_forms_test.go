package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/shared/readsql"
	"github.com/dmtrkzntsv/twillingate/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// formSeeder writes submissions straight through the store, as ingest does.
type formSeeder struct {
	t    *testing.T
	st   store.Store
	base time.Time
	n    int
}

func newFormSeeder(t *testing.T, h *host) *formSeeder {
	t.Helper()
	st, ok := h.ops.St.(store.Store)
	if !ok {
		t.Fatal("host store is not a store.Store")
	}
	return &formSeeder{t: t, st: st, base: time.Now().UTC().Truncate(time.Second).Add(-time.Hour)}
}

// add writes one submission to form on project 1, each a minute after the
// last, from example.com/contact, with attr as its attribution (nil for
// none).
func (s *formSeeder) add(form, id string, fields map[string]string, attr *store.Attribution) {
	s.t.Helper()
	s.addTo(1, form, id, fields, attr)
}

func (s *formSeeder) addTo(project int64, form, id string, fields map[string]string, attr *store.Attribution) {
	s.t.Helper()
	s.n++
	at := s.base.Add(time.Duration(s.n) * time.Minute)
	sub := store.Submission{ProjectID: project, ID: id, Form: form, ReceivedAt: at, Fields: fields}
	if attr != nil {
		sub.Attribution = *attr
	}
	_, _, err := s.st.WriteSubmission(context.Background(), store.NewSubmission{
		Submission: sub,
		DraftUntil: at.Add(7 * 24 * time.Hour),
		Event: store.Event{ID: id, ProjectID: project, Family: store.FamilyProduct, EventName: store.FormSubmitEvent,
			TS: at, ReceivedAt: at, Kind: "web", ActorKind: "user", ActorID: "a1", Host: "example.com", Path: "/contact"},
	})
	if err != nil {
		s.t.Fatal(err)
	}
}

// callAs runs a tool that must succeed and decodes its answer into T.
func callAs[T any](t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	res := callTool(t, cs, name, args)
	if res.IsError {
		t.Fatalf("%s %v: %s", name, args, textOf(res))
	}
	var out T
	if err := json.Unmarshal([]byte(textOf(res)), &out); err != nil {
		t.Fatalf("%s: decode: %v\n%s", name, err, textOf(res))
	}
	return out
}

// refused runs a tool that must fail and returns its message.
func refused(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res := callTool(t, cs, name, args)
	if !res.IsError {
		t.Fatalf("%s %v succeeded: %s", name, args, textOf(res))
	}
	return textOf(res)
}

type listedForm struct {
	Name           string   `json:"name"`
	Status         string   `json:"status"`
	Purpose        string   `json:"purpose"`
	ReturnURL      string   `json:"return_url"`
	Fields         []string `json:"fields"`
	ExpectedFields []string `json:"expected_fields"`
	DraftUntil     string   `json:"draft_until"`
	ApprovedAt     string   `json:"approved_at"`
	ClosesAt       string   `json:"closes_at"`
	Submissions    int      `json:"submissions"`
	LastSubmitted  string   `json:"last_submitted_at"`
	Archived       bool     `json:"archived"`
	NewSubmissions int      `json:"new_submissions"`
	SeenAt         string   `json:"seen_at"`
}

type submissionsTable struct {
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
	IDs     []string   `json:"ids"`
	Matched int        `json:"matched"`
	Total   int        `json:"total"`
	Offset  int        `json:"offset"`
	Limit   int        `json:"limit"`
}

func listForms(t *testing.T, cs *mcp.ClientSession, archived bool) map[string]listedForm {
	t.Helper()
	out := callAs[struct {
		Forms []listedForm `json:"forms"`
	}](t, cs, "list_forms", map[string]any{"project_id": 1, "archived": archived})
	m := map[string]listedForm{}
	for _, f := range out.Forms {
		m[f.Name] = f
	}
	return m
}

func TestFormToolsRoundTrip(t *testing.T) {
	h, cs := newTestHost(t)
	seed := newFormSeeder(t, h)
	seed.add("contact", "s1", map[string]string{"email": "a@x.io", "note": "hi"}, nil)
	seed.add("contact", "s2", map[string]string{"email": "b@x.io"}, nil)

	f := listForms(t, cs, false)["contact"]
	if f.Status != "draft" || f.Submissions != 2 || !reflect.DeepEqual(f.Fields, []string{"email", "note"}) ||
		f.DraftUntil == "" || f.ExpectedFields != nil || f.LastSubmitted == "" || f.Archived {
		t.Fatalf("draft = %+v", f)
	}

	callAs[okOut](t, cs, "approve_form", map[string]any{"project_id": 1, "name": "contact", "expected_fields": []string{"email"}})
	f = listForms(t, cs, false)["contact"]
	if f.Status != "approved" || !reflect.DeepEqual(f.ExpectedFields, []string{"email"}) || f.ApprovedAt == "" || f.DraftUntil != "" {
		t.Fatalf("approved = %+v", f)
	}
	if msg := refused(t, cs, "approve_form", map[string]any{"project_id": 1, "name": "contact", "expected_fields": []string{"email"}}); !strings.Contains(msg, "already approved") {
		t.Errorf("second approve: %s", msg)
	}
	refused(t, cs, "approve_form", map[string]any{"project_id": 1, "name": "contact", "expected_fields": []string{}})

	callAs[okOut](t, cs, "update_form", map[string]any{"project_id": 1, "name": "contact",
		"purpose": "Leads", "closes_at": "2030-01-02T03:04:05+01:00", "expected_fields": []string{"email", "note"}})
	f = listForms(t, cs, false)["contact"]
	if f.Purpose != "Leads" || f.ClosesAt != "2030-01-02T02:04:05Z" || !reflect.DeepEqual(f.ExpectedFields, []string{"email", "note"}) {
		t.Fatalf("updated = %+v", f)
	}
	// Omitted fields are kept; closes_at null reopens.
	callAs[okOut](t, cs, "update_form", map[string]any{"project_id": 1, "name": "contact", "closes_at": nil})
	f = listForms(t, cs, false)["contact"]
	if f.Purpose != "Leads" || f.ClosesAt != "" {
		t.Fatalf("reopened = %+v", f)
	}
	refused(t, cs, "update_form", map[string]any{"project_id": 1, "name": "contact", "closes_at": "tomorrow"})
	refused(t, cs, "update_form", map[string]any{"project_id": 1, "name": "contact", "expected_fields": []string{}})
	refused(t, cs, "update_form", map[string]any{"project_id": 1, "name": "contact", "add_fields": []string{"$x"}})
	// add_fields records a field nothing sent yet, and the approved form keeps it.
	callAs[okOut](t, cs, "update_form", map[string]any{"project_id": 1, "name": "contact", "add_fields": []string{"company"}})
	f = listForms(t, cs, false)["contact"]
	if !slices.Contains(f.Fields, "company") || !reflect.DeepEqual(f.ExpectedFields, []string{"email", "note", "company"}) {
		t.Fatalf("added = %+v", f)
	}
	// A return URL must be an allowed target: project 1 lists no origins.
	refused(t, cs, "update_form", map[string]any{"project_id": 1, "name": "contact", "return_url": "https://evil.example/"})

	callAs[okOut](t, cs, "archive_form", map[string]any{"project_id": 1, "name": "contact"})
	if _, ok := listForms(t, cs, false)["contact"]; ok {
		t.Fatal("archived form still listed as active")
	}
	if f := listForms(t, cs, true)["contact"]; !f.Archived {
		t.Fatalf("archived list = %+v", f)
	}
	if msg := refused(t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact"}); !strings.Contains(msg, "archived") {
		t.Errorf("archived list_submissions: %s", msg)
	}
	refused(t, cs, "get_submission", map[string]any{"project_id": 1, "name": "contact", "id": "s1"})
	callAs[okOut](t, cs, "restore_form", map[string]any{"project_id": 1, "name": "contact"})
	if _, ok := listForms(t, cs, false)["contact"]; !ok {
		t.Fatal("restored form not listed")
	}
	refused(t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "nope"})
	refused(t, cs, "list_forms", map[string]any{"project_id": 99})
	refused(t, cs, "archive_form", map[string]any{"project_id": 1, "name": "nope"})
	refused(t, cs, "restore_form", map[string]any{"project_id": 99, "name": "contact"})
}

func TestListFormsActionBase(t *testing.T) {
	h, cs := newTestHost(t)
	type answer struct {
		ActionBase string `json:"action_base"`
	}
	if got := callAs[answer](t, cs, "list_forms", map[string]any{"project_id": 1}).ActionBase; got != "https://collector.test/ingest/forms" {
		t.Errorf("action_base with INGEST_URL = %q", got)
	}
	h.ingestURL = ""
	res := callTool(t, cs, "list_forms", map[string]any{"project_id": 1})
	if res.IsError {
		t.Fatal(textOf(res))
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal([]byte(textOf(res)), &raw); err != nil {
		t.Fatal(err)
	}
	if got, ok := raw["action_base"]; !ok || string(got) != `""` {
		t.Errorf("action_base without INGEST_URL = %s (present %v), want \"\"", got, ok)
	}
}

func TestListSubmissionsColumnsDraftAndApproved(t *testing.T) {
	h, cs := newTestHost(t)
	seed := newFormSeeder(t, h)
	seed.add("contact", "s1", map[string]string{"email": "a@x.io", "note": "hi"},
		&store.Attribution{Referrer: "news.example", UTMSource: "nl", UTMMedium: "email", UTMCampaign: "oct"})
	seed.add("contact", "s2", map[string]string{"email": "b@x.io"}, nil)

	tab := callAs[submissionsTable](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact"})
	if want := []string{"Received", "email", "note"}; !reflect.DeepEqual(tab.Columns, want) {
		t.Fatalf("draft columns = %q", tab.Columns)
	}
	// Newest first; ids align with rows.
	if !reflect.DeepEqual(tab.IDs, []string{"s2", "s1"}) || len(tab.Rows) != 2 || tab.Matched != 2 || tab.Total != 2 ||
		tab.Offset != 0 || tab.Limit != 1000 {
		t.Fatalf("table = %+v", tab)
	}
	if got := tab.Rows[1]; len(got) != 3 || got[1] != "a@x.io" || got[2] != "hi" {
		t.Fatalf("s1 row = %q", got)
	}
	if got := tab.Rows[0]; got[1] != "b@x.io" || got[2] != "" {
		t.Fatalf("s2 row = %q", got)
	}

	callAs[okOut](t, cs, "approve_form", map[string]any{"project_id": 1, "name": "contact", "expected_fields": []string{"email"}})
	tab = callAs[submissionsTable](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact"})
	if want := []string{"Received", "email"}; !reflect.DeepEqual(tab.Columns, want) {
		t.Fatalf("approved columns = %q", tab.Columns)
	}

	// get_submission still shows the field the form no longer expects, and
	// the attribution.
	sub := callAs[map[string]any](t, cs, "get_submission", map[string]any{"project_id": 1, "name": "contact", "id": "s1"})
	want := map[string]any{"id": "s1", "form": "contact", "received_at": sub["received_at"],
		"fields":      map[string]any{"email": "a@x.io", "note": "hi"},
		"attribution": map[string]any{"referrer": "news.example", "utm_source": "nl", "utm_medium": "email", "utm_campaign": "oct"}}
	if !reflect.DeepEqual(sub, want) || sub["received_at"] == "" {
		t.Fatalf("submission = %v", sub)
	}
	if msg := refused(t, cs, "get_submission", map[string]any{"project_id": 1, "name": "contact", "id": "nope"}); !strings.Contains(msg, "no submission") {
		t.Errorf("unknown id: %s", msg)
	}
}

// TestListSubmissionsFieldNamedLikeAColumn: a field named received shows as
// "received (field)" and filters and sorts as itself (Review Focus).
func TestListSubmissionsFieldNamedLikeAColumn(t *testing.T) {
	h, cs := newTestHost(t)
	seed := newFormSeeder(t, h)
	seed.add("contact", "s1", map[string]string{"received": "x", "id": "7"}, nil)
	seed.add("contact", "s2", map[string]string{"received": "y", "id": "8"}, nil)

	tab := callAs[submissionsTable](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact",
		"filters": `[{"column":"received (field)","op":"=","value":"x"}]`})
	if want := []string{"Received", "id (field)", "received (field)"}; !reflect.DeepEqual(tab.Columns, want) {
		t.Fatalf("columns = %q", tab.Columns)
	}
	if !reflect.DeepEqual(tab.IDs, []string{"s1"}) || tab.Rows[0][1] != "7" || tab.Rows[0][2] != "x" ||
		tab.Matched != 1 || tab.Total != 2 {
		t.Fatalf("filtered = %+v", tab)
	}
	tab = callAs[submissionsTable](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact",
		"sort": "received (field):desc"})
	if !reflect.DeepEqual(tab.IDs, []string{"s2", "s1"}) {
		t.Fatalf("sorted desc = %v", tab.IDs)
	}
	tab = callAs[submissionsTable](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact",
		"sort": "received (field):asc"})
	if !reflect.DeepEqual(tab.IDs, []string{"s1", "s2"}) {
		t.Fatalf("sorted asc = %v", tab.IDs)
	}
}

func TestListSubmissionsPagingAndRefusals(t *testing.T) {
	h, cs := newTestHost(t)
	seed := newFormSeeder(t, h)
	for _, c := range []struct{ id, email, plan string }{
		{"s1", "c@x.io", "pro"}, {"s2", "a@x.io", "free"}, {"s3", "b@x.io", "pro"},
	} {
		seed.add("contact", c.id, map[string]string{"email": c.email, "plan": c.plan}, nil)
	}
	args := func(kv ...any) map[string]any {
		m := map[string]any{"project_id": 1, "name": "contact"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	tab := callAs[submissionsTable](t, cs, "list_submissions", args("sort", "email:asc", "offset", 1, "limit", 1))
	if !reflect.DeepEqual(tab.IDs, []string{"s3"}) || tab.Rows[0][1] != "b@x.io" || tab.Offset != 1 || tab.Limit != 1 ||
		tab.Matched != 3 || tab.Total != 3 {
		t.Fatalf("page = %+v", tab)
	}
	tab = callAs[submissionsTable](t, cs, "list_submissions", args("filters", `[{"column":"plan","op":"in","value":["pro"]}]`))
	if !reflect.DeepEqual(tab.IDs, []string{"s3", "s1"}) || tab.Matched != 2 || tab.Total != 3 {
		t.Fatalf("filtered = %+v", tab)
	}
	tab = callAs[submissionsTable](t, cs, "list_submissions", args("distinct", "plan"))
	if !reflect.DeepEqual(tab.Columns, []string{"value", "rows"}) || tab.IDs != nil ||
		!reflect.DeepEqual(tab.Rows, [][]string{{"pro", "2"}, {"free", "1"}}) {
		t.Fatalf("distinct = %+v", tab)
	}
	// Past the end: an empty page, still counted.
	tab = callAs[submissionsTable](t, cs, "list_submissions", args("offset", 10))
	if len(tab.Rows) != 0 || tab.Rows == nil || tab.IDs == nil || len(tab.IDs) != 0 || tab.Matched != 3 {
		t.Fatalf("past the end = %+v", tab)
	}
	// An empty page still says "ids": [], so a caller indexes it as it does rows.
	res := callTool(t, cs, "list_submissions", args("offset", 10))
	if !strings.Contains(textOf(res), `"ids":[]`) {
		t.Errorf("empty page lacks ids: []: %s", textOf(res))
	}
	if res := callTool(t, cs, "list_submissions", args("distinct", "plan")); strings.Contains(textOf(res), `"ids"`) {
		t.Errorf("distinct carries ids: %s", textOf(res))
	}
	for _, bad := range []map[string]any{
		args("filters", "not json"),
		args("filters", `[{"column":"plan","op":"~","value":"x"}]`),
		args("filters", `[{"column":"nope","op":"=","value":"x"}]`),
		args("sort", "email"),
		args("sort", "nope:asc"),
		args("distinct", "plan", "sort", "email:asc"),
		args("limit", 5000),
		args("offset", -1),
	} {
		refused(t, cs, "list_submissions", bad)
	}
}

// TestListSubmissionsOddFieldNames: a field name is only ever a quoted
// literal, whatever it holds.
func TestListSubmissionsOddFieldNames(t *testing.T) {
	h, cs := newTestHost(t)
	seed := newFormSeeder(t, h)
	fields := map[string]string{`a"b`: "1", `a\b`: "2", "x.y": "3", "it's": "4", "[0]": "5", "ü ö": "6", "Email": "7", "email": "8"}
	seed.add("contact", "s1", fields, nil)
	tab := callAs[submissionsTable](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact"})
	got := map[string]string{}
	for i, c := range tab.Columns {
		got[c] = tab.Rows[0][i]
	}
	want := map[string]string{`a"b`: "1", `a\b`: "2", "x.y": "3", "it's": "4", "[0]": "5", "ü ö": "6", "Email": "7", "email (field)": "8"}
	for c, v := range want {
		if got[c] != v {
			t.Errorf("column %q = %q, want %q (columns %q)", c, got[c], v, tab.Columns)
		}
	}
}

func TestFindSubmissionsAcrossForms(t *testing.T) {
	h, cs := newTestHost(t)
	seed := newFormSeeder(t, h)
	seed.add("contact", "s1", map[string]string{"email": "Alice@Example.com"}, nil)
	seed.add("newsletter", "s2", map[string]string{"email": "alice@example.com"}, nil)
	seed.add("contact", "s3", map[string]string{"email": "bob@example.com"}, nil)
	seed.addTo(2, "contact", "s4", map[string]string{"email": "alice@example.com"}, nil)
	seed.add("old", "s5", map[string]string{"email": "alice@example.com"}, nil)
	callAs[okOut](t, cs, "archive_form", map[string]any{"project_id": 1, "name": "old"})

	type found struct {
		Submissions []struct {
			ID       string            `json:"id"`
			Form     string            `json:"form"`
			Fields   map[string]string `json:"fields"`
			Archived *bool             `json:"archived"`
		} `json:"submissions"`
		NextCursor string `json:"next_cursor"`
	}
	// An archived form's submissions are found too, marked archived: an
	// erasure request reaches them.
	out := callAs[found](t, cs, "find_submissions", map[string]any{"project_id": 1, "search": "ALICE"})
	if len(out.Submissions) != 3 || out.Submissions[0].ID != "s5" || out.Submissions[0].Archived == nil || !*out.Submissions[0].Archived ||
		out.Submissions[1].ID != "s2" || out.Submissions[1].Form != "newsletter" || out.Submissions[1].Archived == nil || *out.Submissions[1].Archived ||
		out.Submissions[2].ID != "s1" || out.Submissions[2].Fields["email"] != "Alice@Example.com" || out.NextCursor != "" {
		t.Fatalf("found = %+v", out)
	}
	callAs[okOut](t, cs, "restore_form", map[string]any{"project_id": 1, "name": "old"})
	// A submission archived on its own is still found, marked archived.
	callAs[struct{}](t, cs, "archive_submissions", map[string]any{"project_id": 1, "ids": []string{"s5"}})
	out = callAs[found](t, cs, "find_submissions", map[string]any{"project_id": 1, "search": "alice", "limit": 1})
	if len(out.Submissions) != 1 || out.Submissions[0].ID != "s5" || !*out.Submissions[0].Archived || out.NextCursor != "s5" {
		t.Fatalf("page 1 = %+v", out)
	}
	out = callAs[found](t, cs, "find_submissions", map[string]any{"project_id": 1, "search": "alice", "limit": 2, "cursor": out.NextCursor})
	if len(out.Submissions) != 2 || out.Submissions[0].ID != "s2" || out.Submissions[1].ID != "s1" || out.NextCursor != "" {
		t.Fatalf("page 2 = %+v", out)
	}
	refused(t, cs, "find_submissions", map[string]any{"project_id": 1, "search": "a"})
	refused(t, cs, "find_submissions", map[string]any{"project_id": 99, "search": "alice"})
}

func TestArchiveSubmissionsSelectors(t *testing.T) {
	h, cs := newTestHost(t)
	seed := newFormSeeder(t, h)
	seed.add("contact", "s1", map[string]string{"email": "a@x.io", "plan": "pro"}, nil)
	seed.add("contact", "s2", map[string]string{"email": "b@x.io", "plan": "free"}, nil)
	seed.add("contact", "s3", map[string]string{"email": "c@x.io", "plan": "pro"}, nil)
	seed.add("contact", "s4", map[string]string{"email": "d@x.io", "plan": "pro"}, nil)
	seed.add("newsletter", "s5", map[string]string{"email": "alice@x.io"}, nil)
	seed.add("contact", "s6", map[string]string{"email": "ALICE@x.io", "plan": "free"}, nil)
	// A small page, so archive by filters pages through the matches.
	subs, err := readsql.Open(testDBPaths[h], 5*time.Second, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { subs.Close() })
	h.subs = subs

	ids := func() []string {
		t.Helper()
		return callAs[submissionsTable](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact", "limit": 2,
			"filters": `[{"column":"plan","op":"!=","value":"none"}]`}).IDs
	}
	type archived struct {
		Archived int `json:"archived"`
	}
	type restored struct {
		Restored int `json:"restored"`
	}
	for _, bad := range []map[string]any{
		{"project_id": 1},
		{"project_id": 1, "ids": []string{}},
		{"project_id": 1, "ids": []string{"s1"}, "search": "alice"},
		{"project_id": 1, "form": "contact", "filters": `[{"column":"plan","op":"=","value":"pro"}]`, "search": "alice"},
		{"project_id": 1, "form": "contact"},
		{"project_id": 1, "filters": `[{"column":"plan","op":"=","value":"pro"}]`},
		{"project_id": 1, "form": "contact", "filters": `[]`},
		{"project_id": 1, "form": "contact", "filters": `[{"column":"nope","op":"=","value":"x"}]`},
		{"project_id": 1, "form": "gone", "filters": `[{"column":"plan","op":"=","value":"x"}]`},
		{"project_id": 1, "search": "a"},
	} {
		refused(t, cs, "archive_submissions", bad)
		refused(t, cs, "restore_submissions", bad)
	}

	if d := callAs[archived](t, cs, "archive_submissions", map[string]any{"project_id": 1, "ids": []string{"s2", "nope"}}); d.Archived != 1 {
		t.Fatalf("by ids archived %d", d.Archived)
	}
	// By filters: exactly the rows the table shows, past one page.
	if d := callAs[archived](t, cs, "archive_submissions", map[string]any{"project_id": 1, "form": "contact",
		"filters": `[{"column":"plan","op":"=","value":"pro"}]`}); d.Archived != 3 {
		t.Fatalf("by filters archived %d", d.Archived)
	}
	if got := ids(); !reflect.DeepEqual(got, []string{"s6"}) {
		t.Fatalf("left after filters = %v", got)
	}
	// The archived table holds them, newest first, with when each was archived.
	tab := callAs[submissionsTable](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact", "archived": true})
	if !reflect.DeepEqual(tab.IDs, []string{"s4", "s3"}) || tab.Matched != 4 || tab.Columns[1] != "Archived" || tab.Rows[0][1] == "" {
		t.Fatalf("archived table = %+v", tab)
	}
	// Restore by filters applies to the archived table.
	if d := callAs[restored](t, cs, "restore_submissions", map[string]any{"project_id": 1, "form": "contact",
		"filters": `[{"column":"plan","op":"=","value":"free"}]`}); d.Restored != 1 {
		t.Fatalf("by filters restored %d", d.Restored)
	}
	if got := ids(); !reflect.DeepEqual(got, []string{"s6", "s2"}) {
		t.Fatalf("active after restore = %v", got)
	}
	// By search: across forms, case-insensitive.
	if d := callAs[archived](t, cs, "archive_submissions", map[string]any{"project_id": 1, "search": "alice"}); d.Archived != 2 {
		t.Fatalf("by search archived %d", d.Archived)
	}
	if got := ids(); !reflect.DeepEqual(got, []string{"s2"}) {
		t.Fatalf("left after search = %v", got)
	}
	res, err := h.db.Run(context.Background(), `SELECT detail FROM audit_log WHERE action='submission.archive' ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	var details []string
	for _, r := range res.Rows {
		details = append(details, r[0])
	}
	// The selector's kind and the form, never the search text or the
	// filter values: they are usually the erased person's email.
	// The count is what was archived ("nope" matched nothing), not what was asked for.
	want := []string{"ids (1 archived)", "filters: contact (3 archived)", "search (2 archived)"}
	if !reflect.DeepEqual(details, want) {
		t.Fatalf("audit details = %q", details)
	}
	for _, d := range details {
		if strings.Contains(d, "alice") || strings.Contains(d, "pro") || strings.Contains(d, "plan") {
			t.Errorf("audit detail %q holds a search or filter value", d)
		}
	}
	// Custom SQL runs on the event files, which hold no submissions.
	if msg := refused(t, cs, "query", map[string]any{"sql": "select * from submissions"}); !strings.Contains(msg, "submissions") {
		t.Errorf("query refusal: %s", msg)
	}
}

func TestExportSubmissionsCSV(t *testing.T) {
	h := newBareHost(t)
	seed := newFormSeeder(t, h)
	seed.add("contact", "s1", map[string]string{"email": "a@x.io", "note": "line one\nline, two"}, nil)
	seed.add("contact", "s2", map[string]string{"email": "b@x.io"}, nil)
	seed.add("contact", "s3", map[string]string{"email": "c@x.io"}, nil)
	subs, err := readsql.Open(testDBPaths[h], 5*time.Second, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { subs.Close() })
	h.subs = subs
	mux := newTestRegistrar(t, h).rest

	get := func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec
	}
	rec := get("/api/projects/1/forms/contact/submissions.csv?sort=" + url.QueryEscape("email:asc"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != `attachment; filename="contact-submissions.csv"` {
		t.Errorf("Content-Disposition = %q", cd)
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Received", "email", "note"}; !reflect.DeepEqual(records[0], want) {
		t.Fatalf("header = %q", records[0])
	}
	if len(records) != 4 || records[1][1] != "a@x.io" || records[1][2] != "line one\nline, two" || records[3][1] != "c@x.io" {
		t.Fatalf("records = %q", records)
	}

	rec = get("/api/projects/1/forms/contact/submissions.csv?filters=" + url.QueryEscape(`[{"column":"email","op":"=","value":"b@x.io"}]`))
	records, err = csv.NewReader(rec.Body).ReadAll()
	if err != nil || len(records) != 2 || records[1][1] != "b@x.io" {
		t.Fatalf("filtered = %q, %v", records, err)
	}
	if rec := get("/api/projects/1/forms/nope/submissions.csv"); rec.Code != http.StatusNotFound {
		t.Errorf("unknown form: %d", rec.Code)
	}
	if rec := get("/api/projects/1/forms/contact/submissions.csv?filters=nope"); rec.Code != http.StatusBadRequest {
		t.Errorf("bad filters: %d", rec.Code)
	}
	// A cell starting like a formula is made inert, header cells too.
	for i, v := range []string{"=1+1", "+x", "-y", "@z", "\tt", "\rr", "plain", ""} {
		seed.add("inj", "i"+string(rune('0'+i)), map[string]string{"=sum": v}, nil)
	}
	rec = get("/api/projects/1/forms/inj/submissions.csv?sort=" + url.QueryEscape("Received:asc"))
	records, err = csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if records[0][1] != "'=sum" {
		t.Errorf("header cell = %q", records[0][1])
	}
	var cells []string
	for _, r := range records[1:] {
		cells = append(cells, r[1])
	}
	if want := []string{"'=1+1", "'+x", "'-y", "'@z", "'\tt", "'\rr", "plain", ""}; !reflect.DeepEqual(cells, want) {
		t.Errorf("cells = %q, want %q", cells, want)
	}

	// The JSON routes answer too.
	if rec := get("/api/projects/1/forms/contact/submissions?limit=1"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ids":["s3"]`) {
		t.Errorf("list route: %d %s", rec.Code, rec.Body)
	}
	if rec := get("/api/projects/1/forms/contact/submissions/s1"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"a@x.io"`) {
		t.Errorf("get route: %d %s", rec.Code, rec.Body)
	}
}

func TestListSubmissionsTimeout(t *testing.T) {
	h, cs := newTestHost(t)
	newFormSeeder(t, h).add("contact", "s1", map[string]string{"email": "a@x.io"}, nil)
	subs, err := readsql.Open(testDBPaths[h], time.Nanosecond, 1000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { subs.Close() })
	h.subs = subs
	if msg := refused(t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact"}); !strings.Contains(msg, "exceeded") {
		t.Errorf("timeout: %s", msg)
	}
}

// TestSubmissionsFieldsNamedLikeRefusedTables: a field named like a table
// readsql refuses (meta, dbstat, sqlite_*, pragma_*, any case) never
// reaches the SQL as a name, so its form lists, filters, sorts, counts,
// exports and deletes by filters like any other.
func TestSubmissionsFieldsNamedLikeRefusedTables(t *testing.T) {
	h, cs := newTestHost(t)
	seed := newFormSeeder(t, h)
	row := func(v string) map[string]string {
		return map[string]string{"meta": v, "Meta": "M" + v, "dbstat": "d" + v, "sqlite_x": "s" + v, "pragma_y": "p" + v}
	}
	seed.add("odd", "s1", row("1"), nil)
	seed.add("odd", "s2", row("2"), nil)
	seed.add("odd", "s3", row("3"), nil)
	args := func(kv ...any) map[string]any {
		m := map[string]any{"project_id": 1, "name": "odd"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}

	tab := callAs[submissionsTable](t, cs, "list_submissions", args())
	want := []string{"Received", "Meta", "dbstat", "meta (field)", "pragma_y", "sqlite_x"}
	if !reflect.DeepEqual(tab.Columns, want) {
		t.Fatalf("columns = %q, want %q", tab.Columns, want)
	}
	if !reflect.DeepEqual(tab.IDs, []string{"s3", "s2", "s1"}) || tab.Rows[0][1] != "M3" || tab.Rows[0][3] != "3" ||
		tab.Rows[0][5] != "s3" {
		t.Fatalf("table = %+v", tab)
	}
	tab = callAs[submissionsTable](t, cs, "list_submissions", args("filters", `[{"column":"meta (field)","op":"in","value":["1","2"]}]`,
		"sort", "dbstat:asc"))
	if !reflect.DeepEqual(tab.IDs, []string{"s1", "s2"}) || tab.Matched != 2 || tab.Total != 3 {
		t.Fatalf("filtered and sorted = %+v", tab)
	}
	tab = callAs[submissionsTable](t, cs, "list_submissions", args("distinct", "pragma_y"))
	if !reflect.DeepEqual(tab.Columns, []string{"value", "rows"}) || len(tab.Rows) != 3 {
		t.Fatalf("distinct = %+v", tab)
	}
	if msg := refused(t, cs, "list_submissions", args("sort", "nope:asc")); !strings.Contains(msg, "sqlite_x") {
		t.Errorf("unknown column refusal does not name the columns: %s", msg)
	}

	rec := httptest.NewRecorder()
	newTestRegistrar(t, h).rest.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/api/projects/1/forms/odd/submissions.csv?sort="+url.QueryEscape("sqlite_x:asc"), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("export: %d %s", rec.Code, rec.Body)
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil || !reflect.DeepEqual(records[0], want) || len(records) != 4 || records[1][5] != "s1" {
		t.Fatalf("export = %q, %v", records, err)
	}

	d := callAs[struct {
		Archived int `json:"archived"`
	}](t, cs, "archive_submissions", map[string]any{"project_id": 1, "form": "odd",
		"filters": `[{"column":"Meta","op":"=","value":"M2"}]`})
	if d.Archived != 1 {
		t.Fatalf("archived %d", d.Archived)
	}
	if tab := callAs[submissionsTable](t, cs, "list_submissions", args()); !reflect.DeepEqual(tab.IDs, []string{"s3", "s1"}) {
		t.Fatalf("left = %v", tab.IDs)
	}
}

// TestListFormsSeenFields: a form never seen counts every submission as new
// and has no seen_at; marking it seen up to a submission's time leaves the
// later ones new, and list_forms shows how far it was read.
func TestListFormsSeenFields(t *testing.T) {
	h, cs := newTestHost(t)
	r := newTestRegistrar(t, h)
	seed := newFormSeeder(t, h)
	seed.add("contact", "s1", map[string]string{"email": "a@x.io"}, nil)
	seed.add("contact", "s2", map[string]string{"email": "b@x.io"}, nil)
	first := seed.base.Add(time.Minute)

	f := listForms(t, cs, false)["contact"]
	if f.NewSubmissions != 2 || f.SeenAt != "" || f.Submissions != 2 {
		t.Fatalf("never seen = %+v", f)
	}
	rec := serveREST(t, r, "POST", "/api/projects/1/forms/contact/seen", `{"until":"`+first.Format(time.RFC3339)+`"}`)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"status":"seen"}` {
		t.Fatalf("POST seen = %d %s", rec.Code, rec.Body)
	}
	f = listForms(t, cs, false)["contact"]
	if f.NewSubmissions != 1 || f.SeenAt != first.Format(time.RFC3339) {
		t.Fatalf("after seen = %+v, want 1 new, seen_at %s", f, first.Format(time.RFC3339))
	}
	// seen_at only moves forward: an older page can't unread what a later one read.
	serveREST(t, r, "POST", "/api/projects/1/forms/contact/seen", `{"until":"`+first.Add(-time.Hour).Format(time.RFC3339)+`"}`)
	if f = listForms(t, cs, false)["contact"]; f.NewSubmissions != 1 || f.SeenAt != first.Format(time.RFC3339) {
		t.Fatalf("after an older until = %+v", f)
	}
	serveREST(t, r, "POST", "/api/projects/1/forms/contact/seen", `{"until":"`+seed.base.Add(time.Hour).Format(time.RFC3339)+`"}`)
	if f = listForms(t, cs, false)["contact"]; f.NewSubmissions != 0 {
		t.Fatalf("after reading all = %+v", f)
	}
}

func TestMarkFormSeenRefusals(t *testing.T) {
	h := newBareHost(t)
	r := newTestRegistrar(t, h)
	newFormSeeder(t, h).add("contact", "s1", map[string]string{"email": "a@x.io"}, nil)
	for _, c := range []struct {
		target, body string
		code         int
	}{
		{"/api/projects/1/forms/nope/seen", `{"until":"2026-10-08T10:00:00Z"}`, http.StatusNotFound},
		{"/api/projects/99/forms/contact/seen", `{"until":"2026-10-08T10:00:00Z"}`, http.StatusNotFound},
		{"/api/projects/1/forms/contact/seen", `{"until":"yesterday"}`, http.StatusBadRequest},
		{"/api/projects/1/forms/contact/seen", `{}`, http.StatusBadRequest},
	} {
		if rec := serveREST(t, r, "POST", c.target, c.body); rec.Code != c.code {
			t.Errorf("POST %s %s = %d %s, want %d", c.target, c.body, rec.Code, rec.Body, c.code)
		}
	}
}

// formOrder is the names list_forms answers, in order.
func formOrder(t *testing.T, cs *mcp.ClientSession, archived bool) []string {
	t.Helper()
	out := callAs[struct {
		Forms []listedForm `json:"forms"`
	}](t, cs, "list_forms", map[string]any{"project_id": 1, "archived": archived})
	names := []string{}
	for _, f := range out.Forms {
		names = append(names, f.Name)
	}
	return names
}

// create_form makes an approved form before any submission: 201 with the
// form as list_forms shows it, last in the order; its refusals are typed.
func TestCreateForm(t *testing.T) {
	h, cs := newTestHost(t)
	r := newTestRegistrar(t, h)
	seed := newFormSeeder(t, h)
	seed.add("contact", "s1", map[string]string{"email": "a@x.io"}, nil)
	callAs[okOut](t, cs, "update_project", map[string]any{"project_id": 1, "allowed_origins": []string{"https://example.com"}})

	rec := serveREST(t, r, "POST", "/api/projects/1/forms", `{"name":"signup","purpose":"Beta list",
		"expected_fields":["email","name","email"],"return_url":"https://example.com/thanks"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body)
	}
	var got listedForm
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "signup" || got.Status != "approved" || got.Purpose != "Beta list" ||
		got.ReturnURL != "https://example.com/thanks" || got.ApprovedAt == "" || got.DraftUntil != "" ||
		!reflect.DeepEqual(got.ExpectedFields, []string{"email", "name"}) ||
		!reflect.DeepEqual(got.Fields, []string{"email", "name"}) || got.Submissions != 0 || got.Archived {
		t.Fatalf("created = %+v", got)
	}
	if listed := listForms(t, cs, false)["signup"]; !reflect.DeepEqual(listed, got) {
		t.Errorf("list_forms = %+v, create answered %+v", listed, got)
	}
	// Over MCP too, with no purpose and no return_url; each new form comes last.
	created := callAs[listedForm](t, cs, "create_form", map[string]any{"project_id": 1, "name": "a-1_z",
		"expected_fields": []string{"msg"}})
	if created.Purpose != "" || created.ReturnURL != "" || created.Status != "approved" {
		t.Fatalf("created over MCP = %+v", created)
	}
	if got := formOrder(t, cs, false); !reflect.DeepEqual(got, []string{"contact", "signup", "a-1_z"}) {
		t.Errorf("order = %q", got)
	}
	// A submission to it keeps only the expected fields, as on any approved form.
	seed.add("signup", "s2", map[string]string{"email": "b@x.io", "extra": "x"}, nil)
	if f := listForms(t, cs, false)["signup"]; f.Submissions != 1 || !reflect.DeepEqual(f.Fields, []string{"email", "extra", "name"}) {
		t.Errorf("after a submission = %+v", f)
	}

	callAs[okOut](t, cs, "archive_form", map[string]any{"project_id": 1, "name": "contact"})
	for _, c := range []struct {
		why, body string
		want      int
	}{
		{"live name", `{"name":"signup","expected_fields":["email"]}`, http.StatusConflict},
		{"archived name", `{"name":"contact","expected_fields":["email"]}`, http.StatusConflict},
		{"uppercase name", `{"name":"Signup","expected_fields":["email"]}`, http.StatusBadRequest},
		{"empty name", `{"name":"","expected_fields":["email"]}`, http.StatusBadRequest},
		{"long name", `{"name":"` + strings.Repeat("a", 65) + `","expected_fields":["email"]}`, http.StatusBadRequest},
		{"slash in name", `{"name":"a/b","expected_fields":["email"]}`, http.StatusBadRequest},
		{"no fields", `{"name":"x1"}`, http.StatusBadRequest},
		{"empty fields", `{"name":"x2","expected_fields":[]}`, http.StatusBadRequest},
		{"reserved field", `{"name":"x3","expected_fields":["$email"]}`, http.StatusBadRequest},
		{"foreign return_url", `{"name":"x4","expected_fields":["email"],"return_url":"https://evil.example/"}`, http.StatusBadRequest},
		{"relative return_url", `{"name":"x5","expected_fields":["email"],"return_url":"/thanks"}`, http.StatusBadRequest},
	} {
		if rec := serveREST(t, r, "POST", "/api/projects/1/forms", c.body); rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.why, rec.Code, rec.Body, c.want)
		}
	}
	if rec := serveREST(t, r, "POST", "/api/projects/99/forms", `{"name":"x","expected_fields":["email"]}`); rec.Code != http.StatusNotFound {
		t.Errorf("unknown project: %d %s", rec.Code, rec.Body)
	}
	if got := formOrder(t, cs, false); !reflect.DeepEqual(got, []string{"signup", "a-1_z"}) {
		t.Errorf("refusals changed the forms: %q", got)
	}
}

// move_form places a live form first or after another; unknown and
// archived forms are refused, typed; a restore keeps the form's place.
func TestMoveForm(t *testing.T) {
	h, cs := newTestHost(t)
	r := newTestRegistrar(t, h)
	for _, name := range []string{"a", "b", "c", "d"} {
		callAs[listedForm](t, cs, "create_form", map[string]any{"project_id": 1, "name": name, "expected_fields": []string{"email"}})
	}
	move := func(name, after string) okOut {
		t.Helper()
		return callAs[okOut](t, cs, "move_form", map[string]any{"project_id": 1, "name": name, "after": after})
	}
	if out := move("c", ""); out.Status != "moved" {
		t.Fatalf("move = %+v", out)
	}
	if got := formOrder(t, cs, false); !reflect.DeepEqual(got, []string{"c", "a", "b", "d"}) {
		t.Fatalf("c first: %q", got)
	}
	move("c", "b")
	if got := formOrder(t, cs, false); !reflect.DeepEqual(got, []string{"a", "b", "c", "d"}) {
		t.Fatalf("c after b: %q", got)
	}
	move("a", "d")
	move("b", "b") // after itself: nothing moves
	if got := formOrder(t, cs, false); !reflect.DeepEqual(got, []string{"b", "c", "d", "a"}) {
		t.Fatalf("a after d: %q", got)
	}
	// Over REST, with the name in the path.
	if rec := serveREST(t, r, "POST", "/api/projects/1/forms/d/move", `{"after":""}`); rec.Code != http.StatusOK {
		t.Fatalf("REST move = %d %s", rec.Code, rec.Body)
	}
	if got := formOrder(t, cs, false); !reflect.DeepEqual(got, []string{"d", "b", "c", "a"}) {
		t.Fatalf("d first over REST: %q", got)
	}

	callAs[okOut](t, cs, "archive_form", map[string]any{"project_id": 1, "name": "c"})
	for _, c := range []struct {
		why, path, body string
		want            int
	}{
		{"unknown form", "/api/projects/1/forms/nope/move", `{"after":""}`, http.StatusNotFound},
		{"unknown after", "/api/projects/1/forms/a/move", `{"after":"nope"}`, http.StatusNotFound},
		{"archived form", "/api/projects/1/forms/c/move", `{"after":""}`, http.StatusBadRequest},
		{"archived after", "/api/projects/1/forms/a/move", `{"after":"c"}`, http.StatusBadRequest},
		{"unknown project", "/api/projects/99/forms/a/move", `{"after":""}`, http.StatusNotFound},
	} {
		if rec := serveREST(t, r, "POST", c.path, c.body); rec.Code != c.want {
			t.Errorf("%s: %d %s, want %d", c.why, rec.Code, rec.Body, c.want)
		}
	}
	if got := formOrder(t, cs, false); !reflect.DeepEqual(got, []string{"d", "b", "a"}) {
		t.Fatalf("refusals moved something: %q", got)
	}
	// A restore puts the form back where it was.
	callAs[okOut](t, cs, "restore_form", map[string]any{"project_id": 1, "name": "c"})
	if got := formOrder(t, cs, false); !reflect.DeepEqual(got, []string{"d", "b", "c", "a"}) {
		t.Fatalf("after restore: %q", got)
	}
}

// spamSeed seeds contact submissions s1..s4 and puts s2 in the archive and
// s3 and s4 in spam (s4 archived first, so spam keeps its archived_at).
func spamSeed(t *testing.T, h *host) *formSeeder {
	t.Helper()
	seed := newFormSeeder(t, h)
	for i, id := range []string{"s1", "s2", "s3", "s4"} {
		seed.add("contact", id, map[string]string{"email": id + "@x.io", "plan": []string{"pro", "free"}[i%2]}, nil)
	}
	ctx := context.Background()
	au := store.AuditEntry{Actor: "test", Subject: "project/1"}
	if _, err := seed.st.SetSubmissionsArchived(ctx, 1, []string{"s2", "s4"}, true, au); err != nil {
		t.Fatal(err)
	}
	if _, err := seed.st.SetSubmissionsSpam(ctx, 1, []string{"s3", "s4"}, true, au); err != nil {
		t.Fatal(err)
	}
	return seed
}

func TestListSubmissionsView(t *testing.T) {
	h, cs := newTestHost(t)
	spamSeed(t, h)
	ids := func(args map[string]any) []string {
		t.Helper()
		args["project_id"], args["name"] = 1, "contact"
		return callAs[submissionsTable](t, cs, "list_submissions", args).IDs
	}
	for _, c := range []struct {
		args map[string]any
		want []string
	}{
		{map[string]any{}, []string{"s1"}},
		{map[string]any{"view": "inbox"}, []string{"s1"}},
		{map[string]any{"view": "archived"}, []string{"s2"}},
		{map[string]any{"archived": true}, []string{"s2"}},
		{map[string]any{"view": "archived", "archived": true}, []string{"s2"}},
		{map[string]any{"view": "spam"}, []string{"s4", "s3"}},
	} {
		if got := ids(c.args); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%v = %v, want %v", c.args, got, c.want)
		}
	}
	// Disagreeing or unknown: refused.
	for _, bad := range []map[string]any{
		{"view": "spam", "archived": true},
		{"view": "inbox", "archived": true},
		{"view": "trash"},
	} {
		bad["project_id"], bad["name"] = 1, "contact"
		refused(t, cs, "list_submissions", bad)
	}
	// Over REST the disagreement is a 400.
	mux := newTestRegistrar(t, h).rest
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/1/forms/contact/submissions?view=spam&archived=true", nil))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("conflict status %d: %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/1/forms/contact/submissions?view=spam", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ids":["s4","s3"]`) {
		t.Errorf("spam view: %d %s", rec.Code, rec.Body)
	}
	// The CSV export takes the view too.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/projects/1/forms/contact/submissions.csv?view=spam", nil))
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil || len(records) != 3 {
		t.Fatalf("spam csv = %q, %v", records, err)
	}
	// The forms list counts the views.
	f := callAs[struct {
		Forms []struct {
			Submissions int `json:"submissions"`
			Archived    int `json:"archived_submissions"`
			Spam        int `json:"spam_submissions"`
		} `json:"forms"`
	}](t, cs, "list_forms", map[string]any{"project_id": 1}).Forms[0]
	if f.Submissions != 1 || f.Archived != 1 || f.Spam != 2 {
		t.Errorf("counts = %+v", f)
	}
}

func TestSpamMapKeyedByID(t *testing.T) {
	h, cs := newTestHost(t)
	spamSeed(t, h)
	type info struct {
		At    string   `json:"at"`
		By    string   `json:"by"`
		Score *float64 `json:"score"`
		Check string   `json:"check"`
	}
	type table struct {
		submissionsTable
		Spam map[string]info `json:"spam"`
	}
	// A pending row (check set, no spam_at) in the inbox is in the map too.
	if _, err := rawExec(h.ops.St, `UPDATE submissions SET spam_check='pending' WHERE id='s1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := rawExec(h.ops.St, `UPDATE submissions SET spam_by='ai', spam_score=0.93, spam_check='done' WHERE id='s3'`); err != nil {
		t.Fatal(err)
	}
	in := callAs[table](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact"})
	if len(in.Spam) != 1 || in.Spam["s1"].Check != "pending" || in.Spam["s1"].At != "" {
		t.Fatalf("inbox spam = %+v", in.Spam)
	}
	sp := callAs[table](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact", "view": "spam"})
	s3, s4 := sp.Spam["s3"], sp.Spam["s4"]
	if len(sp.Spam) != 2 || s3.At == "" || s3.By != "ai" || s3.Score == nil || *s3.Score != 0.93 || s3.Check != "done" ||
		s4.At == "" || s4.By != "user" || s4.Score != nil {
		t.Fatalf("spam view spam = %+v", sp.Spam)
	}
	// Only rows with something to say are in it.
	if _, ok := callAs[table](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact", "view": "archived"}).Spam["s2"]; ok {
		t.Error("a plain archived row is in the spam map")
	}
	// Omitted with distinct, as ids are.
	raw := textOf(callTool(t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact", "view": "spam", "distinct": "email"}))
	if strings.Contains(raw, `"spam"`) || strings.Contains(raw, `"ids"`) {
		t.Errorf("distinct answer carries spam or ids: %s", raw)
	}
	// get_submission and find_submissions carry the object.
	g := callAs[struct {
		Spam *info `json:"spam"`
	}](t, cs, "get_submission", map[string]any{"project_id": 1, "name": "contact", "id": "s3"})
	if g.Spam == nil || g.Spam.By != "ai" || g.Spam.Check != "done" || g.Spam.At == "" {
		t.Errorf("get_submission spam = %+v", g.Spam)
	}
	g = callAs[struct {
		Spam *info `json:"spam"`
	}](t, cs, "get_submission", map[string]any{"project_id": 1, "name": "contact", "id": "s2"})
	if g.Spam != nil {
		t.Errorf("plain submission has spam %+v", g.Spam)
	}
	f := callAs[struct {
		Submissions []struct {
			ID   string `json:"id"`
			Spam *info  `json:"spam"`
		} `json:"submissions"`
	}](t, cs, "find_submissions", map[string]any{"project_id": 1, "search": "s3@"})
	if len(f.Submissions) != 1 || f.Submissions[0].Spam == nil || f.Submissions[0].Spam.By != "ai" {
		t.Errorf("find_submissions = %+v", f.Submissions)
	}
}

func TestMarkSpamBySearch(t *testing.T) {
	h, cs := newTestHost(t)
	spamSeed(t, h)
	newFormSeeder(t, h).add("newsletter", "n1", map[string]string{"email": "s1@x.io"}, nil)
	type marked struct {
		Marked int `json:"marked"`
	}
	// Search matches every view and every form: s1 (inbox) and n1; the
	// spam ones are skipped by the store.
	if d := callAs[marked](t, cs, "mark_spam", map[string]any{"project_id": 1, "search": "@x.io"}); d.Marked != 3 {
		t.Fatalf("by search marked %d", d.Marked)
	}
	for _, c := range []struct {
		form, view string
		want       []string
	}{{"contact", "inbox", nil}, {"contact", "archived", nil}, {"contact", "spam", []string{"s4", "s3", "s2", "s1"}}, {"newsletter", "spam", []string{"n1"}}} {
		got := callAs[submissionsTable](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": c.form, "view": c.view}).IDs
		if !reflect.DeepEqual(got, c.want) && (len(got) != 0 || len(c.want) != 0) {
			t.Errorf("%s %s = %v, want %v", c.form, c.view, got, c.want)
		}
	}
	refused(t, cs, "mark_spam", map[string]any{"project_id": 1})
	refused(t, cs, "mark_spam", map[string]any{"project_id": 1, "ids": []string{"s1"}, "search": "x.io"})
	refused(t, cs, "mark_spam", map[string]any{"project_id": 1, "form": "contact", "filters": `[{"column":"plan","op":"=","value":"pro"}]`, "view": "trash"})
	res, err := h.db.Run(context.Background(), `SELECT detail FROM audit_log WHERE action='submission.spam' AND detail LIKE 'search%' ORDER BY rowid`)
	if err != nil || len(res.Rows) != 1 || res.Rows[0][0] != "search (3 spam)" {
		t.Fatalf("audit = %v, %v", res.Rows, err)
	}
}

func TestMarkNotSpamByIDs(t *testing.T) {
	h, cs := newTestHost(t)
	spamSeed(t, h)
	type unmarked struct {
		Unmarked int `json:"unmarked"`
	}
	if d := callAs[unmarked](t, cs, "mark_not_spam", map[string]any{"project_id": 1, "ids": []string{"s3", "s1", "nope"}}); d.Unmarked != 1 {
		t.Fatalf("by ids unmarked %d", d.Unmarked)
	}
	// Not spam lands in the inbox.
	if got := callAs[submissionsTable](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact"}).IDs; !reflect.DeepEqual(got, []string{"s3", "s1"}) {
		t.Fatalf("inbox = %v", got)
	}
	// form+filters defaults to the spam view for not spam, and to the inbox
	// for spam; view names another source.
	if d := callAs[unmarked](t, cs, "mark_not_spam", map[string]any{"project_id": 1, "form": "contact",
		"filters": `[{"column":"plan","op":"=","value":"free"}]`}); d.Unmarked != 1 {
		t.Fatalf("by filters unmarked %d", d.Unmarked)
	}
	type marked struct {
		Marked int `json:"marked"`
	}
	if d := callAs[marked](t, cs, "mark_spam", map[string]any{"project_id": 1, "form": "contact", "view": "archived",
		"filters": `[{"column":"plan","op":"=","value":"free"}]`}); d.Marked != 1 {
		t.Fatalf("by filters from archived marked %d", d.Marked)
	}
	if got := callAs[submissionsTable](t, cs, "list_submissions", map[string]any{"project_id": 1, "name": "contact", "view": "spam"}).IDs; !reflect.DeepEqual(got, []string{"s2"}) {
		t.Fatalf("spam = %v", got)
	}
	// view applies to form+filters only: archive from spam by filters, then
	// by ids ignoring view.
	if d := callAs[struct {
		Archived int `json:"archived"`
	}](t, cs, "archive_submissions", map[string]any{"project_id": 1, "form": "contact", "view": "spam",
		"filters": `[{"column":"plan","op":"=","value":"free"}]`}); d.Archived != 1 {
		t.Fatalf("archive from spam by filters = %d", d.Archived)
	}
	if d := callAs[struct {
		Restored int `json:"restored"`
	}](t, cs, "restore_submissions", map[string]any{"project_id": 1, "ids": []string{"s2"}, "view": "spam"}); d.Restored != 1 {
		t.Fatalf("restore by ids = %d", d.Restored)
	}
}

func TestUpdateProjectSpamFilter(t *testing.T) {
	h, cs := newTestHost(t)
	type proj struct {
		ProjectID  int64 `json:"project_id"`
		SpamFilter bool  `json:"spam_filter"`
	}
	list := func() map[int64]bool {
		t.Helper()
		m := map[int64]bool{}
		for _, p := range callAs[struct {
			Projects []proj `json:"projects"`
		}](t, cs, "list_projects", nil).Projects {
			m[p.ProjectID] = p.SpamFilter
		}
		return m
	}
	if got := list(); !got[1] || !got[2] {
		t.Fatalf("default = %v, want on", got)
	}
	callAs[okOut](t, cs, "update_project", map[string]any{"project_id": 1, "spam_filter": false})
	if got := list(); got[1] || !got[2] {
		t.Fatalf("after off = %v", got)
	}
	// Omitting it keeps it, whatever else changes.
	callAs[okOut](t, cs, "update_project", map[string]any{"project_id": 1, "name": "Blog 2"})
	if got := list(); got[1] {
		t.Fatalf("an unrelated update turned it on: %v", got)
	}
	callAs[okOut](t, cs, "update_project", map[string]any{"project_id": 1, "spam_filter": true})
	if got := list(); !got[1] {
		t.Fatalf("after on = %v", got)
	}
	// The registry snapshot the ingest path reads carries it.
	callAs[okOut](t, cs, "update_project", map[string]any{"project_id": 2, "spam_filter": false})
	if p := h.reg.Snapshot(context.Background()).Project(2); p == nil || p.SpamFilter {
		t.Fatalf("snapshot project 2 = %+v", p)
	}
}
