package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dmtrkzntsv/twillingate/internal/config"
)

// upstream is a fake chat completions and decisions server. handle answers
// each request in turn; it records each body and Authorization header.
type upstream struct {
	*httptest.Server
	n     atomic.Int32
	mu    sync.Mutex
	bods  []map[string]any
	auths []string
}

func (u *upstream) body(i int) map[string]any {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.bods[i]
}

func (u *upstream) auth(i int) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.auths[i]
}

func newUpstream(t *testing.T, handle func(n int, w http.ResponseWriter, body map[string]any)) *upstream {
	t.Helper()
	u := &upstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(u.n.Add(1))
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		u.mu.Lock()
		u.bods = append(u.bods, body)
		u.auths = append(u.auths, r.Header.Get("Authorization"))
		u.mu.Unlock()
		handle(n, w, body)
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *upstream) cfg() config.AIConfig {
	return config.AIConfig{Mode: "openrouter", Key: "k",
		ChatURL: u.URL + "/api/v1/chat/completions", DecisionsURL: u.URL + "/api/alpha/decisions",
		Model: "m1", DecisionModel: "d1", JSONSchema: true, Insecure: true}
}

func chatOK(w http.ResponseWriter, content string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"model":   "m1-2026",
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}}},
	})
}

func fail(w http.ResponseWriter, status int, errObj map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": errObj})
}

var schema = json.RawMessage(`{"type":"object","properties":{"spam_probability":{"type":"number"}},"required":["spam_probability"],"additionalProperties":false}`)

func TestCompleteSendsTheRequest(t *testing.T) {
	u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) { chatOK(w, `{"spam_probability":0.1}`) })
	c := New(u.cfg(), StaticToken("k"), nil)
	resp, err := c.Complete(context.Background(), ChatRequest{System: "sys", User: "usr", Schema: schema})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Content != `{"spam_probability":0.1}` || resp.Model != "m1-2026" {
		t.Errorf("resp = %+v", resp)
	}
	b := u.body(0)
	if b["model"] != "m1" {
		t.Errorf("model = %v", b["model"])
	}
	if mt, _ := b["max_tokens"].(float64); mt <= 0 {
		t.Errorf("max_tokens = %v, want it always set", b["max_tokens"])
	}
	msgs, _ := b["messages"].([]any)
	if len(msgs) != 2 || msgs[0].(map[string]any)["role"] != "system" || msgs[0].(map[string]any)["content"] != "sys" ||
		msgs[1].(map[string]any)["role"] != "user" || msgs[1].(map[string]any)["content"] != "usr" {
		t.Errorf("messages = %v", msgs)
	}
	rf, _ := b["response_format"].(map[string]any)
	js, _ := rf["json_schema"].(map[string]any)
	if rf["type"] != "json_schema" || js["strict"] != true || js["name"] == "" || js["schema"] == nil {
		t.Errorf("response_format = %v", rf)
	}
}

func TestCompleteMaxTokens(t *testing.T) {
	u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) { chatOK(w, "x") })
	c := New(u.cfg(), StaticToken("k"), nil)
	if _, err := c.Complete(context.Background(), ChatRequest{User: "u", MaxTokens: 77}); err != nil {
		t.Fatal(err)
	}
	if u.body(0)["max_tokens"] != float64(77) {
		t.Errorf("max_tokens = %v", u.body(0)["max_tokens"])
	}
	if _, ok := u.body(0)["response_format"]; ok {
		t.Error("response_format sent without a schema")
	}
}

func TestCompleteJSONOffSendsNoSchema(t *testing.T) {
	u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) { chatOK(w, "x") })
	cfg := u.cfg()
	cfg.JSONSchema = false
	if _, err := New(cfg, StaticToken("k"), nil).Complete(context.Background(), ChatRequest{User: "u", Schema: schema}); err != nil {
		t.Fatal(err)
	}
	if _, ok := u.body(0)["response_format"]; ok {
		t.Error("response_format sent with json=0")
	}
}

