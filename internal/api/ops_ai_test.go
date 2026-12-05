package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/ai"
	"github.com/dmtrkzntsv/twillingate/internal/config"
	"github.com/modelcontextprotocol/go-sdk/auth"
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
		"spam filter on": {config.AIConfig{Mode: config.AIModeOpenRouter, Key: "sk-secret", Model: "m1", SpamFilter: true},
			AIStatus{Configured: true, SpamFilter: true, Mode: config.AIModeOpenRouter, Connected: true, Models: AIModels{Chat: "m1"}}},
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
		`{"configured":false,"spam_filter":false,"mode":null,"connected":false,"paused":false,"account":"","models":{"chat":"","decision":""},"last_error":""}`) {
		t.Errorf("unconfigured = %s", got)
	}
	h.aiStatus = func(context.Context) (AIStatus, error) {
		s := AIStatusFrom(config.AIConfig{Mode: config.AIModeOpenRouter, Model: "m1", DecisionModel: "d1", SpamFilter: true})
		s.LastError = "ai: endpoint returned HTTP 402"
		return s, nil
	}
	if got := textOf(callTool(t, cs, "ai_status", map[string]any{})); !jsonEqual(t, got,
		`{"configured":true,"spam_filter":true,"mode":"openrouter","connected":true,"paused":false,"account":"","models":{"chat":"m1","decision":"d1"},"last_error":"ai: endpoint returned HTTP 402"}`) {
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
		`{"configured":true,"spam_filter":false,"mode":"openrouter","connected":true,"paused":false,"account":"","models":{"chat":"m1","decision":"d1"},"last_error":""}`) {
		t.Errorf("from AI_DSN = %s", got)
	}
	h = newHandlerFixture(t, map[string]string{"AI_DSN": "openrouter://sk-or-secret@openrouter.ai?model=m1", "SPAM_FILTER": "on"})
	if got := get(h); !jsonEqual(t, got,
		`{"configured":true,"spam_filter":true,"mode":"openrouter","connected":true,"paused":false,"account":"","models":{"chat":"m1","decision":""},"last_error":""}`) {
		t.Errorf("from AI_DSN and SPAM_FILTER = %s", got)
	}
	h = newHandlerFixture(t, nil, WithAIStatus(func(context.Context) (AIStatus, error) {
		return AIStatus{Configured: true, Mode: config.AIModeCloud, Account: "ann@example.com"}, nil
	}))
	if got := get(h); !jsonEqual(t, got,
		`{"configured":true,"spam_filter":false,"mode":"cloud","connected":false,"paused":false,"account":"ann@example.com","models":{"chat":"","decision":""},"last_error":""}`) {
		t.Errorf("provider = %s", got)
	}
	h = newHandlerFixture(t, nil, WithAIStatus(func(context.Context) (AIStatus, error) {
		return AIStatus{Configured: true, SpamFilter: true, Mode: config.AIModeCloud, Connected: true, Paused: true, Account: "ann@example.com"}, nil
	}))
	if got := get(h); !jsonEqual(t, got,
		`{"configured":true,"spam_filter":true,"mode":"cloud","connected":true,"paused":true,"account":"ann@example.com","models":{"chat":"","decision":""},"last_error":""}`) {
		t.Errorf("paused = %s", got)
	}
}

