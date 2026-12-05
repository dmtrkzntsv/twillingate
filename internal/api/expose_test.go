package api

import (
	"context"
	"testing"
)

func TestActorContext(t *testing.T) {
	if got := actorFrom(context.Background()); got != "unknown" {
		t.Errorf("unset actor = %q", got)
	}
	if got := actorFrom(withActor(context.Background(), "api")); got != "api" {
		t.Errorf("actor = %q", got)
	}
}

// TestEveryToolChoosesATransport: an operation is on both transports, or
// on the MCP-only or REST-only list, and routes are unique. A new
// operation must decide.
func TestEveryToolChoosesATransport(t *testing.T) {
	h, cs := newTestHost(t)
	r := newTestRegistrar(t, h)
	mcpOnly := map[string]bool{"integration_guide": true, "reporting_guide": true}
	restOnly := map[string]bool{"view": true, "create_widget_share": true, "widget_share_image": true, // the web app's own selection, upload and picture
		"export_submissions": true,                           // a CSV download
		"preview_widget":     true,                           // the console editor's Run query
		"widget_stream":      true,                           // the console's dashboard load, as Server-Sent Events
		"mark_form_seen":     true, "project_activity": true, // the console's own read mark and badges
		"event_names": true,                                                   // the Settings → Events tab's event list
		"ai_connect":  true, "ai_connect_finish": true, "ai_disconnect": true, // the console's browser connect flow
		"ai_handoff": true, // the console's own sign-in hands the AI grant over
	}
	seen := map[string]string{}
	tools := 0
	for _, s := range r.specs {
		if s.RESTOnly != restOnly[s.Name] {
			t.Errorf("operation %s: REST-only is %v, the list says %v", s.Name, s.RESTOnly, restOnly[s.Name])
		}
		if !s.RESTOnly {
			tools++
		}
		if s.Method == "" {
			if !mcpOnly[s.Name] {
				t.Errorf("tool %s has no REST route and is not MCP-only", s.Name)
			}
			continue
		}
		if mcpOnly[s.Name] {
			t.Errorf("tool %s is MCP-only but has route %s %s", s.Name, s.Method, s.Path)
		}
		key := s.Method + " " + s.Path
		if other, dup := seen[key]; dup {
			t.Errorf("%s and %s share route %s", s.Name, other, key)
		}
		seen[key] = s.Name
	}
	if tools != 85 {
		t.Errorf("registered %d tools, want 85", tools)
	}
	listed, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Tools) != tools {
		t.Errorf("MCP lists %d tools, the registrar %d", len(listed.Tools), tools)
	}
	for _, tool := range listed.Tools {
		if restOnly[tool.Name] {
			t.Errorf("REST-only %s is listed as an MCP tool", tool.Name)
		}
	}
}