func TestCompleteSendsSchemaAndRetriesOnlyOnSchemaError(t *testing.T) {
	t.Run("schema refusal: retried without, and off from then on", func(t *testing.T) {
		u := newUpstream(t, func(n int, w http.ResponseWriter, body map[string]any) {
			if _, has := body["response_format"]; has {
				fail(w, 400, map[string]any{"code": 400, "message": "Provider returned error",
					"metadata": map[string]any{"raw": `{"error":{"message":"This model does not support Response_Format of type json_schema"}}`}})
				return
			}
			chatOK(w, "ok")
		})
		c := New(u.cfg(), StaticToken("k"), nil)
		resp, err := c.Complete(context.Background(), ChatRequest{User: "u", Schema: schema})
		if err != nil || resp.Content != "ok" {
			t.Fatalf("resp, err = %+v, %v", resp, err)
		}
		if got := u.n.Load(); got != 2 {
			t.Fatalf("requests = %d, want 2", got)
		}
		if _, has := u.body(1)["response_format"]; has {
			t.Error("retry still carried the schema")
		}
		if _, err := c.Complete(context.Background(), ChatRequest{User: "u", Schema: schema}); err != nil {
			t.Fatal(err)
		}
		if got := u.n.Load(); got != 3 {
			t.Errorf("requests = %d, want 3: schemas stay off after a refusal", got)
		}
	})
	for name, errObj := range map[string]map[string]any{
		"message":       {"message": "Invalid parameter: 'response_format' is not supported with this model.", "type": "invalid_request_error"},
		"type":          {"message": "bad", "type": "structured_outputs_unsupported"},
		"string code":   {"message": "bad", "code": "json_schema_not_supported"},
		"error_type":    {"message": "Provider returned error", "code": 400, "metadata": map[string]any{"error_type": "structured_output_unsupported"}},
		"raw as object": {"message": "Provider returned error", "code": 400, "metadata": map[string]any{"raw": map[string]any{"detail": "json_schema unsupported"}}},
	} {
		t.Run("matches on "+name, func(t *testing.T) {
			u := newUpstream(t, func(n int, w http.ResponseWriter, _ map[string]any) {
				if n == 1 {
					fail(w, 400, errObj)
					return
				}
				chatOK(w, "ok")
			})
			if _, err := New(u.cfg(), StaticToken("k"), nil).Complete(context.Background(), ChatRequest{User: "u", Schema: schema}); err != nil {
				t.Fatal(err)
			}
			if u.n.Load() != 2 {
				t.Errorf("requests = %d, want 2", u.n.Load())
			}
		})
	}
	t.Run("any other 400 is an error and schemas stay on", func(t *testing.T) {
		u := newUpstream(t, func(n int, w http.ResponseWriter, _ map[string]any) {
			if n == 1 {
				fail(w, 400, map[string]any{"code": 400, "message": "max_tokens is too large", "type": "invalid_request_error"})
				return
			}
			chatOK(w, "ok")
		})
		c := New(u.cfg(), StaticToken("k"), nil)
		_, err := c.Complete(context.Background(), ChatRequest{User: "u", Schema: schema})
		var he *HTTPError
		if !errors.As(err, &he) || he.Status != 400 || he.Type != "invalid_request_error" {
			t.Fatalf("err = %v, want HTTPError 400 invalid_request_error", err)
		}
		if strings.Contains(err.Error(), "max_tokens") {
			t.Errorf("error repeats the upstream message: %v", err)
		}
		if u.n.Load() != 1 {
			t.Fatalf("requests = %d, want 1 (no retry)", u.n.Load())
		}
		if _, err := c.Complete(context.Background(), ChatRequest{User: "u", Schema: schema}); err != nil {
			t.Fatal(err)
		}
		if _, has := u.body(1)["response_format"]; !has {
			t.Error("schema turned off by an unrelated 400")
		}
	})
	t.Run("an invalid schema is not a refusal", func(t *testing.T) {
		u := newUpstream(t, func(n int, w http.ResponseWriter, _ map[string]any) {
			if n == 1 {
				fail(w, 400, map[string]any{"message": "Invalid schema for response_format 'reply': 'additionalProperties' is required to be supplied and to be false.", "type": "invalid_request_error"})
				return
			}
			chatOK(w, "ok")
		})
		c := New(u.cfg(), StaticToken("k"), nil)
		_, err := c.Complete(context.Background(), ChatRequest{User: "u", Schema: schema})
		var he *HTTPError
		if !errors.As(err, &he) || he.Status != 400 {
			t.Fatalf("err = %v, want HTTPError 400", err)
		}
		if u.n.Load() != 1 {
			t.Fatalf("requests = %d, want exactly 1", u.n.Load())
		}
		if _, err := c.Complete(context.Background(), ChatRequest{User: "u", Schema: schema}); err != nil {
			t.Fatal(err)
		}
		if _, has := u.body(1)["response_format"]; !has {
			t.Error("schema turned off by an invalid-schema 400")
		}
	})
	t.Run("a 400 without a schema sent is not retried", func(t *testing.T) {
		u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) {
			fail(w, 400, map[string]any{"message": "response_format is broken"})
		})
		if _, err := New(u.cfg(), StaticToken("k"), nil).Complete(context.Background(), ChatRequest{User: "u"}); err == nil {
			t.Fatal("no error")
		}
		if u.n.Load() != 1 {
			t.Errorf("requests = %d, want 1", u.n.Load())
		}
	})
}

