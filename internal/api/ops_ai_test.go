package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dmtrkzntsv/twillingate/internal/config"
)

// The instance's AI state from AI_DSN: off, OpenRouter with its own key
// (always connected, no account), or the cloud (not connected until a
// connection exists).
func TestAIStatusFromConfig(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg  config.AIConfig
		want AIStatus
	}{
		"off": {config.AIConfig{}, AIStatus{}},
		"openrouter": {config.AIConfig{Mode: config.AIModeOpenRouter, Key: "sk-secret", Model: "m1", DecisionModel: "d1"},
			AIStatus{Configured: true, Mode: config.AIModeOpenRouter, Connected: true, Models: AIModels{Chat: "m1", Decision: "d1"}}},
		"cloud": {config.AIConfig{Mode: config.AIModeCloud, DecisionModel: "d1"},
			AIStatus{Configured: true, Mode: config.AIModeCloud, Models: AIModels{Decision: "d1"}}},
	} {
		if got := AIStatusFrom(tc.cfg); got != tc.want {
			t.Errorf("%s: %+v, want %+v", name, got, tc.want)
		}
	}
}

// ai_status answers the provider's status, mode null when AI is off.
func TestAIStatusTool(t *testing.T) {
	h, cs := newTestHost(t)
	if got := textOf(callTool(t, cs, "ai_status", map[string]any{})); !jsonEqual(t, got,
		`{"configured":false,"mode":null,"connected":false,"account":"","models":{"chat":"","decision":""},"last_error":""}`) {
		t.Errorf("unconfigured = %s", got)
	}
	h.aiStatus = func(context.Context) AIStatus {
		s := AIStatusFrom(config.AIConfig{Mode: config.AIModeOpenRouter, Model: "m1", DecisionModel: "d1"})
		s.LastError = "ai: endpoint returned HTTP 402"
		return s
	}
	if got := textOf(callTool(t, cs, "ai_status", map[string]any{})); !jsonEqual(t, got,
		`{"configured":true,"mode":"openrouter","connected":true,"account":"","models":{"chat":"m1","decision":"d1"},"last_error":"ai: endpoint returned HTTP 402"}`) {
		t.Errorf("openrouter = %s", got)
	}
}

// GET /api/ai: by default from AI_DSN, never the key; WithAIStatus
// replaces the provider.
func TestAIStatusRoute(t *testing.T) {
	get := func(h http.Handler) string {
		t.Helper()
		req := httptest.NewRequest("GET", "/api/ai", nil)
		req.Header.Set("Authorization", "Bearer ar_testtoken")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/ai = %d %s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	h := newHandlerFixture(t, map[string]string{"AI_DSN": "openrouter://sk-or-secret@openrouter.ai?model=m1&decision_model=d1"})
	if got := get(h); !jsonEqual(t, got,
		`{"configured":true,"mode":"openrouter","connected":true,"account":"","models":{"chat":"m1","decision":"d1"},"last_error":""}`) {
		t.Errorf("from AI_DSN = %s", got)
	}
	h = newHandlerFixture(t, nil, WithAIStatus(func(context.Context) AIStatus {
		return AIStatus{Configured: true, Mode: config.AIModeCloud, Account: "ann@example.com"}
	}))
	if got := get(h); !jsonEqual(t, got,
		`{"configured":true,"mode":"cloud","connected":false,"account":"ann@example.com","models":{"chat":"","decision":""},"last_error":""}`) {
		t.Errorf("provider = %s", got)
	}
}

// jsonEqual compares two JSON documents by value.
func jsonEqual(t *testing.T, got, want string) bool {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("%s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	gb, _ := json.Marshal(g)
	wb, _ := json.Marshal(w)
	return string(gb) == string(wb)
}
