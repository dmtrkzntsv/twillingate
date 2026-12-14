package api

import (
	"strings"
	"testing"
)

// ---- rangeOf() branches not reached via the happy-path
// *Overview/*Breakdown tests ----

func TestCheckRangeRejectsBadDates(t *testing.T) {
	_, cs := newTestHost(t)
	for _, bad := range []map[string]any{
		{"project_id": 1, "from": "not-a-date", "to": "2026-08-31"},
		{"project_id": 1, "from": "2026-08-01", "to": "8/31/2026"},
		{"project_id": 1, "from": "2026-02-30", "to": "2026-03-01"}, // no such day
	} {
		res := callTool(t, cs, "views_overview", bad)
		if !res.IsError || !strings.Contains(textOf(res), "YYYY-MM-DD") {
			t.Errorf("bad range %v = %v %s, want the YYYY-MM-DD refusal", bad, res.IsError, textOf(res))
		}
	}
}

// ---- ops_manage.go: error branches and the skip_key path ----

func TestCreateProjectSkipKey(t *testing.T) {
	_, cs := newTestHost(t)
	res := callTool(t, cs, "create_project", map[string]any{
		"name": "No Key", "skip_key": true})
	if res.IsError {
		t.Fatalf("error: %s", textOf(res))
	}
	out := textOf(res)
	if strings.Contains(out, `"key"`) || strings.Contains(out, "script.js") {
		t.Errorf("skip_key:true still returned a key/snippet: %s", out)
	}
	list := callTool(t, cs, "list_ingest_keys", map[string]any{"project_id": projectIDOf(t, res)})
	if strings.Contains(textOf(list), "default") {
		t.Errorf("skip_key:true still issued a key: %s", textOf(list))
	}
}

// identity was a project field until migration 017; sending it now is an
// unknown field, refused like any other.
func TestCreateProjectToolRejectsIdentity(t *testing.T) {
	_, cs := newTestHost(t)
	res := callTool(t, cs, "create_project", map[string]any{
		"name": "bad", "identity": "identified"})
	if !res.IsError {
		t.Fatal("create_project accepted the removed identity field")
	}
	res = callTool(t, cs, "update_project", map[string]any{
		"project_id": 1, "identity": "identified"})
	if !res.IsError {
		t.Fatal("update_project accepted the removed identity field")
	}
}

// Project-scoped tools answer an unknown id with the valid ones listed
// (the recoverable form a model can act on), whichever layer noticed the
// miss: archive and restore learn it from the store, update_project and
// issue_ingest_key from manage. None reports the call as done or
// surfaces an opaque error.
func TestProjectToolsUnknownID(t *testing.T) {
	_, cs := newTestHost(t)
	for tool, args := range map[string]map[string]any{
		"archive_project":  {"project_id": 99},
		"restore_project":  {"project_id": 99},
		"update_project":   {"project_id": 99, "name": "x"},
		"issue_ingest_key": {"project_id": 99, "label": "web"},
	} {
		res := callTool(t, cs, tool, args)
		if msg := textOf(res); !res.IsError || !strings.Contains(msg, "unknown project 99; valid projects: 1 (blog), 2 (docs)") {
			t.Errorf("%s = %v %q, want an error listing the valid ids and names", tool, res.IsError, msg)
		}
	}
}

func TestDisableEnableKeyToolsUnknownKey(t *testing.T) {
	_, cs := newTestHost(t)
	if res := callTool(t, cs, "disable_ingest_key", map[string]any{
		"project_id": 1, "label": "ghost"}); !res.IsError {
		t.Fatal("disable of unknown key accepted")
	}
	if res := callTool(t, cs, "enable_ingest_key", map[string]any{
		"project_id": 1, "label": "ghost"}); !res.IsError {
		t.Fatal("enable of unknown key accepted")
	}
}

func TestListKeysFilterAndUnfiltered(t *testing.T) {
	_, cs := newTestHost(t)
	if res := callTool(t, cs, "issue_ingest_key", map[string]any{
		"project_id": 1, "label": "web"}); res.IsError {
		t.Fatalf("seed key: %s", textOf(res))
	}
	if res := callTool(t, cs, "issue_ingest_key", map[string]any{
		"project_id": 2, "label": "web"}); res.IsError {
		t.Fatalf("seed key: %s", textOf(res))
	}

	filtered := textOf(callTool(t, cs, "list_ingest_keys", map[string]any{"project_id": 1}))
	if !strings.Contains(filtered, `"project_id":1`) || strings.Contains(filtered, `"project_id":2`) {
		t.Errorf("project filter not applied: %s", filtered)
	}

	all := textOf(callTool(t, cs, "list_ingest_keys", nil))
	if !strings.Contains(all, `"project_id":1`) || !strings.Contains(all, `"project_id":2`) {
		t.Errorf("unfiltered list missing a project: %s", all)
	}
}

func TestListKeysPropagatesStoreError(t *testing.T) {
	h, cs := newTestHost(t)
	// manage.Store has no Close; the test reaches the real store's.
	if err := h.ops.St.(interface{ Close() error }).Close(); err != nil {
		t.Fatal(err)
	}
	res := callTool(t, cs, "list_ingest_keys", nil)
	if !res.IsError {
		t.Fatal("list_ingest_keys on a closed store returned no error")
	}
}

// ---- ops_product.go: kind/surface validation and the event filter ----

func TestIdentitiesRejectsBadKind(t *testing.T) {
	_, cs := newTestHost(t)
	res := callTool(t, cs, "identities", map[string]any{
		"project_id": 1, "kind": "robot", "from": "2026-08-01", "to": "2026-08-31"})
	if !res.IsError {
		t.Fatal("bad kind accepted")
	}
}

func TestIdentitiesGroupKind(t *testing.T) {
	_, cs := newTestHost(t)
	res := callTool(t, cs, "identities", map[string]any{
		"project_id": 1, "kind": "group", "from": "2026-08-01", "to": "2026-08-31"})
	if res.IsError {
		t.Fatalf("error: %s", textOf(res))
	}
	out := textOf(res)
	if !strings.Contains(out, "g1") || !strings.Contains(out, "Acme Inc") {
		t.Errorf("group identity missing: %s", out)
	}
	// A group's users are its distinct members: u1 for g1.
	if !strings.Contains(out, `["g1","Acme Inc","1","1","0","1"]`) {
		t.Errorf("g1 row: %s", out)
	}
}

func TestProductEventsFiltersByEventName(t *testing.T) {
	_, cs := newTestHost(t)
	res := callTool(t, cs, "product_events", map[string]any{
		"project_id": 1, "from": "2026-08-01", "to": "2026-08-31", "event": "signup"})
	if res.IsError {
		t.Fatalf("error: %s", textOf(res))
	}
	if out := textOf(res); !strings.Contains(out, "signup") {
		t.Errorf("event filter dropped the row: %s", out)
	}
	// a name with no matching rows must succeed with an empty table, not error
	res = callTool(t, cs, "product_events", map[string]any{
		"project_id": 1, "from": "2026-08-01", "to": "2026-08-31", "event": "no-such-event"})
	if res.IsError {
		t.Fatalf("unmatched event name errored: %s", textOf(res))
	}
}
