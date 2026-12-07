package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

// HTTPError is a non-2xx answer from the endpoint: its status and the
// OpenAI-style error.type (or a string error.code), never the message,
// which may echo the prompt. A 3xx is one too: the client follows no
// redirect.
type HTTPError struct {
	Status int
	Type   string // "" when the body named none, or not as a short token
}

func (e *HTTPError) Error() string {
	if e.Type == "" {
		return fmt.Sprintf("ai: endpoint returned HTTP %d", e.Status)
	}
	return fmt.Sprintf("ai: endpoint returned HTTP %d (%s)", e.Status, e.Type)
}

// IsUnauthorized reports a 401: the key or token was refused.
func IsUnauthorized(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && he.Status == http.StatusUnauthorized
}

// IsQuota reports a spent budget: a 429 insufficient_quota (the cloud, an
// OpenAI-style endpoint) or OpenRouter's 402 (insufficient credits). A plain
// 429 rate limit is not one; read Status for that.
func IsQuota(err error) bool {
	var he *HTTPError
	if !errors.As(err, &he) {
		return false
	}
	return he.Status == http.StatusPaymentRequired ||
		(he.Status == http.StatusTooManyRequests && he.Type == "insufficient_quota")
}

// ResponseError is a 2xx answer that holds no usable reply.
type ResponseError struct{ Reason string }

func (e *ResponseError) Error() string { return "ai: " + e.Reason }

var (
	ErrMalformedResponse = &ResponseError{"malformed response"}
	ErrEmptyResponse     = &ResponseError{"completion returned no text"}
	ErrChatOff           = errors.New("ai: chat completions are not configured")
	ErrDecisionsOff      = errors.New("ai: decisions are not configured")
)

// errorBody is the error object of an OpenAI-style or OpenRouter reply:
// {"error":{"type":"…","code":400|"…","message":"…","metadata":{"raw":…}}}.
type errorBody struct {
	Error struct {
		Type     string          `json:"type"`
		Code     json.RawMessage `json:"code"`
		Message  string          `json:"message"`
		Metadata struct {
			Raw       json.RawMessage `json:"raw"`
			ErrorType string          `json:"error_type"`
		} `json:"metadata"`
	} `json:"error"`
}

// errTypeToken admits an error type short and plain enough to log: a body that
// puts anything else there (the prompt, say) yields no type.
var errTypeToken = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func parseError(status int, raw []byte) (*HTTPError, errorBody) {
	var b errorBody
	_ = json.Unmarshal(raw, &b)
	he := &HTTPError{Status: status}
	var code string
	_ = json.Unmarshal(b.Error.Code, &code)
	for _, t := range []string{b.Error.Type, code} {
		if errTypeToken.MatchString(t) {
			he.Type = t
			break
		}
	}
	return he, b
}

// schemaRefused reports a 400 whose error says the reply schema, or
// response_format itself, is not supported: one field of the error names
// the schema and says unsupported. A 400 that only names the schema (an
// invalid one, say) is not a refusal, so schemas stay on. OpenRouter often
// wraps the provider's own text in metadata.raw (a string or an object).
func schemaRefused(b errorBody) bool {
	var code string
	_ = json.Unmarshal(b.Error.Code, &code)
	var raw string
	if json.Unmarshal(b.Error.Metadata.Raw, &raw) != nil {
		raw = string(b.Error.Metadata.Raw)
	}
	for _, s := range []string{b.Error.Message, b.Error.Type, code, b.Error.Metadata.ErrorType, raw} {
		if s = words.Replace(strings.ToLower(s)); containsAny(s, schemaWords) && containsAny(s, unsupportedWords) {
			return true
		}
	}
	return false
}

// words reads snake and kebab case as spaces, so not_supported is not
// supported and json_schema is json schema.
var words = strings.NewReplacer("_", " ", "-", " ")

var (
	schemaWords      = []string{"response format", "json schema", "structured output"}
	unsupportedWords = []string{"unsupported", "not supported", "does not support", "not available"}
)

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