func TestCompleteEmptyAndMalformed(t *testing.T) {
	for name, body := range map[string]string{
		"no choices": `{"choices":[]}`,
		"empty":      `{"choices":[{"message":{"content":""}}]}`,
		"not json":   `<html>`,
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) { _, _ = io.WriteString(w, body) })
			if _, err := New(u.cfg(), StaticToken("k"), nil).Complete(context.Background(), ChatRequest{User: "u"}); err == nil {
				t.Fatal("no error")
			}
		})
	}
}

func TestNoRedirects(t *testing.T) {
	var target atomic.Int32
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		target.Add(1)
		chatOK(w, "stolen")
	}))
	defer elsewhere.Close()
	u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) {
		w.Header().Set("Location", elsewhere.URL+"/api/v1/chat/completions")
		w.WriteHeader(http.StatusFound)
	})
	for name, hc := range map[string]*http.Client{"default client": nil, "given client": {}} {
		t.Run(name, func(t *testing.T) {
			c := New(u.cfg(), StaticToken("k"), hc)
			_, err := c.Complete(context.Background(), ChatRequest{User: "u"})
			var he *HTTPError
			if !errors.As(err, &he) || he.Status != http.StatusFound {
				t.Fatalf("err = %v, want HTTPError 302", err)
			}
			if _, err := c.Decide(context.Background(), nil, map[string]Question{"s": {Type: QuestionNoul, Instructions: "i"}}); err == nil {
				t.Fatal("decide followed or accepted a redirect")
			}
			if target.Load() != 0 {
				t.Errorf("redirect target got %d requests", target.Load())
			}
		})
	}
}

func TestBearerFromTokenSource(t *testing.T) {
	u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) { chatOK(w, "x") })
	var calls atomic.Int32
	ts := tokenFunc(func(context.Context) (string, error) {
		return "tok-" + string(rune('0'+calls.Add(1))), nil
	})
	c := New(u.cfg(), ts, nil)
	for range 2 {
		if _, err := c.Complete(context.Background(), ChatRequest{User: "u"}); err != nil {
			t.Fatal(err)
		}
	}
	if u.auth(0) != "Bearer tok-1" || u.auth(1) != "Bearer tok-2" {
		t.Errorf("Authorization = %q, %q, want a fresh token per request", u.auth(0), u.auth(1))
	}

	boom := errors.New("no grant")
	c = New(u.cfg(), tokenFunc(func(context.Context) (string, error) { return "", boom }), nil)
	if _, err := c.Complete(context.Background(), ChatRequest{User: "u"}); !errors.Is(err, boom) {
		t.Errorf("err = %v, want the token source's", err)
	}
	if u.n.Load() != 2 {
		t.Errorf("requests = %d: a failed token must send nothing", u.n.Load())
	}

	if _, err := New(u.cfg(), StaticToken(""), nil).Complete(context.Background(), ChatRequest{User: "u"}); err != nil {
		t.Fatal(err)
	}
	if u.auth(2) != "" {
		t.Errorf("empty token sent Authorization %q", u.auth(2))
	}
}

type tokenFunc func(context.Context) (string, error)

func (f tokenFunc) Token(ctx context.Context) (string, error) { return f(ctx) }

func TestHTTPErrorClassifies401And429(t *testing.T) {
	cases := []struct {
		status       int
		errObj       map[string]any
		wantType     string
		unauthorized bool
		quota        bool
	}{
		{401, map[string]any{"message": "bad token", "type": "invalid_token"}, "invalid_token", true, false},
		{401, map[string]any{"code": 401, "message": "No auth credentials found"}, "", true, false},
		{429, map[string]any{"message": "quota", "type": "insufficient_quota"}, "insufficient_quota", false, true},
		{429, map[string]any{"message": "slow down", "type": "rate_limit_exceeded"}, "rate_limit_exceeded", false, false},
		{402, map[string]any{"code": 402, "message": "Insufficient credits"}, "", false, true},
		{503, map[string]any{"message": "down", "type": "temporarily_unavailable"}, "temporarily_unavailable", false, false},
		{500, map[string]any{"message": "x", "type": "the prompt was: buy cheap watches"}, "", false, false},
		{502, map[string]any{"message": "x", "code": "upstream_error"}, "upstream_error", false, false},
	}
	for _, c := range cases {
		u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) { fail(w, c.status, c.errObj) })
		_, err := New(u.cfg(), StaticToken("k"), nil).Complete(context.Background(), ChatRequest{User: "u"})
		var he *HTTPError
		if !errors.As(err, &he) {
			t.Fatalf("%d: err = %v, want HTTPError", c.status, err)
		}
		if he.Status != c.status || he.Type != c.wantType {
			t.Errorf("%d: HTTPError = %+v, want type %q", c.status, he, c.wantType)
		}
		if IsUnauthorized(err) != c.unauthorized || IsQuota(err) != c.quota {
			t.Errorf("%d %q: IsUnauthorized = %v, IsQuota = %v", c.status, c.wantType, IsUnauthorized(err), IsQuota(err))
		}
		if !strings.Contains(err.Error(), "HTTP") {
			t.Errorf("Error() = %q", err.Error())
		}
		if strings.Contains(err.Error(), "watches") {
			t.Errorf("Error() repeats the body: %q", err.Error())
		}
	}
	if IsUnauthorized(errors.New("x")) || IsQuota(nil) {
		t.Error("a non-HTTP error classified")
	}
}

