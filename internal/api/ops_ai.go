package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/dmtrkzntsv/twillingate/internal/ai"
	"github.com/dmtrkzntsv/twillingate/internal/config"
	"github.com/dmtrkzntsv/twillingate/internal/manage"
	"github.com/dmtrkzntsv/twillingate/internal/store"
	"github.com/modelcontextprotocol/go-sdk/auth"
)

// ---- ai_status ----

// AIModels are the models AI_DSN names: chat completions and decisions,
// "" for a kind turned off.
type AIModels struct {
	Chat     string `json:"chat" jsonschema:"the chat completions model; empty when chat is off"`
	Decision string `json:"decision" jsonschema:"the decisions model; empty when decisions are off"`
}

// AIStatus is the instance-wide state of the AI the form spam filter
// uses: whether AI_DSN is set and how (Mode "openrouter", "cloud" or ""),
// whether SPAM_FILTER=on sends submissions to it (SpamFilter),
// whether it can be used now (Connected: always for OpenRouter's own key,
// the cloud connection's state for the cloud), whether a connected cloud
// is unreachable for now so checks are skipped (Paused), the connected
// account (the cloud's; "" otherwise), the models, and the latest failed
// call's error (a status and an error type, never a prompt).
type AIStatus struct {
	Configured bool
	SpamFilter bool
	Mode       string
	Connected  bool
	Paused     bool
	Account    string
	Models     AIModels
	LastError  string
}

// AIStatusFrom is the state AI_DSN alone gives: off; OpenRouter, always
// connected; or the cloud, not connected until its connection (Task 11's
// token source) says otherwise.
func AIStatusFrom(cfg config.AIConfig) AIStatus {
	if cfg.Mode == "" {
		return AIStatus{}
	}
	return AIStatus{Configured: true, SpamFilter: cfg.SpamFilter, Mode: cfg.Mode, Connected: cfg.Mode == config.AIModeOpenRouter,
		Models: AIModels{Chat: cfg.Model, Decision: cfg.DecisionModel}}
}

// Option configures Build and NewHandler beyond what the configuration
// says.
type Option func(*host)

// WithAIStatus makes fn the source of ai_status (GET /api/ai), in place
// of AIStatusFrom over AI_DSN: the process adds what only it knows (the
// checker's last error, the cloud connection). An error (the connection
// could not be read) fails the call rather than reading as not connected.
func WithAIStatus(fn func(context.Context) (AIStatus, error)) Option {
	return func(h *host) { h.aiStatus = fn }
}

type aiStatusOut struct {
	Configured bool     `json:"configured" jsonschema:"AI_DSN is set: where the spam checks go"`
	SpamFilter bool     `json:"spam_filter" jsonschema:"the instance has SPAM_FILTER=on: it checks the new form submissions of a project with spam_filter on; off, nothing is held or sent whatever the projects say"`
	Mode       *string  `json:"mode" jsonschema:"openrouter (OpenRouter with the instance's own key) or cloud (through twillingate cloud); null when not configured"`
	Connected  bool     `json:"connected" jsonschema:"AI can be used: always for openrouter; for cloud, a connection that is approved, not broken and made for this cloud (see paused for one unreachable for now)"`
	Paused     bool     `json:"paused" jsonschema:"connected to twillingate cloud, but it is unreachable for now with no access token still good: new submissions go straight to the inbox unchecked until a refresh succeeds; always false for openrouter and in a process that does not run the checks (console only)"`
	Account    string   `json:"account" jsonschema:"the connected cloud account; empty otherwise"`
	Models     AIModels `json:"models"`
	LastError  string   `json:"last_error" jsonschema:"the latest failed check's error: an HTTP status and error type, or why the endpoint could not be reached; empty when none failed since the last verdict, and always in a process that does not run the checks (console only)"`
}

func (h *host) aiStatusTool(ctx context.Context, _ struct{}) (aiStatusOut, error) {
	var s AIStatus
	if h.aiStatus != nil {
		var err error
		if s, err = h.aiStatus(ctx); err != nil {
			return aiStatusOut{}, err
		}
	}
	out := aiStatusOut{Configured: s.Configured, SpamFilter: s.SpamFilter, Connected: s.Connected, Paused: s.Paused, Account: s.Account,
		Models: s.Models, LastError: s.LastError}
	if s.Mode != "" {
		out.Mode = &s.Mode
	}
	return out, nil
}

// ---- the cloud connection (spec §6.1) ----

// AIHandoffer takes the AI grant the cloud offers in the owner's console
// sign-in (ai.CloudSource.Handoff): true once installed, false when
// declined. Its refusals are ai.ErrInvalid, ai.ErrConflict and
// ai.ErrUnavailable.
type AIHandoffer interface {
	Handoff(ctx context.Context, sub, code, liveGrant string) (bool, error)
}

