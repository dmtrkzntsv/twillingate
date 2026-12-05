package api

import (
	"context"

	"github.com/dmtrkzntsv/twillingate/internal/config"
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
// whether it can be used now (Connected: always for OpenRouter's own key,
// the cloud connection's state for the cloud), the connected account (the
// cloud's; "" otherwise), the models, and the latest failed call's error
// (a status and an error type, never a prompt).
type AIStatus struct {
	Configured bool
	Mode       string
	Connected  bool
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
	return AIStatus{Configured: true, Mode: cfg.Mode, Connected: cfg.Mode == config.AIModeOpenRouter,
		Models: AIModels{Chat: cfg.Model, Decision: cfg.DecisionModel}}
}

// Option configures Build and NewHandler beyond what the configuration
// says.
type Option func(*host)

// WithAIStatus makes fn the source of ai_status (GET /api/ai), in place
// of AIStatusFrom over AI_DSN: the process adds what only it knows (the
// checker's last error, the cloud connection).
func WithAIStatus(fn func(context.Context) AIStatus) Option {
	return func(h *host) { h.aiStatus = fn }
}

type aiStatusOut struct {
	Configured bool     `json:"configured" jsonschema:"AI_DSN is set: new form submissions of a project with spam_filter on can be checked"`
	Mode       *string  `json:"mode" jsonschema:"openrouter (OpenRouter with the instance's own key) or cloud (through twillingate cloud); null when not configured"`
	Connected  bool     `json:"connected" jsonschema:"AI can be used now: always for openrouter, the cloud connection's state for cloud"`
	Account    string   `json:"account" jsonschema:"the connected cloud account; empty otherwise"`
	Models     AIModels `json:"models"`
	LastError  string   `json:"last_error" jsonschema:"the latest failed check's error: an HTTP status and error type, or why the endpoint could not be reached; empty when none failed since the last verdict, and always in a process that does not run the checks (console only)"`
}

func (h *host) aiStatusTool(ctx context.Context, _ struct{}) (aiStatusOut, error) {
	var s AIStatus
	if h.aiStatus != nil {
		s = h.aiStatus(ctx)
	}
	out := aiStatusOut{Configured: s.Configured, Connected: s.Connected, Account: s.Account,
		Models: s.Models, LastError: s.LastError}
	if s.Mode != "" {
		out.Mode = &s.Mode
	}
	return out, nil
}

func (h *host) registerAI(r *registrar) {
	expose(r, spec{Name: "ai_status", Annotations: ro, Method: "GET", Path: "/api/ai",
		Description: "The instance-wide AI the form spam filter uses: configured (AI_DSN is set), mode (openrouter, cloud, or null when not configured), connected (AI can be used now; always true for openrouter), account (the connected cloud account), models (chat and decision, empty for a kind turned off) and last_error (the latest failed check's HTTP status and error type, or why the endpoint could not be reached; empty in a console-only process, which runs no checks). Set in the server's environment, not here; a project opts out with update_project spam_filter."},
		h.aiStatusTool)
}
