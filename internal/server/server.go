// Package server implements the ingestion HTTP API (spec §5). It never
// logs request bodies, IPs, or User-Agents.
package server

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"sync"

	"github.com/dmtrkzntsv/twillingate/internal/config"
	"github.com/dmtrkzntsv/twillingate/internal/geo"
	"github.com/dmtrkzntsv/twillingate/internal/manage"
	"github.com/dmtrkzntsv/twillingate/internal/store"
)

type Enqueuer interface {
	Enqueue(e store.Event)
}

// FormStore is the slice of store.Store the form endpoint needs. A
// submission is written straight through, never through the Enqueuer: the
// buffer drops its oldest entries when full and flushes later, and a
// submission must be there when the answer says so.
type FormStore interface {
	WriteSubmission(ctx context.Context, n store.NewSubmission) (store.Form, bool, error)
}

// keyCounters accumulates per-key-label ingest counts for the per-minute
// summary line. Labels only, never the keys themselves. This is what makes a
// key safe to retire: the summary shows an old label falling to zero.
type keyCounters struct {
	mu   sync.Mutex
	seen map[string][2]int
}

func newKeyCounters() *keyCounters { return &keyCounters{seen: map[string][2]int{}} }

func (c *keyCounters) record(label string, accepted, rejected int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := c.seen[label]
	c.seen[label] = [2]int{v[0] + accepted, v[1] + rejected}
}

// Drain returns the accumulated counts and resets them.
func (c *keyCounters) Drain() map[string][2]int {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.seen
	c.seen = map[string][2]int{}
	return out
}

type Salt interface {
	Current(ctx context.Context) (string, error)
}

// Server is the ingestion HTTP handler.
type Server struct {
	cfg      *config.Config
	reg      *manage.Registry
	queue    Enqueuer
	geo      geo.Provider
	salt     Salt
	forms    FormStore
	counters *keyCounters
	// idsSeen holds "<project id>/<actor kind>" for every project and kind
	// that has sent an id since the process started. Nothing on the server
	// decides whether ids are stored, so this is how an operator sees that
	// they are: one Info line per project per kind per process.
	idsSeen sync.Map
	logger  *slog.Logger
	mux     *http.ServeMux
	// aiAvailable and spamCheck are set by WithSpamCheck; nil holds no
	// submission for a spam check.
	aiAvailable func() bool
	spamCheck   Waker
}

// Waker is the spam checker as ingest sees it: told when a held
// submission waits (spam.Checker).
type Waker interface{ Wake() }

// WithSpamCheck holds each new form submission for a spam check while
// available reports AI usable and its project's spam_filter is on (as the
// registry has it; the checker reads the database again before it sends
// anything), and wakes w after each held write. Set it before serving.
func (s *Server) WithSpamCheck(available func() bool, w Waker) {
	s.aiAvailable, s.spamCheck = available, w
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

// Counters exposes ingest counters for the periodic summary log.
func (s *Server) Counters() *keyCounters { return s.counters }

// noteIDs logs "project receives ids" the first time a stored row for the
// project resolves an actor of kind (user or install) in this process.
func (s *Server) noteIDs(projectID int64, kind string) {
	key := strconv.FormatInt(projectID, 10) + "/" + kind
	if _, loaded := s.idsSeen.LoadOrStore(key, struct{}{}); !loaded {
		s.logger.Info("project receives ids", "project", projectID, "kind", kind)
	}
}

func New(cfg *config.Config, reg *manage.Registry, q Enqueuer, g geo.Provider, salt Salt, forms FormStore, logger *slog.Logger) *Server {
	s := &Server{cfg: cfg, reg: reg, queue: q, geo: g, salt: salt, forms: forms,
		counters: newKeyCounters(), logger: logger, mux: http.NewServeMux()}
	s.Mount(s.mux)
	return s
}

// Mount registers the ingest surface's routes on mux: its own when the
// surface has a listener to itself, the shared one beside the console
// otherwise.
func (s *Server) Mount(mux *http.ServeMux) {
	mux.HandleFunc("POST /ingest/events", s.unlessDisabled(s.handleEvents))
	mux.HandleFunc("OPTIONS /ingest/events", s.handlePreflight)
	// /api/events is where events went before the console took /api/.
	// Native apps ship it compiled in and browsers keep cached SDKs posting
	// there, so it stays an alias. On a shared listener these patterns are
	// more specific than the console's /api/ prefix, so they never reach its auth.
	mux.HandleFunc("POST /api/events", s.unlessDisabled(s.handleEvents))
	mux.HandleFunc("OPTIONS /api/events", s.handlePreflight)
	mux.HandleFunc("POST /ingest/forms/{name}", s.unlessDisabled(s.handleForm))
	mux.HandleFunc("OPTIONS /ingest/forms/{name}", s.handlePreflight)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok"}`))
	})
	s.registerScript(mux)
}

// disabledRetryAfter is the Retry-After a disabled server answers with: an
// hour, since ingest stays off until an operator turns it back on.
const disabledRetryAfter = "3600"

// unlessDisabled wraps a route that takes events or form submissions so
// that, with INGEST_DISABLED set, it refuses every request with 429 before
// reading the body or resolving the key: nothing is parsed, enqueued or
// written, and the refusal costs no lookup. A 4xx on purpose: the SDK
// drops a batch on a 4xx, while a 5xx would queue it in localStorage on
// every visitor's device. With no key read there is no project to check
// the Origin against, so CORS is answered as for a preflight: an Origin
// any project allows gets its headers, so the browser can read the 429.
func (s *Server) unlessDisabled(next http.HandlerFunc) http.HandlerFunc {
	if !s.cfg.IngestDisabled {
		return next
	}
	return func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" && s.reg.Snapshot(r.Context()).AnyOriginAllowed(origin) {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Vary", "Origin")
		}
		w.Header().Set("Retry-After", disabledRetryAfter)
		http.Error(w, "ingest is disabled", http.StatusTooManyRequests)
	}
}

// originAllowed reports whether the request origin is allowed for the
// project and emits CORS headers when it is.
func (s *Server) originAllowed(w http.ResponseWriter, r *http.Request, projectID int64) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	if !s.reg.Snapshot(r.Context()).OriginAllowed(projectID, origin) {
		return false
	}
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", origin)
	h.Set("Vary", "Origin")
	return true
}

func (s *Server) handlePreflight(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin != "" && s.reg.Snapshot(r.Context()).AnyOriginAllowed(origin) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Vary", "Origin")
		h.Set("Access-Control-Allow-Methods", "POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Content-Type, X-Analytics-Key")
		h.Set("Access-Control-Max-Age", "86400")
	}
	w.WriteHeader(http.StatusNoContent)
}

// clientIP is the address the request came from: the connection's own,
// unless it comes from a trusted proxy (TRUSTED_PROXIES), whose forwarding
// headers then name it (clientip.Proxies.From). Anyone else's
// X-Forwarded-For is a claim, not read (CF-Connecting-IP never is): believing it
// would let a client pick its visitor hash and its country.
func (s *Server) clientIP(r *http.Request) string {
	return s.cfg.TrustedProxies.From(r)
}

// country is the request's country. The cloudflare:// provider reads
// CF-IPCountry, which is believed like any forwarding header: only from a
// trusted proxy.
func (s *Server) country(r *http.Request, ip string) string {
	if r.Header.Get("CF-IPCountry") != "" && !s.cfg.TrustedProxies.TrustsPeer(r) {
		r = r.Clone(r.Context())
		r.Header.Del("CF-IPCountry")
	}
	return s.geo.Country(r, ip)
}