// WithAIHandoff serves POST /api/ai/handoff with a (AI_DSN=twillingate://
// and SPAM_FILTER=on); without it the route answers 204 and does nothing.
func WithAIHandoff(a AIHandoffer) Option {
	return func(h *host) { h.aiHandoff = a }
}

type aiHandoffIn struct {
	Code      string `json:"code" jsonschema:"the ai_handoff the cloud put in the console sign-in's token response"`
	LiveGrant string `json:"live_grant,omitempty" jsonschema:"the ai_grant beside it: the cloud's live AI grant for the instance, empty when none"`
}

// aiHandoffOut answers an install; declined answers 204 with no body.
type aiHandoffOut struct {
	Connected bool   `json:"connected" jsonschema:"the grant was installed"`
	Account   string `json:"account" jsonschema:"the cloud account it is attributed to: the caller"`
	declined  bool
}

func (h *host) aiHandoffTool(ctx context.Context, in aiHandoffIn) (aiHandoffOut, error) {
	sub := caller(ctx)
	if sub == "" {
		return aiHandoffOut{}, invalidf("the AI handoff needs a console user signed in through twillingate cloud; a static or API token cannot take it")
	}
	if h.aiHandoff == nil {
		return aiHandoffOut{declined: true}, nil
	}
	installed, err := h.aiHandoff.Handoff(ctx, sub, in.Code, in.LiveGrant)
	if err != nil {
		return aiHandoffOut{}, aiRefusal(err)
	}
	if !installed {
		return aiHandoffOut{declined: true}, nil
	}
	return aiHandoffOut{Connected: true, Account: sub}, nil
}

// AIConnector makes and clears the instance's cloud AI connection
// (ai.CloudSource): Start returns the cloud's authorize URL, Finish the
// page to return to. Its refusals are ai.ErrInvalid, ai.ErrConflict and
// ai.ErrUnavailable.
type AIConnector interface {
	Start(ctx context.Context, sub, returnTo string) (string, error)
	Finish(ctx context.Context, sub, code, state, iss string) (string, error)
	Disconnect(ctx context.Context) error
}

// WithAIConnect serves the connect routes with c (AI_DSN=twillingate://).
func WithAIConnect(c AIConnector) Option {
	return func(h *host) { h.aiConnect = c }
}

type aiConnectIn struct {
	ReturnTo string `json:"return_to" jsonschema:"the console page to come back to after the cloud, a path of the app such as /projects/3/settings"`
}

type aiConnectOut struct {
	AuthorizeURL string `json:"authorize_url" jsonschema:"the cloud's page to send the browser to, where the user signs in and approves AI use"`
}

type aiFinishIn struct {
	Code  string `json:"code" jsonschema:"the code the cloud sent back to /app/ai/callback"`
	State string `json:"state" jsonschema:"the state the cloud sent back with it"`
	Iss   string `json:"iss,omitempty" jsonschema:"the issuer the cloud sent back, when it sent one"`
}

type aiFinishOut struct {
	ReturnTo string `json:"return_to" jsonschema:"the console page the connect was started from"`
}

type aiDisconnectOut struct {
	Disconnected bool `json:"disconnected"`
}

// connector is the cloud connection, or the refusal outside cloud mode.
func (h *host) connector() (AIConnector, error) {
	if h.aiConnect == nil {
		return nil, invalidf("this instance does not use AI through twillingate cloud (AI_DSN=twillingate://)")
	}
	return h.aiConnect, nil
}

// staticUser is the identity the token:// modes give every bearer (the
// static token, the login server's tokens): no person, so no account to
// connect AI with.
const staticUser = "mcp"

// caller is the signed-in console user's sub, "" for a bearer that names
// no person (staticUser) or none at all.
func caller(ctx context.Context) string {
	if info := auth.TokenInfoFromContext(ctx); info != nil && info.UserID != staticUser {
		return info.UserID
	}
	return ""
}

// signedInCaller is caller, refused when it names nobody: a grant is the
// connecting person's, so a static or API token cannot make one.
func signedInCaller(ctx context.Context) (string, error) {
	if sub := caller(ctx); sub != "" {
		return sub, nil
	}
	return "", invalidf("connecting AI needs a console user signed in through twillingate cloud; a static or API token cannot connect")
}

// aiRefusal maps the connection's refusals to the API's.
func aiRefusal(err error) error {
	for _, m := range []struct{ from, to error }{
		{ai.ErrInvalid, manage.ErrInvalid}, {ai.ErrConflict, manage.ErrConflict}, {ai.ErrUnavailable, manage.ErrTimeout},
	} {
		if errors.Is(err, m.from) {
			return store.Refuse(m.to, "%s", err.Error())
		}
	}
	return err
}