// A connection that cannot be read fails GET /api/ai (a 500 the card
// offers to retry), never reading as not connected.
func TestAIStatusRouteReadError(t *testing.T) {
	h := newHandlerFixture(t, nil, WithAIStatus(func(context.Context) (AIStatus, error) {
		return AIStatus{}, errors.New("ai: reading the connection: disk I/O error")
	}))
	req := httptest.NewRequest("GET", "/api/ai", nil)
	req.Header.Set("Authorization", "Bearer ar_testtoken")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "connected") || strings.Contains(rec.Body.String(), "disk") {
		t.Errorf("GET /api/ai = %d %s, want a 500 with no status", rec.Code, rec.Body)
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

// fakeConnector records the connect calls and answers as told.
type fakeConnector struct {
	sub, returnTo, code, state, iss string
	disconnected                    int
	err                             error
}

func (f *fakeConnector) Start(_ context.Context, sub, returnTo string) (string, error) {
	f.sub, f.returnTo = sub, returnTo
	return "https://cloud.example/oauth/authorize?state=s", f.err
}

func (f *fakeConnector) Finish(_ context.Context, sub, code, state, iss string) (string, error) {
	f.sub, f.code, f.state, f.iss = sub, code, state, iss
	return "/projects/1/settings", f.err
}

func (f *fakeConnector) Disconnect(context.Context) error { f.disconnected++; return f.err }

func postAI(t *testing.T, h http.Handler, path, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer ar_testtoken")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// cloudConsole is the REST routes behind a bearer that names the cloud
// account sub, as an oauth:// console's JWT does.
func cloudConsole(t *testing.T, fc AIConnector, sub string) http.Handler {
	t.Helper()
	h := newBareHost(t)
	h.aiConnect = fc
	r := newTestRegistrar(t, h)
	verify := func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
		return &auth.TokenInfo{UserID: sub, Expiration: time.Now().Add(time.Hour)}, nil
	}
	return auth.RequireBearerToken(verify, nil)(r.rest)
}

// The connect routes hand the caller's sub to the connection and answer
// its refusals 400, 409 and 504.
func TestAIConnectRoutes(t *testing.T) {
	fc := &fakeConnector{}
	h := cloudConsole(t, fc, "acct-1")
	code, body := postAI(t, h, "/api/ai/connect", `{"return_to":"/projects/1/settings"}`)
	if code != 200 || !jsonEqual(t, body, `{"authorize_url":"https://cloud.example/oauth/authorize?state=s"}`) {
		t.Fatalf("connect = %d %s", code, body)
	}
	if fc.sub != "acct-1" || fc.returnTo != "/projects/1/settings" {
		t.Errorf("start got sub %q return_to %q", fc.sub, fc.returnTo)
	}
	code, body = postAI(t, h, "/api/ai/connect/finish", `{"code":"c1","state":"s1","iss":"https://cloud.example"}`)
	if code != 200 || !jsonEqual(t, body, `{"return_to":"/projects/1/settings"}`) {
		t.Fatalf("finish = %d %s", code, body)
	}
	if fc.code != "c1" || fc.state != "s1" || fc.iss != "https://cloud.example" || fc.sub != "acct-1" {
		t.Errorf("finish got %+v", fc)
	}
	if code, body := postAI(t, h, "/api/ai/disconnect", `{}`); code != 200 || fc.disconnected != 1 {
		t.Fatalf("disconnect = %d %s", code, body)
	}
	for _, tc := range []struct {
		err  error
		want int
	}{
		{ai.ErrInvalid, 400}, {ai.ErrConflict, 409}, {ai.ErrUnavailable, 504},
	} {
		fc.err = fmt.Errorf("wrapped: %w", tc.err)
		if code, body := postAI(t, h, "/api/ai/connect/finish", `{"code":"c","state":"s"}`); code != tc.want {
			t.Errorf("%v: finish = %d %s, want %d", tc.err, code, body, tc.want)
		}
	}
}

// A static or API token names no person: it cannot connect (or finish),
// though it can disconnect.
func TestAIConnectRefusesAStaticToken(t *testing.T) {
	fc := &fakeConnector{}
	h := newHandlerFixture(t, nil, WithAIConnect(fc))
	for path, req := range map[string]string{
		"/api/ai/connect":        `{"return_to":"/"}`,
		"/api/ai/connect/finish": `{"code":"c","state":"s"}`,
	} {
		code, body := postAI(t, h, path, req)
		if code != 400 || !strings.Contains(body, "static or API token") {
			t.Errorf("%s = %d %s, want 400 naming the token", path, code, body)
		}
	}
	if fc.sub != "" || fc.code != "" {
		t.Errorf("the connection was called: %+v", fc)
	}
	if code, body := postAI(t, h, "/api/ai/disconnect", `{}`); code != 200 {
		t.Errorf("disconnect = %d %s", code, body)
	}
}

// Without a cloud connection (AI off, or openrouter://) the routes refuse.
func TestAIConnectRoutesRefuseWithoutTheCloud(t *testing.T) {
	h := newHandlerFixture(t, nil)
	for _, path := range []string{"/api/ai/connect", "/api/ai/connect/finish", "/api/ai/disconnect"} {
		if code, body := postAI(t, h, path, `{}`); code != 400 || !strings.Contains(body, "twillingate://") {
			t.Errorf("%s = %d %s, want 400 naming twillingate://", path, code, body)
		}
	}
}

// Every connect route passes the connection's refusals on, and an error of
// its own is an internal one; a context with no signed-in caller has no sub.
func TestAIConnectRefusals(t *testing.T) {
	fc := &fakeConnector{err: fmt.Errorf("wrapped: %w", ai.ErrUnavailable)}
	h := cloudConsole(t, fc, "acct-1")
	if code, body := postAI(t, h, "/api/ai/connect", `{"return_to":"/"}`); code != 504 {
		t.Errorf("connect = %d %s, want 504", code, body)
	}
	fc.err = fmt.Errorf("wrapped: %w", ai.ErrConflict)
	if code, body := postAI(t, h, "/api/ai/disconnect", `{}`); code != 409 {
		t.Errorf("disconnect = %d %s, want 409", code, body)
	}
	fc.err = fmt.Errorf("disk on fire")
	if code, body := postAI(t, h, "/api/ai/disconnect", `{}`); code != 500 || strings.Contains(body, "fire") {
		t.Errorf("disconnect = %d %s, want a plain 500", code, body)
	}
	if got := caller(context.Background()); got != "" {
		t.Errorf("caller with no token = %q", got)
	}
	// A bearer with no sub cannot connect either.
	if code, body := postAI(t, cloudConsole(t, fc, ""), "/api/ai/connect", `{"return_to":"/"}`); code != 400 {
		t.Errorf("no sub: connect = %d %s, want 400", code, body)
	}
}

// fakeHandoff records the handoff posts and answers as told.
type fakeHandoff struct {
	calls                int
	sub, code, liveGrant string
	installed            bool
	err                  error
}

func (f *fakeHandoff) Handoff(_ context.Context, sub, code, liveGrant string) (bool, error) {
	f.calls++
	f.sub, f.code, f.liveGrant = sub, code, liveGrant
	return f.installed, f.err
}

// handoffConsole is the REST routes behind a bearer naming the cloud
// account sub, with hf taking handoffs (nil: SPAM_FILTER off, or AI not
// through the cloud).
func handoffConsole(t *testing.T, hf AIHandoffer, sub string) http.Handler {
	t.Helper()
	h := newBareHost(t)
	h.aiHandoff = hf
	r := newTestRegistrar(t, h)
	verify := func(context.Context, string, *http.Request) (*auth.TokenInfo, error) {
		return &auth.TokenInfo{UserID: sub, Expiration: time.Now().Add(time.Hour)}, nil
	}
	return auth.RequireBearerToken(verify, nil)(r.rest)
}

// POST /api/ai/handoff hands the caller's sub, the code and the live grant
// on: 200 with the account once installed, 204 with no body when declined,
// and the refusals 400, 409 and 504.
func TestAIHandoffRoute(t *testing.T) {
	hf := &fakeHandoff{installed: true}
	h := handoffConsole(t, hf, "acct-1")
	code, body := postAI(t, h, "/api/ai/handoff", `{"code":"hc-1","live_grant":"grant-7"}`)
	if code != 200 || !jsonEqual(t, body, `{"connected":true,"account":"acct-1"}`) {
		t.Fatalf("handoff = %d %s", code, body)
	}
	if hf.sub != "acct-1" || hf.code != "hc-1" || hf.liveGrant != "grant-7" {
		t.Errorf("handoff got %+v", hf)
	}
	hf.installed = false
	if code, body := postAI(t, h, "/api/ai/handoff", `{"code":"hc-2","live_grant":""}`); code != 204 || body != "" {
		t.Fatalf("declined = %d %q, want 204 with no body", code, body)
	}
	if code, body := postAI(t, h, "/api/ai/handoff", `{"code":"hc-3"}`); code != 204 || hf.liveGrant != "" {
		t.Fatalf("no live grant = %d %s (%q)", code, body, hf.liveGrant)
	}
	for _, tc := range []struct {
		err  error
		want int
	}{
		{ai.ErrInvalid, 400}, {ai.ErrConflict, 409}, {ai.ErrUnavailable, 504},
	} {
		hf.err = fmt.Errorf("wrapped: %w", tc.err)
		if code, body := postAI(t, h, "/api/ai/handoff", `{"code":"c"}`); code != tc.want {
			t.Errorf("%v: handoff = %d %s, want %d", tc.err, code, body, tc.want)
		}
	}
	hf.err = errors.New("disk on fire")
	if code, body := postAI(t, h, "/api/ai/handoff", `{"code":"c"}`); code != 500 || strings.Contains(body, "fire") {
		t.Errorf("handoff = %d %s, want a plain 500", code, body)
	}
	if code, _ := postAI(t, h, "/api/ai/handoff", `{"code":"c","extra":1}`); code != 400 {
		t.Errorf("an unknown field = %d, want 400", code)
	}
}

// A static or API token, or a bearer naming nobody, is refused before
// anything else; with no handoff taken (SPAM_FILTER off, AI not through
// the cloud) a signed-in account gets 204 and nothing happens.
func TestAIHandoffRefusalsAndOff(t *testing.T) {
	hf := &fakeHandoff{installed: true}
	h := newHandlerFixture(t, nil, WithAIHandoff(hf))
	if code, body := postAI(t, h, "/api/ai/handoff", `{"code":"c"}`); code != 400 || !strings.Contains(body, "static or API token") {
		t.Errorf("static token = %d %s, want 400 naming the token", code, body)
	}
	if code, _ := postAI(t, handoffConsole(t, hf, ""), "/api/ai/handoff", `{"code":"c"}`); code != 400 {
		t.Errorf("no sub = %d, want 400", code)
	}
	if hf.calls != 0 {
		t.Errorf("the handoff was taken %d times", hf.calls)
	}
	if code, body := postAI(t, handoffConsole(t, nil, "acct-1"), "/api/ai/handoff", `{"code":"c"}`); code != 204 || body != "" {
		t.Errorf("no handoff taken = %d %q, want 204", code, body)
	}
	if code, body := postAI(t, newHandlerFixture(t, nil), "/api/ai/handoff", `{"code":"c"}`); code != 400 {
		t.Errorf("static token, nothing taken = %d %s, want 400", code, body)
	}
}