func TestBeforeSendRunsBeforeRetry(t *testing.T) {
	u := newUpstream(t, func(n int, w http.ResponseWriter, _ map[string]any) {
		fail(w, 400, map[string]any{"message": "response_format json_schema is not supported"})
	})
	var hooks atomic.Int32
	stop := errors.New("filter off")
	ctx := WithBeforeSend(context.Background(), func(context.Context) error {
		if hooks.Add(1) == 2 {
			return stop
		}
		return nil
	})
	_, err := New(u.cfg(), StaticToken("k"), nil).Complete(ctx, ChatRequest{User: "u", Schema: schema})
	if !errors.Is(err, stop) {
		t.Fatalf("err = %v, want the hook's", err)
	}
	if u.n.Load() != 1 {
		t.Errorf("upstream requests = %d, want exactly 1", u.n.Load())
	}
	if hooks.Load() != 2 {
		t.Errorf("hook calls = %d, want 2", hooks.Load())
	}
}

func TestBeforeSendGuardsDecide(t *testing.T) {
	u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) { _, _ = io.WriteString(w, `{"answers":{}}`) })
	stop := errors.New("filter off")
	ctx := WithBeforeSend(context.Background(), func(context.Context) error { return stop })
	_, err := New(u.cfg(), StaticToken("k"), nil).Decide(ctx, nil, map[string]Question{"s": {Type: QuestionNoul, Instructions: "i"}})
	if !errors.Is(err, stop) || u.n.Load() != 0 {
		t.Errorf("err = %v, requests = %d; want the hook's error and nothing sent", err, u.n.Load())
	}
}

func TestHasChatAndDecisions(t *testing.T) {
	cfg := config.AIConfig{ChatURL: "https://x/c", DecisionsURL: "https://x/d", Model: "m"}
	c := New(cfg, nil, nil)
	if !c.HasChat() || c.HasDecisions() {
		t.Errorf("HasChat = %v, HasDecisions = %v", c.HasChat(), c.HasDecisions())
	}
	if _, err := c.Decide(context.Background(), nil, map[string]Question{"s": {Type: QuestionNoul}}); err == nil {
		t.Error("Decide without a decision model")
	}
	if New(config.AIConfig{}, nil, nil).HasChat() {
		t.Error("zero config has chat")
	}
	if _, err := New(config.AIConfig{}, nil, nil).Complete(context.Background(), ChatRequest{User: "u"}); err == nil {
		t.Error("Complete without a model")
	}
}

// Plain http goes only to a loopback host unless the config says insecure.
// ai.example.com is dialled to the test server, so a request that got
// through would be counted.
func TestPlainHTTPOnlyToLoopbackOrInsecure(t *testing.T) {
	u := newUpstream(t, func(_ int, w http.ResponseWriter, _ map[string]any) { chatOK(w, "x") })
	addr := u.Listener.Addr().String()
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}}}
	cfg := config.AIConfig{ChatURL: "http://ai.example.com/api/v1/chat/completions", Model: "m"}
	_, err := New(cfg, nil, hc).Complete(context.Background(), ChatRequest{User: "u"})
	if err == nil || !strings.Contains(err.Error(), "refusing plain http") {
		t.Errorf("err = %v, want the plain-http refusal", err)
	}
	if u.n.Load() != 0 {
		t.Fatalf("requests = %d, want none over plain http to a public name", u.n.Load())
	}
	cfg.Insecure = true
	if _, err := New(cfg, nil, hc).Complete(context.Background(), ChatRequest{User: "u"}); err != nil {
		t.Errorf("insecure refused: %v", err)
	}
	cfg = u.cfg()
	cfg.Insecure = false // u.URL is 127.0.0.1
	if _, err := New(cfg, nil, nil).Complete(context.Background(), ChatRequest{User: "u"}); err != nil {
		t.Errorf("loopback refused: %v", err)
	}
	if u.n.Load() != 2 {
		t.Errorf("requests = %d, want 2", u.n.Load())
	}
}