func (h *host) aiConnectStart(ctx context.Context, in aiConnectIn) (aiConnectOut, error) {
	c, err := h.connector()
	if err != nil {
		return aiConnectOut{}, err
	}
	sub, err := signedInCaller(ctx)
	if err != nil {
		return aiConnectOut{}, err
	}
	u, err := c.Start(ctx, sub, in.ReturnTo)
	if err != nil {
		return aiConnectOut{}, aiRefusal(err)
	}
	return aiConnectOut{AuthorizeURL: u}, nil
}

func (h *host) aiConnectFinish(ctx context.Context, in aiFinishIn) (aiFinishOut, error) {
	c, err := h.connector()
	if err != nil {
		return aiFinishOut{}, err
	}
	sub, err := signedInCaller(ctx)
	if err != nil {
		return aiFinishOut{}, err
	}
	ret, err := c.Finish(ctx, sub, in.Code, in.State, in.Iss)
	if err != nil {
		return aiFinishOut{}, aiRefusal(err)
	}
	return aiFinishOut{ReturnTo: ret}, nil
}

func (h *host) aiDisconnect(ctx context.Context, _ struct{}) (aiDisconnectOut, error) {
	c, err := h.connector()
	if err != nil {
		return aiDisconnectOut{}, err
	}
	if err := c.Disconnect(ctx); err != nil {
		return aiDisconnectOut{}, aiRefusal(err)
	}
	return aiDisconnectOut{Disconnected: true}, nil
}

func (h *host) registerAI(r *registrar) {
	expose(r, spec{Name: "ai_status", Annotations: ro, Method: "GET", Path: "/api/ai",
		Description: "The instance-wide AI the form spam filter uses: configured (AI_DSN is set), spam_filter (SPAM_FILTER=on: the instance checks submissions at all; off, nothing is held or sent), mode (openrouter, cloud, or null when not configured), connected (AI can be used now; always true for openrouter), account (the connected cloud account), models (chat and decision, empty for a kind turned off) and last_error (the latest failed check's HTTP status and error type, or why the endpoint could not be reached; empty in a console-only process, which runs no checks). Set in the server's environment, not here; a project opts out with update_project spam_filter."},
		h.aiStatusTool)
	// The console posts the handoff from its own sign-in: no MCP tool.
	s := spec{Name: "ai_handoff", Method: "POST", Path: "/api/ai/handoff", RESTOnly: true,
		Description: "Take the AI grant twillingate cloud offers in the instance owner's console sign-in: code is the token response's ai_handoff, live_grant its ai_grant. 200 {connected, account} once the grant is redeemed, checked and installed; 204 with no body when there is nothing to do (SPAM_FILTER off, AI_DSN not twillingate://, or a usable connection already holding the live grant). 400 for a static or API token, a code the cloud refused or a token that fails its checks; 409 while another handoff is being redeemed or when the connection changed meanwhile; 504 when the cloud cannot be reached (try again)."}
	r.add(s, schemaFor[aiHandoffIn](), schemaFor[aiHandoffOut](), restWith(r, h.aiHandoffTool,
		func(w http.ResponseWriter, _ *http.Request, out aiHandoffOut) {
			if out.declined {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			writeJSON(w, http.StatusOK, out)
		}))
	// The connect flow runs in a browser, so its routes are the web app's
	// alone, with no MCP tool.
	restOnly(r, spec{Name: "ai_connect", Method: "POST", Path: "/api/ai/connect",
		Description: "Start connecting this instance to twillingate cloud's AI (AI_DSN=twillingate://): returns the cloud's authorize URL to send the browser to; the cloud returns it to /app/ai/callback. The connection applies to every project on this instance."},
		h.aiConnectStart)
	restOnly(r, spec{Name: "ai_connect_finish", Method: "POST", Path: "/api/ai/connect/finish",
		Description: "Finish connecting with the code and state the cloud sent back to /app/ai/callback, by the same signed-in user who started; returns the page to return to. 400 for an unknown, expired, used or someone else's attempt or a refused grant, 409 when the connection changed meanwhile (its grant is revoked)."},
		h.aiConnectFinish)
	restOnly(r, spec{Name: "ai_disconnect", Method: "POST", Path: "/api/ai/disconnect",
		Description: "Disconnect this instance from twillingate cloud's AI: the stored grant is cleared and the cloud asked to revoke it. Form submissions are no longer checked for spam until someone connects again."},
		h.aiDisconnect)
}
