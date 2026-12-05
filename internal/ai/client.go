// Package ai calls a model for the form spam filter: OpenRouter-style chat
// completions (optionally with a strict JSON schema for the reply) and
// decisions, either at OpenRouter with a static key or through the
// twillingate cloud with the connection's token. It never logs prompts,
// completions or field values; errors carry a status and an error type.
//
// Timeouts come from the caller's context. Plain http goes only to a
// loopback host or where the configuration says insecure, and no redirect
// is followed.
package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sync/atomic"

	"github.com/dmtrkzntsv/twillingate/internal/config"
)

// maxResponseBytes bounds what a misbehaving endpoint can make us buffer.
const maxResponseBytes = 1 << 20

// DefaultMaxTokens is a chat request's max_tokens when it names none:
// providers bill and refuse by it, so it is always sent.
const DefaultMaxTokens = 1024

// schemaName names the reply schema in response_format; providers require
// one and nothing reads it.
const schemaName = "reply"

// TokenSource supplies the bearer for one request: a static key, or the
// cloud connection's access token.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
}

// rejecter is a TokenSource told of each 401 an endpoint answered, with
// the token that was sent (the cloud connection).
type rejecter interface {
	rejected(token string, he *HTTPError)
}

type staticToken string

func (s staticToken) Token(context.Context) (string, error) { return string(s), nil }

// StaticToken is a TokenSource that always answers key; "" sends no
// Authorization header.
func StaticToken(key string) TokenSource { return staticToken(key) }

type beforeSendKey struct{}

// WithBeforeSend returns ctx carrying fn, which the client calls right
// before every HTTP request it makes on ctx, a schema-fallback retry
// included. An error from fn aborts the call unsent and is returned,
// wrapped (errors.Is finds it).
func WithBeforeSend(ctx context.Context, fn func(context.Context) error) context.Context {
	return context.WithValue(ctx, beforeSendKey{}, fn)
}

// Client calls one configured endpoint pair. Safe for concurrent use.
type Client struct {
	cfg  config.AIConfig
	ts   TokenSource
	http *http.Client
	// noSchema is set once the endpoint said it does not support reply
	// schemas: later calls send none.
	noSchema atomic.Bool
}

// New builds a client for cfg. hc nil means a default client; either way
// redirects are not followed (a 3xx comes back as an HTTPError). ts nil
// sends no Authorization header.
func New(cfg config.AIConfig, ts TokenSource, hc *http.Client) *Client {
	var c http.Client
	if hc != nil {
		c = *hc
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if ts == nil {
		ts = StaticToken("")
	}
	return &Client{cfg: cfg, ts: ts, http: &c}
}

// HasChat reports whether chat completions are configured.
func (c *Client) HasChat() bool { return c.cfg.ChatURL != "" && c.cfg.Model != "" }

// HasDecisions reports whether decisions are configured.
func (c *Client) HasDecisions() bool { return c.cfg.DecisionsURL != "" && c.cfg.DecisionModel != "" }

// ChatRequest is one system+user exchange. Schema, when set (and the DSN's
// json is on), asks for a reply in that strict JSON schema. MaxTokens 0 is
// DefaultMaxTokens.
type ChatRequest struct {
	System    string
	User      string
	Schema    json.RawMessage
	MaxTokens int
}

// ChatResponse is the assistant's text and the model that answered.
type ChatResponse struct {
	Content string
	Model   string
}

type message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatPayload struct {
	Model          string          `json:"model"`
	Messages       []message       `json:"messages"`
	MaxTokens      int             `json:"max_tokens"`
	ResponseFormat *responseFormat `json:"response_format,omitempty"`
}

type responseFormat struct {
	Type       string     `json:"type"`
	JSONSchema jsonSchema `json:"json_schema"`
}

type jsonSchema struct {
	Name   string          `json:"name"`
	Strict bool            `json:"strict"`
	Schema json.RawMessage `json:"schema"`
}

type chatReply struct {
	Model   string `json:"model"`
	Choices []struct {
		Message message `json:"message"`
	} `json:"choices"`
}

// Complete sends one chat completion. With a schema, a 400 saying the
// schema or response_format is unsupported is retried once without it,
// and schemas stay off for the client's life; any other 400 is an error.
func (c *Client) Complete(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if !c.HasChat() {
		return ChatResponse{}, ErrChatOff
	}
	p := chatPayload{Model: c.cfg.Model, MaxTokens: req.MaxTokens}
	if p.MaxTokens <= 0 {
		p.MaxTokens = DefaultMaxTokens
	}
	if req.System != "" {
		p.Messages = append(p.Messages, message{Role: "system", Content: req.System})
	}
	p.Messages = append(p.Messages, message{Role: "user", Content: req.User})
	if len(req.Schema) > 0 && c.cfg.JSONSchema && !c.noSchema.Load() {
		p.ResponseFormat = &responseFormat{Type: "json_schema", JSONSchema: jsonSchema{Name: schemaName, Strict: true, Schema: req.Schema}}
	}
	raw, status, err := c.post(ctx, c.cfg.ChatURL, p)
	if err != nil {
		return ChatResponse{}, err
	}
	if status == http.StatusBadRequest && p.ResponseFormat != nil {
		if _, b := parseError(status, raw); schemaRefused(b) {
			if c.noSchema.CompareAndSwap(false, true) {
				slog.Info("ai endpoint does not support reply schemas, sending prompts alone", "model", c.cfg.Model)
			}
			p.ResponseFormat = nil
			if raw, status, err = c.post(ctx, c.cfg.ChatURL, p); err != nil {
				return ChatResponse{}, err
			}
		}
	}
	if status/100 != 2 {
		he, _ := parseError(status, raw)
		return ChatResponse{}, he
	}
	var out chatReply
	if err := json.Unmarshal(raw, &out); err != nil {
		return ChatResponse{}, ErrMalformedResponse
	}
	if len(out.Choices) == 0 || out.Choices[0].Message.Content == "" {
		return ChatResponse{}, ErrEmptyResponse
	}
	return ChatResponse{Content: out.Choices[0].Message.Content, Model: out.Model}, nil
}

// post sends one JSON request: the token first, then the BeforeSend hook,
// then the request, so nothing slow sits between the permission and the
// send. It returns the (bounded) body and status of any answer.
func (c *Client) post(ctx context.Context, endpoint string, payload any) ([]byte, int, error) {
	if err := c.checkURL(endpoint); err != nil {
		return nil, 0, err
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	tok, err := c.ts.Token(ctx)
	if err != nil {
		return nil, 0, err // the source's errors already say "ai: …"
	}
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	if fn, _ := ctx.Value(beforeSendKey{}).(func(context.Context) error); fn != nil {
		if err := fn(ctx); err != nil {
			return nil, 0, fmt.Errorf("ai: before send: %w", err)
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("ai: request: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, 0, fmt.Errorf("ai: response: %w", err)
	}
	// A refused bearer is told to its source, with the token sent, so the
	// cloud connection breaks only for the token it holds now.
	if r, ok := c.ts.(rejecter); ok && resp.StatusCode == http.StatusUnauthorized {
		he, _ := parseError(resp.StatusCode, raw)
		r.rejected(tok, he)
	}
	return raw, resp.StatusCode, nil
}

// checkURL admits https, and plain http only to a loopback host or with
// cfg.Insecure (an oauth+insecure issuer).
func (c *Client) checkURL(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil {
		return fmt.Errorf("ai: endpoint URL does not parse")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		if c.cfg.Insecure || config.IsLoopbackHost(u.Hostname()) {
			return nil
		}
	}
	return fmt.Errorf("ai: refusing plain http to a non-loopback host")
}
