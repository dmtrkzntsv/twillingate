package monitor

import (
	"bytes"
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/inbox"
	"github.com/dmtrkzntsv/twillingate/internal/store"
	"github.com/google/uuid"
)

type domainKey struct {
	id     int64
	domain string
}

type fakeStore struct {
	mu       sync.Mutex
	monitors []store.Monitor
	certs    map[int64]store.CertState
	domains  map[domainKey]store.DomainState
	// certWrites counts every stored reading, certOrigins their origins, and
	// certErrs holds the failures, stored apart.
	certWrites  int
	certOrigins []string
	certErrs    map[int64]string
	// redirects holds the stored hop counts, redirectWrites every write.
	redirects      map[int64]int
	redirectWrites int
	// finished holds the time each manual check ended at; finishCtxErr the
	// context error the last one was stored under.
	finished     map[monitorKey][]string
	finishCtxErr error
	// last holds every stored result, of checks of any kind, and finishedWith
	// how many there were when each manual check ended.
	last         map[monitorKey][]store.MonitorResult
	finishedWith []int
	// onList, when set, runs after the list is read and before it is returned.
	onList func()
}

func (f *fakeStore) FinishMonitorCheck(ctx context.Context, id int64, origin, requestedAt, finishedAt string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.finished == nil {
		f.finished = map[monitorKey][]string{}
	}
	k := monitorKey{id, origin}
	f.finished[k] = append(f.finished[k], finishedAt)
	f.finishedWith = append(f.finishedWith, len(f.last[k]))
	f.finishCtxErr = ctx.Err()
	for i := range f.monitors {
		if f.monitors[i].ProjectID == id && f.monitors[i].Origin == origin {
			f.monitors[i].CheckFinishedAt = finishedAt
		}
	}
	return nil
}

func (f *fakeStore) finishes(id int64, origin string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.finished[monitorKey{id, origin}]...)
}

func (f *fakeStore) SetMonitorLast(_ context.Context, id int64, origin string, res store.MonitorResult) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.last == nil {
		f.last = map[monitorKey][]store.MonitorResult{}
	}
	k := monitorKey{id, origin}
	f.last[k] = append(f.last[k], res)
	return nil
}

func (f *fakeStore) lasts(id int64, origin string) []store.MonitorResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]store.MonitorResult(nil), f.last[monitorKey{id, origin}]...)
}

func (f *fakeStore) SetMonitorRedirects(_ context.Context, id int64, origin string, n int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.redirects == nil {
		f.redirects = map[int64]int{}
	}
	f.redirects[id] = n
	f.redirectWrites++
	for i := range f.monitors {
		if f.monitors[i].ProjectID == id && f.monitors[i].Origin == origin {
			f.monitors[i].Redirects = n
		}
	}
	return nil
}

func (f *fakeStore) ListEnabledMonitors(context.Context) ([]store.Monitor, error) {
	f.mu.Lock()
	out := append([]store.Monitor(nil), f.monitors...)
	hook := f.onList
	f.mu.Unlock()
	if hook != nil {
		hook()
	}
	return out, nil
}

func (f *fakeStore) SetMonitorCert(_ context.Context, id int64, origin string, c store.CertState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.certs == nil {
		f.certs = map[int64]store.CertState{}
	}
	f.certs[id] = c
	f.certWrites++
	f.certOrigins = append(f.certOrigins, origin)
	for i := range f.monitors {
		if f.monitors[i].ProjectID == id && f.monitors[i].Origin == origin {
			f.monitors[i].CertCheckedAt = c.CheckedAt
		}
	}
	return nil
}

func (f *fakeStore) SetMonitorCertError(_ context.Context, id int64, origin, msg string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.certErrs == nil {
		f.certErrs = map[int64]string{}
	}
	f.certErrs[id] = msg
	return nil
}

func (f *fakeStore) ListMonitorDomains(_ context.Context, id int64) ([]store.MonitorDomain, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.MonitorDomain
	for k, d := range f.domains {
		if k.id == id {
			out = append(out, store.MonitorDomain{ProjectID: id, Domain: k.domain, ExpiresAt: d.ExpiresAt, CheckedAt: d.CheckedAt})
		}
	}
	return out, nil
}

func (f *fakeStore) SetMonitorDomain(_ context.Context, id int64, domain string, d store.DomainState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.domains == nil {
		f.domains = map[domainKey]store.DomainState{}
	}
	f.domains[domainKey{id, domain}] = d
	return nil
}

func (f *fakeStore) domain(id int64, domain string) (store.DomainState, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.domains[domainKey{id, domain}]
	return d, ok
}

// setEnabled replaces the enabled monitors, as an edit would.
func (f *fakeStore) setEnabled(ms ...store.Monitor) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.monitors = ms
}

type fakeLog struct {
	mu      sync.Mutex
	batches [][]store.Event
	err     error
}

func (f *fakeLog) WriteEvents(_ context.Context, evs []store.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.batches = append(f.batches, append([]store.Event(nil), evs...))
	return nil
}

func (f *fakeLog) all() []store.Event {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.Event
	for _, b := range f.batches {
		out = append(out, b...)
	}
	return out
}

type allowAll struct{}

func (allowAll) RedirectAllowed(int64, string, string) bool { return true }

func quietLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// noReads leaves the daily reads out of a test about the slots.
func noReads(r *Runner) *Runner {
	r.readCert = func(context.Context, store.Monitor, time.Time) []store.Event { return nil }
	r.readDomain = func(context.Context, int64, string, time.Time) []store.Event { return nil }
	return r
}

// waitIdle waits until at most n checks are still running.
func waitIdle(t *testing.T, r *Runner, n int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for r.inflight() > n {
		if time.Now().After(deadline) {
			t.Fatalf("still %d running, want %d", r.inflight(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestSchedulerSpreadsAndSkipsOverlap(t *testing.T) {
	st := &fakeStore{}
	for id := int64(1); id <= 50; id++ {
		st.monitors = append(st.monitors, store.Monitor{ProjectID: id, Enabled: true, Origin: "https://x.example"})
	}
	interval := 60 * time.Second
	r := noReads(New(st, allowAll{}, &fakeLog{}, interval, 5*time.Second, quietLogger()))
	release := make(chan struct{})
	var mu sync.Mutex
	starts := map[int64][]time.Time{}
	var clock time.Time
	r.job = func(ctx context.Context, m store.Monitor) []store.Event {
		mu.Lock()
		starts[m.ProjectID] = append(starts[m.ProjectID], clock)
		mu.Unlock()
		if m.ProjectID == 7 {
			<-release
		}
		return nil
	}
	ctx := context.Background()
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	prev := t0
	step := func(until time.Time) {
		for now := prev.Add(time.Second); !now.After(until); now = now.Add(time.Second) {
			mu.Lock()
			clock = now
			mu.Unlock()
			r.tick(ctx, prev, now)
			prev = now
			r.mu.Lock()
			running7 := r.slots[monitorKey{7, "https://x.example"}]
			r.mu.Unlock()
			if running7 {
				waitIdle(t, r, 1)
			} else {
				waitIdle(t, r, 0)
			}
		}
	}
	step(t0.Add(2 * interval))

	seconds := map[int]bool{}
	for id := int64(1); id <= 50; id++ {
		got := starts[id]
		if id == 7 {
			if len(got) != 1 {
				t.Errorf("monitor 7 started %d times while still running, want 1", len(got))
			}
			continue
		}
		if len(got) != 2 {
			t.Errorf("monitor %d started %d times in two intervals, want 2", id, len(got))
			continue
		}
		if d := got[1].Sub(got[0]); d != interval {
			t.Errorf("monitor %d: %v between checks, want %v", id, d, interval)
		}
		if off := got[0].Sub(t0) % interval; off != offset(id, "", interval) {
			t.Errorf("monitor %d at offset %v, want %v", id, off, offset(id, "", interval))
		}
		seconds[got[0].Second()] = true
	}
	if len(seconds) < 20 {
		t.Errorf("50 monitors start in only %d distinct seconds; want them spread", len(seconds))
	}

	close(release)
	waitIdle(t, r, 0)
	step(t0.Add(3 * interval))
	if n := len(starts[7]); n != 2 {
		t.Errorf("monitor 7 started %d times after finishing, want 2", n)
	}
}

func TestSchedulerPoolBounded(t *testing.T) {
	st := &fakeStore{}
	for id := int64(1); id <= 40; id++ {
		st.monitors = append(st.monitors, store.Monitor{ProjectID: id, Enabled: true, Origin: "https://x.example"})
	}
	r := noReads(New(st, allowAll{}, &fakeLog{}, 10*time.Second, 5*time.Second, quietLogger()))
	release := make(chan struct{})
	entered := make(chan struct{}, 80)
	var mu sync.Mutex
	active, peak := 0, 0
	r.job = func(ctx context.Context, m store.Monitor) []store.Event {
		mu.Lock()
		active++
		peak = max(peak, active)
		mu.Unlock()
		entered <- struct{}{}
		<-release
		mu.Lock()
		active--
		mu.Unlock()
		return nil
	}
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	r.tick(context.Background(), t0, t0.Add(10*time.Second))
	r.mu.Lock()
	dispatched := len(r.slots)
	r.mu.Unlock()
	// A slot that finds no free worker is skipped, never queued.
	if dispatched != workers {
		t.Fatalf("%d dispatched, want %d, the rest skipped", dispatched, workers)
	}
	for range workers {
		<-entered
	}
	if n := len(r.sem); n != workers {
		t.Errorf("%d worker slots held, want %d", n, workers)
	}
	close(release)
	waitIdle(t, r, 0)
	// Free again, the next slot finds workers.
	r.tick(context.Background(), t0.Add(10*time.Second), t0.Add(20*time.Second))
	for range workers {
		<-entered
	}
	waitIdle(t, r, 0)
	if peak != workers {
		t.Errorf("peak %d concurrent checks, want %d", peak, workers)
	}
}

func TestRunnerWritesChecksRows(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	defer up.Close()
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(404) }))
	defer down.Close()
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "secure") }))
	tlsSrv.Config.ErrorLog = discardLog()
	defer tlsSrv.Close()
	rd, _ := fakeRDAP(t, nil)

	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Hour).Format(time.RFC3339)
	st := &fakeStore{monitors: []store.Monitor{
		{ProjectID: 1, Enabled: true, Origin: up.URL, CertCheckedAt: fresh},
		{ProjectID: 2, Enabled: true, Origin: down.URL, CertCheckedAt: fresh},
		{ProjectID: 3, Enabled: true, Origin: tlsSrv.URL}, // just enabled: no cert_checked_at
	}, domains: map[domainKey]store.DomainState{
		{1, "127.0.0.1"}: {CheckedAt: fresh},
		{2, "127.0.0.1"}: {CheckedAt: fresh},
	}}
	lg := &fakeLog{}
	pool := x509.NewCertPool()
	pool.AddCert(tlsSrv.Certificate())
	r := newRunner(st, allowAll{}, lg, 60*time.Second, quietLogger(), options{
		allowLoopback: true, roots: pool, bootstrapURL: rd.URL + "/dns.json",
		now: func() time.Time { return now },
	})
	ctx := context.Background()
	r.tick(ctx, now.Add(-60*time.Second), now) // every offset falls in one interval
	waitIdle(t, r, 0)
	r.tick(ctx, now, now) // flushes what finished
	evs := lg.all()
	if len(lg.batches) != 1 {
		t.Errorf("%d batches, want 1 per tick", len(lg.batches))
	}

	byKey := map[string]store.Event{}
	for _, e := range evs {
		if e.Family != store.FamilyChecks {
			t.Errorf("family %q", e.Family)
		}
		if e.TS.IsZero() || !e.TS.Equal(e.ReceivedAt) || e.TS.Location() != time.UTC {
			t.Errorf("ts %v received %v", e.TS, e.ReceivedAt)
		}
		if id, err := uuid.Parse(e.ID); err != nil || id.Version() != 7 {
			t.Errorf("id %q not a v7 uuid", e.ID)
		}
		for k, v := range e.Attributes {
			if k == "" || k[0] == '$' || len(v) > 200 {
				t.Errorf("attribute %q=%q", k, v)
			}
		}
		byKey[fmt.Sprintf("%d/%s", e.ProjectID, e.EventName)] = e
	}
	if len(evs) != 5 {
		t.Fatalf("%d rows, want 3 uptime + cert + domain: %+v", len(evs), evs)
	}
	e := byKey["1/uptime"]
	if a := e.Attributes; a["origin"] != up.URL || a["up"] != "1" || a["status"] != "200" || a["reason"] != "" || a["error"] != "" || e.Value == nil {
		t.Errorf("up row %+v value %v", a, e.Value)
	}
	e = byKey["2/uptime"]
	if a := e.Attributes; a["origin"] != down.URL || a["up"] != "0" || a["status"] != "404" || a["reason"] != "http_4xx" || a["error"] == "" {
		t.Errorf("down row %+v", a)
	}
	if a := byKey["3/uptime"].Attributes; a["up"] != "1" {
		t.Errorf("tls row %+v", a)
	}
	c := byKey["3/cert"]
	wantExp := tlsSrv.Certificate().NotAfter.UTC().Format("2006-01-02")
	if a := c.Attributes; a["origin"] != tlsSrv.URL || a["expires"] != wantExp || a["valid"] != "1" || a["error"] != "" || c.Value == nil {
		t.Errorf("cert row %+v value %v", a, c.Value)
	}
	d := byKey["3/domain"]
	if _, ok := d.Attributes["expires"]; ok || d.Value != nil || d.Attributes["domain"] != "127.0.0.1" {
		t.Errorf("domain row for an address origin: %+v value %v, want unknown", d.Attributes, d.Value)
	}
	if cs := st.certs[3]; !cs.Valid || cs.CheckedAt != "2026-11-01T10:00:00Z" {
		t.Errorf("stored cert %+v", cs)
	}
	if ds, ok := st.domain(3, "127.0.0.1"); !ok || ds.ExpiresAt != "" || ds.CheckedAt == "" {
		t.Errorf("stored domain %+v %v", ds, ok)
	}
	if _, ok := st.certs[1]; ok {
		t.Error("cert re-checked within a day")
	}

	// A day later both daily checks are due again on every monitor; an
	// http:// origin stores a check time and writes a cert row with no value.
	now = now.Add(25 * time.Hour)
	r.tick(ctx, now.Add(-60*time.Second), now)
	waitIdle(t, r, 0)
	r.tick(ctx, now, now)
	if _, ok := st.certs[1]; !ok {
		t.Error("cert not re-checked after a day")
	}
	if st.certs[1].ExpiresAt != "" {
		t.Errorf("http origin cert %+v", st.certs[1])
	}
	certRows := map[int64]int{}
	for _, e := range lg.all() {
		if e.EventName != "cert" {
			continue
		}
		certRows[e.ProjectID]++
		if e.ProjectID != 3 && (e.Value != nil || len(e.Attributes) != 1 || e.Attributes["origin"] == "") {
			t.Errorf("http origin's cert row: value %v, attrs %v, want the origin alone", e.Value, e.Attributes)
		}
	}
	if certRows[1] != 1 || certRows[2] != 1 || certRows[3] != 2 {
		t.Errorf("cert rows per project = %v, want one each for the http origins, two for project 3", certRows)
	}
}

func TestRunnerRedirectRuleUsesMonitorOrigin(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer other.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusFound)
	}))
	defer site.Close()
	o := &recordOrigins{}
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	fresh := now.Format(time.RFC3339)
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 9, Enabled: true, Origin: site.URL, CertCheckedAt: fresh}},
		domains: map[domainKey]store.DomainState{{9, "127.0.0.1"}: {CheckedAt: fresh}}}
	lg := &fakeLog{}
	r := newRunner(st, o, lg, 60*time.Second, quietLogger(), options{allowLoopback: true, now: func() time.Time { return now }})
	r.tick(context.Background(), now.Add(-time.Minute), now)
	waitIdle(t, r, 0)
	r.tick(context.Background(), now, now)
	if len(o.calls) != 1 || o.calls[0] != [3]string{"9", other.URL, site.URL} {
		t.Errorf("RedirectAllowed calls %v", o.calls)
	}
	if evs := lg.all(); len(evs) != 1 || evs[0].Attributes["reason"] != "redirect" {
		t.Errorf("rows %+v", evs)
	}
}

type recordOrigins struct {
	mu    sync.Mutex
	calls [][3]string
}

func (o *recordOrigins) RedirectAllowed(id int64, target, req string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.calls = append(o.calls, [3]string{fmt.Sprint(id), target, req})
	return false
}

// syncBuffer is a log sink the runner's goroutines can share.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func TestRunnerWriteErrorLogged(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 1, Enabled: true, Origin: "https://x.example"}}}
	lg := &fakeLog{err: errors.New("disk full")}
	var out syncBuffer
	r := noReads(New(st, allowAll{}, lg, 10*time.Second, 5*time.Second, slog.New(slog.NewTextHandler(&out, nil))))
	r.job = func(context.Context, store.Monitor) []store.Event {
		return []store.Event{{ID: "a", ProjectID: 1, Family: store.FamilyChecks, EventName: "uptime"}}
	}
	t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	r.tick(context.Background(), t0, t0.Add(10*time.Second))
	waitIdle(t, r, 0)
	r.tick(context.Background(), t0.Add(10*time.Second), t0.Add(10*time.Second)) // must not panic
	if got := out.String(); !strings.Contains(got, "level=ERROR") || !strings.Contains(got, `msg="monitor: write check rows"`) ||
		!strings.Contains(got, `error="disk full"`) || !strings.Contains(got, "rows=1") {
		t.Errorf("log %q, want the failed write logged", got)
	}
	lg.mu.Lock()
	lg.err = nil
	lg.mu.Unlock()
	r.tick(context.Background(), t0.Add(10*time.Second), t0.Add(10*time.Second))
	if n := len(lg.all()); n != 0 {
		t.Errorf("%d rows rewritten after a failed write, want 0 (dropped)", n)
	}
}

func TestRunStopsAndFlushes(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{
		{ProjectID: 1, Enabled: true, Origin: "https://slow.example"},
		{ProjectID: 2, Enabled: true, Origin: "https://quick.example"},
	}}
	lg := &fakeLog{}
	r := noReads(New(st, allowAll{}, lg, 10*time.Second, 5*time.Second, quietLogger()))
	r.step = 5 * time.Millisecond
	slowStarted := make(chan struct{})
	quickDone := make(chan struct{})
	var once sync.Once
	r.job = func(ctx context.Context, m store.Monitor) []store.Event {
		if m.ProjectID == 2 {
			defer once.Do(func() { close(quickDone) })
			return []store.Event{{ID: uuid.NewString(), ProjectID: 2, EventName: "finished"}}
		}
		close(slowStarted)
		<-ctx.Done()
		return []store.Event{{ID: "late", ProjectID: 1}}
	}
	// Every slot is due: the clock jumps a whole interval per tick.
	var mu sync.Mutex
	clock := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	r.now = func() time.Time { mu.Lock(); defer mu.Unlock(); clock = clock.Add(10 * time.Second); return clock }
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	for _, c := range []chan struct{}{slowStarted, quickDone} {
		select {
		case <-c:
		case <-time.After(5 * time.Second):
			t.Fatal("checks did not run")
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
	var finished int
	for _, e := range lg.all() {
		if e.ID == "late" {
			t.Error("a check cut short by the cancel was written")
		}
		if e.EventName == "finished" {
			finished++
		}
	}
	if finished == 0 {
		t.Error("rows finished before the cancel were not written")
	}
}

func TestRunFlushesPendingOnStop(t *testing.T) {
	lg := &fakeLog{}
	r := New(&fakeStore{}, allowAll{}, lg, 10*time.Second, 5*time.Second, quietLogger())
	r.step = time.Hour // no tick: only the shutdown flush can write
	r.pending = []store.Event{{ID: "done-before-stop", ProjectID: 1}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	cancel()
	<-done
	if evs := lg.all(); len(evs) != 1 || evs[0].ID != "done-before-stop" {
		t.Errorf("rows written at stop %+v", evs)
	}
}

func TestRunnerUsesTheConfiguredTimeout(t *testing.T) {
	if r := New(&fakeStore{}, allowAll{}, &fakeLog{}, 10*time.Second, 7*time.Second, quietLogger()); r.timeout != 7*time.Second || r.guard.budget != 7*time.Second {
		t.Errorf("timeout %v, dial budget %v, want 7s both", r.timeout, r.guard.budget)
	}
}

func TestSlowSiteIsATimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	r := newRunner(&fakeStore{}, allowAll{}, &fakeLog{}, 60*time.Second, quietLogger(),
		options{allowLoopback: true, timeout: time.Second})
	now := time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	start := time.Now()
	evs := r.runSlot(context.Background(), store.Monitor{ProjectID: 1, Enabled: true, Origin: srv.URL})
	if a := evs[0].Attributes; a["up"] != "0" || a["reason"] != "timeout" {
		t.Errorf("row %+v, want down with reason timeout", a)
	}
	if d := time.Since(start); d < 900*time.Millisecond || d > 4*time.Second {
		t.Errorf("gave up after %v, want about the 1 s timeout", d)
	}
}

func TestRunnerKeepsDomainOnLookupFailure(t *testing.T) {
	var failing atomic.Bool
	failing.Store(true)
	var hits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dns.json" {
			fmt.Fprintf(w, `{"services":[[["com"],["%s/rdap/"]]]}`, srv.URL)
			return
		}
		hits.Add(1)
		if failing.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprint(w, `{"events":[{"eventAction":"expiration","eventDate":"2028-05-05T00:00:00Z"}]}`)
	}))
	defer srv.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer site.Close()
	_, port, _ := net.SplitHostPort(site.Listener.Addr().String())
	origin := "http://shop.example.com:" + port

	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	dayOld := now.Add(-25 * time.Hour).Format(time.RFC3339)
	const domain = "example.com"
	last := store.DomainState{ExpiresAt: "2027-03-14", CheckedAt: dayOld}
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 5, Enabled: true, Origin: origin, CertCheckedAt: dayOld}},
		domains: map[domainKey]store.DomainState{{5, domain}: last}}
	lg := &fakeLog{}
	var mu sync.Mutex
	r := newRunner(st, allowAll{}, lg, 60*time.Second, quietLogger(), options{
		resolver: fakeResolver{"shop.example.com": {"127.0.0.1"}}, allowLoopback: true,
		bootstrapURL: srv.URL + "/dns.json", now: func() time.Time { mu.Lock(); defer mu.Unlock(); return now },
	})
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		at := now
		mu.Unlock()
		r.tick(context.Background(), at.Add(-time.Minute), at)
		waitIdle(t, r, 0)
		r.tick(context.Background(), at, at)
	}
	domainRows := func() (n int) {
		for _, e := range lg.all() {
			if e.EventName == "domain" {
				n++
			}
		}
		return n
	}

	advance(0)
	if hits.Load() != 1 {
		t.Fatalf("%d RDAP queries, want 1", hits.Load())
	}
	if d, _ := st.domain(5, domain); d != last {
		t.Errorf("a failed lookup stored %+v", d)
	}
	if n := domainRows(); n != 0 {
		t.Errorf("%d domain rows after a failed lookup, want 0", n)
	}

	advance(30 * time.Minute) // within dailyRetry: no new lookup
	if hits.Load() != 1 {
		t.Errorf("%d RDAP queries within the retry wait, want 1", hits.Load())
	}

	failing.Store(false)
	advance(31 * time.Minute) // past dailyRetry: retried
	if hits.Load() != 2 {
		t.Errorf("%d RDAP queries after the retry wait, want 2", hits.Load())
	}
	if d, _ := st.domain(5, domain); d.ExpiresAt != "2028-05-05" {
		t.Errorf("stored domain after the retry %+v", d)
	}
	if n := domainRows(); n != 1 {
		t.Errorf("%d domain rows after the retry, want 1", n)
	}
}

// A failed certificate read says nothing about the certificate: the last
// date stands, the failure is stored apart, no row is written, and it is
// tried again after dailyRetry. The domain check keeps its own schedule.
func TestRunnerKeepsCertOnFailedRead(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	origin := "https://" + addr

	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	dayOld := now.Add(-25 * time.Hour).Format(time.RFC3339)
	fresh := now.Format(time.RFC3339)
	st := &fakeStore{monitors: []store.Monitor{
		{ProjectID: 5, Enabled: true, Origin: origin, CertExpiresAt: "2027-03-14T00:00:00Z", CertIssuer: "R3",
			CertValid: true, CertCheckedAt: dayOld},
		{ProjectID: 6, Enabled: true, Origin: origin}, // no certificate read yet
	}, domains: map[domainKey]store.DomainState{{5, "127.0.0.1"}: {CheckedAt: fresh}, {6, "127.0.0.1"}: {CheckedAt: fresh}}}
	lg := &fakeLog{}
	var mu sync.Mutex
	r := newRunner(st, allowAll{}, lg, 60*time.Second, quietLogger(), options{
		allowLoopback: true, bootstrapURL: "http://127.0.0.1:1/dns.json",
		now: func() time.Time { mu.Lock(); defer mu.Unlock(); return now },
	})
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		at := now
		mu.Unlock()
		r.tick(context.Background(), at.Add(-time.Minute), at)
		waitIdle(t, r, 0)
		r.tick(context.Background(), at, at)
	}
	certRows := func() (n int) {
		for _, e := range lg.all() {
			if e.EventName == "cert" {
				n++
			}
		}
		return n
	}

	advance(0)
	if st.certWrites != 0 {
		t.Errorf("a failed read stored readings: %+v", st.certs)
	}
	if st.monitors[0].CertCheckedAt != dayOld {
		t.Errorf("checked_at %q, want it left at %q", st.monitors[0].CertCheckedAt, dayOld)
	}
	if st.certErrs[5] == "" {
		t.Error("the failure did not reach the store")
	}
	if n := certRows(); n != 0 {
		t.Errorf("%d cert rows after a failed read, want 0", n)
	}

	delete(st.certErrs, 5)
	advance(30 * time.Minute) // within dailyRetry: not tried
	if st.certErrs[5] != "" {
		t.Error("tried again within the retry wait")
	}

	// The site comes back, on the same address.
	back, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("the port was taken: %v", err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Listener.Close()
	srv.Listener = back
	srv.Config.ErrorLog = discardLog()
	srv.StartTLS()
	defer srv.Close()

	advance(31 * time.Minute) // past dailyRetry: tried, and read
	if c := st.certs[5]; c.ExpiresAt == "" {
		t.Errorf("stored after the retry %+v", c)
	}
	if n := certRows(); n != 2 {
		t.Errorf("%d cert rows after the retry, want 2 (one per monitor)", n)
	}
	if d, _ := st.domain(6, "127.0.0.1"); d.CheckedAt != fresh {
		t.Error("a certificate never read dragged a fresh domain check along")
	}
}

// Enabling again reads the certificate and domain at once, whatever a
// recent attempt under the old monitor says.
func TestRunnerReenableChecksAtOnce(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer site.Close()
	rd, _ := fakeRDAP(t, nil)
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	on := store.Monitor{ProjectID: 5, Enabled: true, Origin: site.URL}
	st := &fakeStore{monitors: []store.Monitor{on}}
	r := newRunner(st, allowAll{}, &fakeLog{}, 60*time.Second, quietLogger(), options{
		allowLoopback: true, bootstrapURL: rd.URL + "/dns.json", now: func() time.Time { return now },
	})
	ctx := context.Background()
	r.tick(ctx, now.Add(-time.Minute), now)
	waitIdle(t, r, 0)
	if st.certWrites != 1 {
		t.Fatalf("%d readings stored, want 1", st.certWrites)
	}
	st.monitors = nil // disabled
	r.tick(ctx, now, now.Add(time.Second))
	st.monitors = []store.Monitor{on} // enabled again: the store cleared the check times
	r.tick(ctx, now.Add(time.Second), now.Add(time.Minute))
	waitIdle(t, r, 0)
	if st.certWrites != 2 {
		t.Errorf("%d readings stored after enabling again, want 2", st.certWrites)
	}
}

func TestDue(t *testing.T) {
	iv := 30 * time.Second
	base := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	off := 7 * time.Second
	if !due(base.Add(6*time.Second), base.Add(7*time.Second), iv, off) {
		t.Error("slot at the end of the window not due")
	}
	if due(base.Add(7*time.Second), base.Add(8*time.Second), iv, off) {
		t.Error("slot at the start of the window due (counted twice)")
	}
	if due(base.Add(8*time.Second), base.Add(36*time.Second), iv, off) {
		t.Error("no slot in (8s,36s] but due")
	}
	if !due(base.Add(8*time.Second), base.Add(37*time.Second), iv, off) {
		t.Error("slot at 37s not due")
	}
	for id := int64(0); id < 100; id++ {
		if o := offset(id, "https://x.example", iv); o < 0 || o >= iv {
			t.Fatalf("offset %v outside [0,%v)", o, iv)
		}
	}
}

func TestRunnerDomainRow(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer site.Close()
	rd, _ := fakeRDAP(t, map[string]string{
		"example.com": `{"events":[{"eventAction":"expiration","eventDate":"2027-03-14T04:00:00Z"}]}`,
	})
	_, port, _ := net.SplitHostPort(site.Listener.Addr().String())
	origin := "http://shop.example.com:" + port
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 4, Enabled: true, Origin: origin}}}
	lg := &fakeLog{}
	r := newRunner(st, allowAll{}, lg, 60*time.Second, quietLogger(), options{
		resolver: fakeResolver{"shop.example.com": {"127.0.0.1"}}, allowLoopback: true,
		bootstrapURL: rd.URL + "/dns.json", now: func() time.Time { return now },
	})
	r.tick(context.Background(), now.Add(-time.Minute), now)
	waitIdle(t, r, 0)
	r.tick(context.Background(), now, now)
	var names []string
	for _, e := range lg.all() {
		names = append(names, e.EventName)
		if e.EventName == "domain" {
			if e.Attributes["domain"] != "example.com" || e.Attributes["expires"] != "2027-03-14" || e.Value == nil || *e.Value != 133 {
				t.Errorf("domain row %+v value %v", e.Attributes, e.Value)
			}
		}
		if e.EventName == "uptime" && e.Attributes["up"] != "1" {
			t.Errorf("uptime row %+v", e.Attributes)
		}
	}
	if len(names) != 3 {
		t.Errorf("rows %v, want uptime, an empty cert (http has none) and domain", names)
	}
	if d, _ := st.domain(4, "example.com"); d.ExpiresAt != "2027-03-14" {
		t.Errorf("stored domain %+v", d)
	}
	if c := st.certs[4]; c.CheckedAt == "" || c.ExpiresAt != "" {
		t.Errorf("stored cert for http origin %+v", c)
	}
}

// hopServer redirects n times (/?n=0 .. /?n=n-1) and then answers.
func hopServer(n int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var i int
		fmt.Sscanf(r.URL.Query().Get("n"), "%d", &i)
		if i < n {
			http.Redirect(w, r, fmt.Sprintf("/?n=%d", i+1), http.StatusFound)
			return
		}
		fmt.Fprint(w, "ok")
	}))
}

func redirectsRunner(st *fakeStore) *Runner {
	return newRunner(st, allowAll{}, &fakeLog{}, 60*time.Second, quietLogger(), options{allowLoopback: true})
}

func TestUptimeRowCarriesRedirects(t *testing.T) {
	srv := hopServer(3)
	defer srv.Close()
	st := &fakeStore{}
	r := redirectsRunner(st)
	m := store.Monitor{ProjectID: 1, Enabled: true, Origin: srv.URL}
	r.now = func() time.Time { return time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC) }
	evs := r.runSlot(context.Background(), m)
	if got := evs[0].Attributes["redirects"]; got != "3" {
		t.Errorf("redirects %q, want 3", got)
	}
	plain := hopServer(0)
	defer plain.Close()
	m.Origin = plain.URL
	if got := r.runSlot(context.Background(), m)[0].Attributes["redirects"]; got != "0" {
		t.Errorf("redirects %q, want 0", got)
	}
}

// A check works from the snapshot its slot took, which an overlapping check
// may have outdated: it writes its count whatever the snapshot says, and the
// store skips the write when the value already stands.
func TestRedirectsWrittenByEveryAnsweredCheck(t *testing.T) {
	srv := hopServer(3)
	defer srv.Close()
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 1, Enabled: true, Origin: srv.URL}}}
	r := redirectsRunner(st)
	now := time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	snapshot := st.monitors[0]
	r.runSlot(context.Background(), snapshot)
	if st.redirects[1] != 3 || st.redirectWrites != 1 {
		t.Fatalf("stored %v after %d writes, want 3 after 1", st.redirects, st.redirectWrites)
	}
	// A later check that sees no redirect, from the same zero snapshot.
	plain := hopServer(0)
	defer plain.Close()
	snapshot.Origin = plain.URL
	st.monitors[0].Origin = plain.URL
	r.runSlot(context.Background(), snapshot)
	if st.monitors[0].Redirects != 0 || st.redirectWrites != 2 {
		t.Errorf("stored %d after %d writes: a later zero must overwrite an earlier three", st.monitors[0].Redirects, st.redirectWrites)
	}
}

func TestRedirectsKeptThroughADialFailure(t *testing.T) {
	srv := hopServer(0)
	url := srv.URL
	srv.Close() // nothing listens: connection refused
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 1, Enabled: true, Origin: url, Redirects: 4}}}
	r := redirectsRunner(st)
	now := time.Date(2026, 11, 1, 1, 0, 0, 0, time.UTC)
	r.now = func() time.Time { return now }
	evs := r.runSlot(context.Background(), st.monitors[0])
	if evs[0].Attributes["up"] != "0" || evs[0].Attributes["redirects"] != "0" {
		t.Errorf("row %+v, want down with redirects 0", evs[0].Attributes)
	}
	if st.redirectWrites != 0 || st.monitors[0].Redirects != 4 {
		t.Errorf("%d writes, stored %d: a dial failure must leave the count", st.redirectWrites, st.monitors[0].Redirects)
	}
}

// tickOnce ticks with no slot due, waits for what started, and flushes.
func tickOnce(t *testing.T, r *Runner, now time.Time) {
	t.Helper()
	r.tick(context.Background(), now, now)
	waitIdle(t, r, 0)
	r.tick(context.Background(), now, now)
}

func namesOf(evs []store.Event) []string {
	var names []string
	for _, e := range evs {
		names = append(names, e.EventName)
	}
	slices.Sort(names)
	return names
}

// Every availability check keeps its result on the row, up or down, on a schedule
// or by hand; Settings reads it from there.
func TestEveryCheckKeepsItsResult(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	defer up.Close()
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer down.Close()
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	const at = "2026-11-01T10:00:00Z"
	check := func(res store.MonitorResult, wantUp bool, wantStatus int, wantReason string) {
		t.Helper()
		if res.CheckedAt != at || res.Up != wantUp || res.Status != wantStatus || res.Reason != wantReason || (res.Error == "") == !wantUp || res.MS < 0 {
			t.Errorf("result = %+v, want up %t, status %d, reason %q", res, wantUp, wantStatus, wantReason)
		}
	}
	st := &fakeStore{}
	r := noReads(newRunner(st, allowAll{}, &fakeLog{}, time.Hour, quietLogger(), options{allowLoopback: true, now: func() time.Time { return now }}))

	t.Run("scheduled", func(t *testing.T) {
		r.runSlot(context.Background(), store.Monitor{ProjectID: 1, Enabled: true, Origin: up.URL})
		r.runSlot(context.Background(), store.Monitor{ProjectID: 1, Enabled: true, Origin: down.URL})
		upRes, downRes := st.lasts(1, up.URL), st.lasts(1, down.URL)
		if len(upRes) != 1 || len(downRes) != 1 {
			t.Fatalf("results %+v, %+v, want one each", upRes, downRes)
		}
		check(upRes[0], true, 200, "")
		check(downRes[0], false, 503, ReasonHTTP5xx)
	})
	t.Run("manual", func(t *testing.T) {
		r.runCheck(context.Background(), store.Monitor{ProjectID: 2, Enabled: true, Origin: up.URL})
		r.runCheck(context.Background(), store.Monitor{ProjectID: 2, Enabled: true, Origin: down.URL})
		upRes, downRes := st.lasts(2, up.URL), st.lasts(2, down.URL)
		if len(upRes) != 1 || len(downRes) != 1 {
			t.Fatalf("results %+v, %+v, want one each", upRes, downRes)
		}
		check(upRes[0], true, 200, "")
		check(downRes[0], false, 503, ReasonHTTP5xx)
	})
	// Cut short by shutdown it says nothing about the site.
	t.Run("cut short", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r.runSlot(ctx, store.Monitor{ProjectID: 3, Enabled: true, Origin: up.URL})
		if got := st.lasts(3, up.URL); len(got) != 0 {
			t.Errorf("a cancelled check stored %+v", got)
		}
	})
	// Dated no earlier than its request, or it would read as a check that did not run.
	t.Run("clock stepped back", func(t *testing.T) {
		req := now.Add(time.Minute).Format(time.RFC3339)
		r.runSlot(context.Background(), store.Monitor{ProjectID: 4, Enabled: true, Origin: up.URL, CheckRequestedAt: req})
		if got := st.lasts(4, up.URL); len(got) != 1 || got[0].CheckedAt != req {
			t.Errorf("result %+v, want dated %s", got, req)
		}
	})
}

// TestManualCheckRunsAllThree: a request runs the availability, certificate
// and domain checks at once, outside the slot and although the daily readings
// are fresh, and records the availability result; it runs once.
func TestManualCheckRunsAllThree(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		fmt.Fprint(w, "ok")
	}))
	srv.Config.ErrorLog = discardLog()
	defer srv.Close()
	rd, _ := fakeRDAP(t, nil)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Hour).Format(time.RFC3339)
	const domain = "127.0.0.1"
	m := store.Monitor{ProjectID: 1, Enabled: true, Origin: srv.URL, CertCheckedAt: fresh, CheckRequestedAt: now.Add(-time.Second).Format(time.RFC3339)}
	st := &fakeStore{monitors: []store.Monitor{m}, domains: map[domainKey]store.DomainState{{1, domain}: {CheckedAt: fresh}}}
	lg := &fakeLog{}
	r := newRunner(st, allowAll{}, lg, time.Hour, quietLogger(), options{
		allowLoopback: true, roots: pool, bootstrapURL: rd.URL + "/dns.json", now: func() time.Time { return now },
	})
	// A daily retry wait does not hold it back either.
	r.tried[certKey(m)] = now
	r.tried[readKey{1, "domain", domain}] = now
	tickOnce(t, r, now)
	if got := namesOf(lg.all()); !slices.Equal(got, []string{"cert", "domain", "uptime"}) {
		t.Errorf("rows = %v, want all three", got)
	}
	if d, _ := st.domain(1, domain); st.certWrites != 1 || d.CheckedAt != now.Format(time.RFC3339) {
		t.Errorf("readings not stored: %d cert writes, domain %+v", st.certWrites, d)
	}
	if got := st.finishes(1, srv.URL); !slices.Equal(got, []string{"2026-11-01T10:00:00Z"}) {
		t.Errorf("finished = %v", got)
	}
	res := st.lasts(1, srv.URL)
	if len(res) != 1 {
		t.Fatalf("%d results, want 1", len(res))
	}
	if !res[0].Up || res[0].Status != 200 || res[0].Reason != "" || res[0].Error != "" || res[0].CheckedAt != "2026-11-01T10:00:00Z" {
		t.Errorf("result = %+v", res[0])
	}
	// On the row by the time the request reads as ended.
	if !slices.Equal(st.finishedWith, []int{1}) {
		t.Errorf("results stored when the check ended = %v, want the one", st.finishedWith)
	}
	if hits.Load() != 1 {
		t.Errorf("%d requests to the site, want 1", hits.Load())
	}
	// It does not run again.
	tickOnce(t, r, now.Add(time.Second))
	if n := len(st.finishes(1, srv.URL)); n != 1 || hits.Load() != 1 {
		t.Errorf("ran again: %d results, %d requests", n, hits.Load())
	}
}

// slotClock serves a project's slots one by one, whatever its offset: a tick per
// whole interval, each given the interval's span, so one slot falls in each.
type slotClock struct {
	mu       sync.Mutex
	at       time.Time
	interval time.Duration
}

func newSlotClock(interval time.Duration) *slotClock {
	return &slotClock{at: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), interval: interval}
}

func (c *slotClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *slotClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// tick moves the clock an interval on and ticks over it.
func (c *slotClock) tick(r *Runner) {
	prev := c.now()
	c.advance(c.interval)
	r.tick(context.Background(), prev, c.now())
}

func (c *slotClock) next(t *testing.T, r *Runner) {
	t.Helper()
	c.tick(r)
	waitIdle(t, r, 0)
}

// recordJob makes r's slots record which origin each checked, by project.
func recordJob(r *Runner) func(id int64) []string {
	var mu sync.Mutex
	got := map[int64][]string{}
	r.job = func(_ context.Context, m store.Monitor) []store.Event {
		mu.Lock()
		defer mu.Unlock()
		got[m.ProjectID] = append(got[m.ProjectID], m.Origin)
		return nil
	}
	return func(id int64) []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got[id])
	}
}

func slotRunner(st *fakeStore, interval time.Duration) (*Runner, *slotClock) {
	c := newSlotClock(interval)
	r := noReads(newRunner(st, allowAll{}, &fakeLog{}, interval, quietLogger(), options{now: c.now}))
	return r, c
}

func on(id int64, origin string) store.Monitor {
	return store.Monitor{ProjectID: id, Enabled: true, Origin: origin}
}

const (
	originA = "https://a.example.com"
	originB = "https://b.example.com"
	originC = "https://c.example.com"
)

func TestOneMonitorIsCheckedEveryInterval(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{on(1, originA)}}
	r, c := slotRunner(st, time.Minute)
	checks := recordJob(r)
	for range 3 {
		c.next(t, r)
	}
	if got := checks(1); !slices.Equal(got, []string{originA, originA, originA}) {
		t.Errorf("checks = %v", got)
	}
}

// A project's monitors take turns, in origin order, one per interval.
func TestAProjectsMonitorsTakeTurns(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{on(1, originA), on(1, originB), on(1, originC)}}
	r, c := slotRunner(st, time.Minute)
	checks := recordJob(r)
	var got []string
	for range 6 {
		c.next(t, r)
		all := checks(1)
		got = append(got, all[len(all)-1])
	}
	for i, origin := range got[:3] {
		if got[i+3] != origin {
			t.Errorf("turns = %v, want a repeating cycle of three", got)
			break
		}
	}
	sorted := slices.Clone(got[:3])
	slices.Sort(sorted)
	if want := []string{originA, originB, originC}; !slices.Equal(sorted, want) {
		t.Errorf("one round = %v, want each of %v once", got[:3], want)
	}
	if all := checks(1); len(all) != 6 {
		t.Errorf("%d checks in 6 intervals, want 6", len(all))
	}
}

// Each project has its own turn: one project's monitors do not slow another's.
func TestEachProjectHasItsOwnTurn(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{on(1, originA), on(1, originB), on(2, originA)}}
	r, c := slotRunner(st, time.Minute)
	checks := recordJob(r)
	for range 4 {
		c.next(t, r)
	}
	if n := len(checks(1)); n != 4 {
		t.Errorf("project 1: %d checks in 4 intervals, want 4", n)
	}
	if got := checks(2); !slices.Equal(got, []string{originA, originA, originA, originA}) {
		t.Errorf("project 2: checks = %v, want its one monitor every interval", got)
	}
}

// The alerts are told how far apart a rotation really spaces the checks.
func TestAlertsGetTheRealSpacing(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer site.Close()
	m := store.Monitor{ProjectID: 3, Enabled: true, Origin: site.URL}
	st := &fakeStore{monitors: []store.Monitor{m, on(3, originB), on(3, originC)}}
	r := redirectsRunner(st)
	calls := &alertCalls{}
	r.WithAlerts(calls)
	ms, err := st.ListEnabledMonitors(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	r.setRotations(ms)
	r.availability(context.Background(), m)
	if want := 3 * r.interval; calls.every != want {
		t.Errorf("spacing = %v, want %v for three monitors", calls.every, want)
	}
}

// turnOf never indexes out of the list, whatever the clock says: a host with
// no battery clock can start at the epoch, and a slot before it is negative.
func TestTurnOfAClockBeforeTheEpoch(t *testing.T) {
	ms := []store.Monitor{on(1, originA), on(1, originB), on(1, originC)}
	for _, at := range []time.Time{time.Unix(0, 0), time.Unix(-1, 0), time.Unix(-7200, 0)} {
		got := turnOf(ms, at, time.Minute)
		if !slices.ContainsFunc(ms, func(m store.Monitor) bool { return m.Origin == got.Origin }) {
			t.Errorf("turnOf at %v = %q", at, got.Origin)
		}
	}
}

// The daily reads follow each monitor's own slot, not the rotation: a project
// with many sites still reads each certificate on time.
func TestReadsDoNotWaitForATurn(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{on(1, originA), on(1, originB), on(1, originC)}}
	c := newSlotClock(time.Minute)
	r := newRunner(st, allowAll{}, &fakeLog{}, time.Minute, quietLogger(), options{now: c.now})
	r.job = func(context.Context, store.Monitor) []store.Event { return nil }
	r.readDomain = func(context.Context, int64, string, time.Time) []store.Event { return nil }
	var mu sync.Mutex
	read := map[string]bool{}
	r.readCert = func(_ context.Context, m store.Monitor, _ time.Time) []store.Event {
		mu.Lock()
		defer mu.Unlock()
		read[m.Origin] = true
		return nil
	}
	c.next(t, r) // one interval: one availability check, three certificates
	mu.Lock()
	defer mu.Unlock()
	if len(read) != 3 {
		t.Errorf("certificates read in one interval: %v, want all three", read)
	}
}

// The rows of an interval do not grow with the monitors: one per project.
func TestRowsPerIntervalDoNotGrowWithMonitors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	_, port, _ := net.SplitHostPort(u.Host)
	resolver := fakeResolver{}
	var ms []store.Monitor
	for _, host := range []string{"a.example.com", "b.example.com", "c.example.com", "d.example.com", "e.example.com"} {
		resolver[host] = []string{"127.0.0.1"}
		ms = append(ms, on(1, "http://"+host+":"+port))
	}
	st := &fakeStore{monitors: ms}
	lg := &fakeLog{}
	c := newSlotClock(time.Minute)
	r := noReads(newRunner(st, allowAll{}, lg, time.Minute, quietLogger(), options{resolver: resolver, allowLoopback: true, now: c.now}))
	for range 10 {
		c.next(t, r)
	}
	tickOnce(t, r, c.now())
	rows := lg.all()
	if len(rows) != 10 {
		t.Fatalf("%d rows in 10 intervals of 5 monitors, want 10", len(rows))
	}
	seen := map[string]int{}
	for _, e := range rows {
		seen[e.Attributes["origin"]]++
	}
	if len(seen) != 5 {
		t.Errorf("rows by origin = %v, want all five, twice each", seen)
	}
	for o, n := range seen {
		if n != 2 {
			t.Errorf("%s: %d rows, want 2", o, n)
		}
	}
}

// A monitor switched off leaves the rotation, so the others come round sooner.
func TestDisabledMonitorIsNotChecked(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{on(1, originA), on(1, originB)}}
	r, c := slotRunner(st, time.Minute)
	checks := recordJob(r)
	c.next(t, r)
	before := len(checks(1))
	st.setEnabled(on(1, originA))
	c.next(t, r)
	c.next(t, r)
	if got, want := checks(1)[before:], []string{originA, originA}; !slices.Equal(got, want) {
		t.Errorf("checks = %v, want %v", got, want)
	}
}

// A monitor whose check is still running skips its own turn; a hanging site
// delays no other monitor, in its project or another.
func TestHangingSiteDelaysNoOtherMonitor(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{on(1, originA), on(1, originB), on(2, originA)}}
	r, c := slotRunner(st, time.Minute)
	release := make(chan struct{})
	var mu sync.Mutex
	got := map[monitorKey]int{}
	r.job = func(_ context.Context, m store.Monitor) []store.Event {
		mu.Lock()
		got[keyOf(m)]++
		mu.Unlock()
		if m.ProjectID == 1 && m.Origin == originA {
			<-release
		}
		return nil
	}
	// hanging is how many of the running checks are the hanging site's: 0
	// before its first turn, 1 from then on.
	hanging := func() int {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.slots[monitorKey{1, originA}] {
			return 1
		}
		return 0
	}
	for range 4 {
		c.tick(r)
		// Everything but the hanging check ends before the next slot. Counted
		// apart: the first turn may be the other monitor's, and waiting for
		// one check left would then leave project 2's running into its next
		// slot, which it skips.
		deadline := time.Now().Add(5 * time.Second)
		for r.inflight() > hanging() {
			if time.Now().After(deadline) {
				t.Fatal("a check other than the hanging one did not finish")
			}
			time.Sleep(time.Millisecond)
		}
	}
	close(release)
	waitIdle(t, r, 0)
	c.next(t, r)
	c.next(t, r)
	mu.Lock()
	defer mu.Unlock()
	if n := got[monitorKey{1, originA}]; n != 2 {
		t.Errorf("the hanging monitor ran %d times, want 2 (its second turn skipped while it hung)", n)
	}
	if n := got[monitorKey{1, originB}]; n != 3 {
		t.Errorf("project 1's other monitor ran %d times, want 3, every turn it had", n)
	}
	if n := got[monitorKey{2, originA}]; n != 6 {
		t.Errorf("project 2's monitor ran %d times, want 6", n)
	}
}

// Daily reads stuck on their pool hold no availability check back, in this
// project or another, however many there are, and at most readWorkers run.
func TestDailyReadsDoNotDelayAvailability(t *testing.T) {
	var ms []store.Monitor
	for i := range 30 {
		ms = append(ms, on(1, fmt.Sprintf("https://s%02d.example%d.com", i, i)))
	}
	ms = append(ms, on(2, originA))
	st := &fakeStore{monitors: ms}
	c := newSlotClock(time.Minute)
	r := newRunner(st, allowAll{}, &fakeLog{}, time.Minute, quietLogger(), options{now: c.now})
	checks := recordJob(r)
	release := make(chan struct{})
	var active, peak, reads atomic.Int32
	read := func() []store.Event {
		reads.Add(1)
		n := active.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		<-release
		active.Add(-1)
		return nil
	}
	r.readCert = func(context.Context, store.Monitor, time.Time) []store.Event { return read() }
	r.readDomain = func(context.Context, int64, string, time.Time) []store.Event { return read() }
	for range 3 {
		c.tick(r)
		// Every availability check of the slot ends while the reads stay stuck.
		deadline := time.Now().Add(5 * time.Second)
		for {
			r.mu.Lock()
			n := len(r.slots)
			r.mu.Unlock()
			if n == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("an availability check is stuck behind the reads")
			}
			time.Sleep(time.Millisecond)
		}
	}
	if got := checks(1); len(got) != 3 {
		t.Errorf("project 1's checks = %d, want one of its 30 monitors in each of 3 slots", len(got))
	}
	if got := checks(2); len(got) != 3 {
		t.Errorf("project 2's checks = %v, want one per slot", got)
	}
	for reads.Load() < readWorkers {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	if n := reads.Load(); n != readWorkers {
		t.Errorf("%d reads started on a stuck pool, want %d", n, readWorkers)
	}
	close(release)
	waitIdle(t, r, 0)
	// 31 certificates and 31 domains (each origin here on one of its own, but
	// project 2's), each read once though they stayed due through three slots.
	if n := reads.Load(); n != 62 {
		t.Errorf("%d reads, want 62", n)
	}
	if n := peak.Load(); n != readWorkers {
		t.Errorf("peak %d reads at once, want %d", n, readWorkers)
	}
}

func TestACertificateReadPerOrigin(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{on(1, "http://a.example.com"), on(1, "http://b.example.com"), on(2, "http://a.example.com")}}
	c := newSlotClock(time.Minute)
	r := newRunner(st, allowAll{}, &fakeLog{}, time.Minute, quietLogger(), options{now: c.now})
	r.job = func(context.Context, store.Monitor) []store.Event { return nil }
	r.readDomain = func(context.Context, int64, string, time.Time) []store.Event { return nil }
	c.next(t, r)
	if st.certWrites != 3 {
		t.Fatalf("%d certificate readings, want one per origin per project: %v", st.certWrites, st.certOrigins)
	}
	// A day's wait, not one for each of a project's slots.
	c.next(t, r)
	c.next(t, r)
	if st.certWrites != 3 {
		t.Errorf("%d certificate readings after two more slots, want 3", st.certWrites)
	}
	c.advance(dailyEvery)
	c.next(t, r)
	if st.certWrites != 6 {
		t.Errorf("%d certificate readings a day later, want 6", st.certWrites)
	}
}

// Ten subdomains share one lookup and one date; another project's are its own.
func TestTenSubdomainsMakeOneDomainQuery(t *testing.T) {
	var hits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dns.json" {
			fmt.Fprintf(w, `{"services":[[["com"],["%s/rdap/"]]]}`, srv.URL)
			return
		}
		hits.Add(1)
		fmt.Fprint(w, `{"events":[{"eventAction":"expiration","eventDate":"2028-05-05T00:00:00Z"}]}`)
	}))
	defer srv.Close()
	var ms []store.Monitor
	for i := range 10 {
		ms = append(ms, on(1, fmt.Sprintf("https://s%d.example.com", i)))
	}
	ms = append(ms, on(1, "https://example.com"))
	st := &fakeStore{monitors: ms}
	lg := &fakeLog{}
	c := newSlotClock(time.Minute)
	r := newRunner(st, allowAll{}, lg, time.Minute, quietLogger(), options{allowLoopback: true, bootstrapURL: srv.URL + "/dns.json", now: c.now})
	r.job = func(context.Context, store.Monitor) []store.Event { return nil }
	r.readCert = func(context.Context, store.Monitor, time.Time) []store.Event { return nil }
	for range 3 {
		c.next(t, r)
	}
	if n := hits.Load(); n != 1 {
		t.Errorf("%d RDAP queries, want 1", n)
	}
	if d, _ := st.domain(1, "example.com"); d.ExpiresAt != "2028-05-05" {
		t.Errorf("stored %+v", d)
	}
	tickOnce(t, r, c.now())
	rows := 0
	for _, e := range lg.all() {
		if e.EventName == "domain" {
			rows++
			if e.Attributes["domain"] != "example.com" {
				t.Errorf("domain row %+v", e.Attributes)
			}
		}
	}
	if rows != 1 {
		t.Errorf("%d domain rows, want 1", rows)
	}
	// Enabling another subdomain finds the reading fresh.
	st.setEnabled(append(slices.Clone(st.monitors), on(1, "https://new.example.com"))...)
	c.next(t, r)
	if n := hits.Load(); n != 1 {
		t.Errorf("%d RDAP queries after enabling a subdomain, want 1", n)
	}
	// A day later: one again.
	c.advance(dailyEvery)
	c.next(t, r)
	if n := hits.Load(); n != 2 {
		t.Errorf("%d RDAP queries a day later, want 2", n)
	}
	// Another project's domain is its own reading.
	st.setEnabled(on(2, "https://example.com"))
	c.next(t, r)
	if n := hits.Load(); n != 3 {
		t.Errorf("%d RDAP queries with a second project, want 3", n)
	}
}

// A main domain whose last monitor was switched off has lost its retry wait:
// enabling one again reads at once.
func TestDomainRetryWaitForgottenWithItsLastMonitor(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{on(1, originA)}}
	c := newSlotClock(time.Minute)
	r := newRunner(st, allowAll{}, &fakeLog{}, time.Minute, quietLogger(), options{now: c.now})
	r.job = func(context.Context, store.Monitor) []store.Event { return nil }
	r.readCert = func(context.Context, store.Monitor, time.Time) []store.Event { return nil }
	var reads atomic.Int32
	r.readDomain = func(context.Context, int64, string, time.Time) []store.Event { // reads nothing: stays due
		reads.Add(1)
		return nil
	}
	c.next(t, r)
	c.next(t, r)
	if n := reads.Load(); n != 1 {
		t.Fatalf("%d reads within the retry wait, want 1", n)
	}
	// Another origin on the domain takes over: the wait stands.
	st.setEnabled(on(1, originB))
	c.next(t, r)
	if n := reads.Load(); n != 1 {
		t.Fatalf("%d reads with another origin on it, want 1", n)
	}
	st.setEnabled()
	c.next(t, r)
	st.setEnabled(on(1, originA))
	c.next(t, r)
	if n := reads.Load(); n != 2 {
		t.Errorf("%d reads after enabling again, want 2", n)
	}
}

// A manual check does not move the rotation: the next turn still comes.
func TestManualCheckLeavesTheSlotAlone(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{on(1, originA), on(1, originB), on(1, originC)}}
	r, c := slotRunner(st, time.Hour)
	checks := recordJob(r)
	var manual sync.Map
	r.check = func(_ context.Context, m store.Monitor) []store.Event {
		manual.Store(m.Origin, true)
		return nil
	}
	c.next(t, r)
	// A request on c, with no slot in sight: it runs now, a slot's check not.
	st.mu.Lock()
	st.monitors[2].CheckRequestedAt = c.now().Format(time.RFC3339)
	st.mu.Unlock()
	tickOnce(t, r, c.now())
	if _, ok := manual.Load(originC); !ok {
		t.Fatal("the manual check did not run")
	}
	if got := checks(1); len(got) != 1 {
		t.Fatalf("slots = %v, want the one so far", got)
	}
	c.next(t, r)
	if got := checks(1); len(got) != 2 || got[0] == got[1] {
		t.Errorf("slots = %v, want two turns, on two monitors", got)
	}
}

// A manual check's availability, on a monitor with a project slot running, does
// not wait for it.
func TestManualCheckDoesNotWaitForTheProjectsSlot(t *testing.T) {
	st := &fakeStore{monitors: []store.Monitor{on(1, originA), on(1, originB)}}
	r, c := slotRunner(st, time.Minute)
	release := make(chan struct{})
	r.job = func(context.Context, store.Monitor) []store.Event { <-release; return nil }
	checked := make(chan string, 1)
	r.check = func(_ context.Context, m store.Monitor) []store.Event {
		checked <- m.Origin
		return nil
	}
	c.tick(r) // a's slot, which blocks
	st.mu.Lock()
	st.monitors[1].CheckRequestedAt = c.now().Format(time.RFC3339)
	st.mu.Unlock()
	r.tick(context.Background(), c.now(), c.now())
	select {
	case o := <-checked:
		if o != originB {
			t.Errorf("checked %s", o)
		}
	case <-time.After(5 * time.Second):
		t.Error("the manual check waited for the slot")
	}
	close(release)
	waitIdle(t, r, 0)
}

// TestManualCheckStandsInForTheSlot: a request and a due slot in one tick on a
// project's one monitor are one check, not two.
func TestManualCheckStandsInForTheSlot(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer srv.Close()
	rd, _ := fakeRDAP(t, nil)
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 1, Enabled: true, Origin: srv.URL, CheckRequestedAt: now.Format(time.RFC3339)}}}
	r := newRunner(st, allowAll{}, &fakeLog{}, 60*time.Second, quietLogger(), options{allowLoopback: true, bootstrapURL: rd.URL + "/dns.json", now: func() time.Time { return now }})
	r.tick(context.Background(), now.Add(-time.Minute), now) // the slot is due
	waitIdle(t, r, 0)
	if hits.Load() != 1 || len(st.lasts(1, srv.URL)) != 1 || len(st.finishes(1, srv.URL)) != 1 {
		t.Errorf("%d requests, %d results, %d finishes, want one of each", hits.Load(), len(st.lasts(1, srv.URL)), len(st.finishes(1, srv.URL)))
	}
}

// TestManualCheckWaitsForItsOwnRun: a request found while that monitor's manual
// check is running waits for the next tick, however old it gets meanwhile.
func TestManualCheckWaitsForItsOwnRun(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	const origin = "https://x.example"
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 1, Enabled: true, Origin: origin, CheckRequestedAt: now.Format(time.RFC3339)}}}
	r := noReads(newRunner(st, allowAll{}, &fakeLog{}, time.Hour, quietLogger(), options{now: func() time.Time { return now }}))
	release := make(chan struct{})
	var checks atomic.Int32
	r.check = func(context.Context, store.Monitor) []store.Event {
		checks.Add(1)
		<-release
		return nil
	}
	ctx := context.Background()
	r.tick(ctx, now, now) // it starts, and blocks
	for checks.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	r.tick(ctx, now, now.Add(time.Second))
	r.tick(ctx, now, now.Add(3*time.Minute)) // too old by now, but not to be judged while busy
	if checks.Load() != 1 || len(st.finishes(1, origin)) != 0 {
		t.Fatalf("%d checks, finished %+v while busy", checks.Load(), st.finishes(1, origin))
	}
	close(release)
	waitIdle(t, r, 0)
	if res := st.finishes(1, origin); len(res) != 1 {
		t.Fatalf("finished %+v after it finished", res)
	}
}

// TestManualCheckNotRepeatedByAStaleList: a check that finishes while the
// monitors are being listed still reads as pending in that list.
func TestManualCheckNotRepeatedByAStaleList(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 1, Enabled: true, Origin: "https://x.example", CheckRequestedAt: now.Format(time.RFC3339)}}}
	r := noReads(newRunner(st, allowAll{}, &fakeLog{}, time.Hour, quietLogger(), options{now: func() time.Time { return now }}))
	release := make(chan struct{})
	var checks atomic.Int32
	r.check = func(context.Context, store.Monitor) []store.Event {
		checks.Add(1)
		<-release
		return nil
	}
	ctx := context.Background()
	r.tick(ctx, now, now)
	for checks.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	st.onList = func() { // the list above is read; the check finishes now
		close(release)
		waitIdle(t, r, 0)
	}
	r.tick(ctx, now, now)
	st.onList = nil
	waitIdle(t, r, 0)
	if checks.Load() != 1 {
		t.Errorf("%d checks, want 1", checks.Load())
	}
}

// TestManualCheckFailedReadsKeepTheDates: a certificate or RDAP read that fails
// keeps the last dates and writes no row, and the check still finishes, with
// the availability result.
func TestManualCheckFailedReadsKeepTheDates(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	origin := "https://" + ln.Addr().String()
	ln.Close()
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	fresh := now.Add(-time.Hour).Format(time.RFC3339)
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 1, Enabled: true, Origin: origin,
		CertExpiresAt: "2027-03-14T00:00:00Z", CertCheckedAt: fresh, CheckRequestedAt: now.Format(time.RFC3339)}},
		domains: map[domainKey]store.DomainState{{1, "127.0.0.1"}: {ExpiresAt: "2027-05-01", CheckedAt: fresh}}}
	lg := &fakeLog{}
	r := newRunner(st, allowAll{}, lg, time.Hour, quietLogger(), options{allowLoopback: true, bootstrapURL: "http://127.0.0.1:1/dns.json", now: func() time.Time { return now }})
	tickOnce(t, r, now)
	if st.certWrites != 0 || st.certErrs[1] == "" {
		t.Errorf("cert writes %d, error %q: want none and a reason", st.certWrites, st.certErrs[1])
	}
	if got := namesOf(lg.all()); !slices.Contains(got, "uptime") || slices.Contains(got, "cert") {
		t.Errorf("rows = %v, want uptime and no cert", got)
	}
	if len(st.finishes(1, origin)) != 1 {
		t.Errorf("finished %v, want once", st.finishes(1, origin))
	}
	res := st.lasts(1, origin)
	if len(res) != 1 || res[0].Up || res[0].Reason != ReasonConnect || res[0].Error == "" {
		t.Errorf("results = %+v, want one, down on connect", res)
	}
}

// TestManualCheckTooOldIsDropped: a request older than 2 minutes is finished
// as not run, without checking anything.
func TestManualCheckTooOldIsDropped(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	const origin = "https://x.example"
	st := &fakeStore{monitors: []store.Monitor{
		{ProjectID: 1, Enabled: true, Origin: origin, CheckRequestedAt: now.Add(-2*time.Minute - time.Second).Format(time.RFC3339)},
		{ProjectID: 2, Enabled: true, Origin: origin, CheckRequestedAt: now.Add(-2 * time.Minute).Format(time.RFC3339)},
	}}
	lg := &fakeLog{}
	r := noReads(newRunner(st, allowAll{}, lg, time.Hour, quietLogger(), options{now: func() time.Time { return now }}))
	var checked sync.Map
	r.check = func(_ context.Context, m store.Monitor) []store.Event {
		checked.Store(m.ProjectID, true)
		return nil
	}
	tickOnce(t, r, now)
	if _, ok := checked.Load(int64(1)); ok {
		t.Error("the old request was checked")
	}
	if _, ok := checked.Load(int64(2)); !ok {
		t.Error("the request of exactly 2 minutes was not checked")
	}
	if got := st.finishes(1, origin); !slices.Equal(got, []string{"2026-11-01T10:00:00Z"}) {
		t.Errorf("finished = %v", got)
	}
	if got := st.lasts(1, origin); len(got) != 0 {
		t.Errorf("a check that did not run stored a result: %+v", got)
	}
	if len(lg.all()) != 0 {
		t.Errorf("rows %v", lg.all())
	}
}

// TestManualCheckFinishesPastItsRequest: the page waits for finished_at to
// reach requested_at, so a clock that stepped back must not leave it pending.
func TestManualCheckFinishesPastItsRequest(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	req := now.Add(time.Minute).Format(time.RFC3339)
	const origin = "https://x.example"
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 1, Enabled: true, Origin: origin, CheckRequestedAt: req}}}
	r := noReads(newRunner(st, allowAll{}, &fakeLog{}, time.Hour, quietLogger(), options{now: func() time.Time { return now }}))
	r.check = func(context.Context, store.Monitor) []store.Event { return nil }
	tickOnce(t, r, now)
	if res := st.finishes(1, origin); len(res) != 1 || res[0] != req {
		t.Errorf("finished = %+v, want at %s", res, req)
	}
}

// TestManualCheckDuringShutdown: none starts once the runner is stopping, and
// one cut short says so, under a context of its own, its rows dropped.
func TestManualCheckDuringShutdown(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	const origin = "https://x.example"
	mon := store.Monitor{ProjectID: 1, Enabled: true, Origin: origin, CheckRequestedAt: now.Format(time.RFC3339)}
	t.Run("not started", func(t *testing.T) {
		st := &fakeStore{monitors: []store.Monitor{mon}}
		r := noReads(newRunner(st, allowAll{}, &fakeLog{}, time.Hour, quietLogger(), options{now: func() time.Time { return now }}))
		var checks atomic.Int32
		r.check = func(context.Context, store.Monitor) []store.Event { checks.Add(1); return nil }
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		r.tick(ctx, now, now)
		waitIdle(t, r, 0)
		if checks.Load() != 0 {
			t.Errorf("%d checks started during shutdown", checks.Load())
		}
	})
	t.Run("cut short", func(t *testing.T) {
		st := &fakeStore{monitors: []store.Monitor{mon}}
		lg := &fakeLog{}
		r := noReads(newRunner(st, allowAll{}, lg, time.Hour, quietLogger(), options{now: func() time.Time { return now }}))
		entered := make(chan struct{})
		r.check = func(ctx context.Context, m store.Monitor) []store.Event {
			close(entered)
			<-ctx.Done()
			return []store.Event{uptimeRow(m.ProjectID, m.Origin, now, Result{})}
		}
		ctx, cancel := context.WithCancel(context.Background())
		r.tick(ctx, now, now)
		<-entered
		cancel()
		waitIdle(t, r, 0)
		if len(st.finishes(1, origin)) != 1 {
			t.Errorf("finished = %+v", st.finishes(1, origin))
		}
		if st.finishCtxErr != nil {
			t.Errorf("finished under a cancelled context: %v", st.finishCtxErr)
		}
		r.flush(context.Background())
		if len(lg.all()) != 0 {
			t.Errorf("rows kept: %v", lg.all())
		}
	})
	// Reads queued when shutdown comes never start, and write nothing.
	t.Run("queued reads", func(t *testing.T) {
		var ms []store.Monitor
		for i := range readWorkers + 3 {
			ms = append(ms, on(1, fmt.Sprintf("https://s%d.example.com", i)))
		}
		st := &fakeStore{monitors: ms}
		lg := &fakeLog{}
		r := newRunner(st, allowAll{}, lg, time.Minute, quietLogger(), options{now: func() time.Time { return now }})
		r.job = func(context.Context, store.Monitor) []store.Event { return nil }
		r.readDomain = func(context.Context, int64, string, time.Time) []store.Event { return nil }
		var started atomic.Int32
		r.readCert = func(ctx context.Context, m store.Monitor, at time.Time) []store.Event {
			started.Add(1)
			<-ctx.Done()
			return []store.Event{row(m.ProjectID, "cert", at, nil, nil)}
		}
		ctx, cancel := context.WithCancel(context.Background())
		r.tick(ctx, now.Add(-time.Minute), now)
		for started.Load() < readWorkers {
			time.Sleep(time.Millisecond)
		}
		cancel()
		waitIdle(t, r, 0)
		r.flush(context.Background())
		if len(lg.all()) != 0 {
			t.Errorf("rows kept: %v", lg.all())
		}
	})
}

// A paused runner runs nothing and writes no row, slots due or not; a request
// found pending is finished as one that did not run, so no page waits for it.
func TestPausedRunnerRunsNothingAndFinishesPendingChecks(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	st := &fakeStore{monitors: []store.Monitor{
		{ProjectID: 1, Enabled: true, Origin: originA, CheckRequestedAt: now.Format(time.RFC3339)},
		{ProjectID: 1, Enabled: true, Origin: originB},
	}}
	lg := &fakeLog{}
	r := newRunner(st, allowAll{}, lg, time.Minute, quietLogger(), options{now: func() time.Time { return now }})
	var ran atomic.Int32
	r.job = func(context.Context, store.Monitor) []store.Event { ran.Add(1); return nil }
	r.check = func(context.Context, store.Monitor) []store.Event { ran.Add(1); return nil }
	r.readCert = func(context.Context, store.Monitor, time.Time) []store.Event { ran.Add(1); return nil }
	r.readDomain = func(context.Context, int64, string, time.Time) []store.Event { ran.Add(1); return nil }
	r.Pause()
	r.tick(context.Background(), now.Add(-time.Hour), now) // every slot is due
	r.tick(context.Background(), now, now.Add(time.Second))
	waitIdle(t, r, 0)
	if ran.Load() != 0 || len(lg.all()) != 0 {
		t.Errorf("%d checks ran, %d rows written, want none", ran.Load(), len(lg.all()))
	}
	if res := st.finishes(1, originA); len(res) != 1 {
		t.Errorf("the pending request finished %+v, want once", res)
	}
	if got := st.lasts(1, originA); len(got) != 0 {
		t.Errorf("a check that did not run stored a result: %+v", got)
	}
	if got := st.finishes(1, originB); len(got) != 0 {
		t.Errorf("a monitor with no request was finished: %+v", got)
	}
}

// A manual read and a scheduled one of the same reading do not overlap: the
// manual read waits for the one in flight and runs after it, so the newest
// result is the one stored. The availability check does not wait for either.
func TestManualReadWaitsForTheScheduledReadOfTheSameKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	defer srv.Close()
	m := store.Monitor{ProjectID: 1, Enabled: true, Origin: srv.URL}
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	r := newRunner(&fakeStore{monitors: []store.Monitor{m}}, allowAll{}, &fakeLog{}, time.Hour, quietLogger(),
		options{allowLoopback: true, now: func() time.Time { return now }})
	r.readDomain = func(context.Context, int64, string, time.Time) []store.Event { return nil }
	var mu sync.Mutex
	var order []string
	entered := make(chan string, 2)
	release := make(chan struct{})
	r.readCert = func(_ context.Context, _ store.Monitor, _ time.Time) []store.Event {
		mu.Lock()
		who := "scheduled"
		if len(order) > 0 {
			who = "manual"
		}
		order = append(order, who+" start")
		mu.Unlock()
		entered <- who
		if who == "scheduled" {
			<-release
		}
		mu.Lock()
		order = append(order, who+" end")
		mu.Unlock()
		return nil
	}
	ctx := context.Background()
	r.startRead(ctx, certKey(m), now, func(ctx context.Context, at time.Time) []store.Event { return r.readCert(ctx, m, at) })
	if who := <-entered; who != "scheduled" {
		t.Fatalf("first read = %s", who)
	}
	done := make(chan struct{})
	go func() { r.runCheck(ctx, m); close(done) }()
	select {
	case who := <-entered:
		t.Fatalf("the %s read started while the scheduled one was still running", who)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	<-done
	waitIdle(t, r, 0)
	mu.Lock()
	defer mu.Unlock()
	want := []string{"scheduled start", "scheduled end", "manual start", "manual end"}
	if !slices.Equal(order, want) {
		t.Errorf("order = %v, want %v", order, want)
	}
}

// alertCalls records what the runner reports to the alerts.
type alertCalls struct {
	mu      sync.Mutex
	uptimes []alertUptime
	certs   []inbox.CertReading
	domains []alertDomain
	every   time.Duration
}

type alertUptime struct {
	origin, reason, errText string
	up                      bool
	at                      time.Time
}

type alertDomain struct {
	domain, errText, expiresAt string
	ok                         bool
}

func (a *alertCalls) Uptime(_ context.Context, _ int64, origin string, up bool, reason, errText string, at time.Time, every time.Duration) {
	a.mu.Lock()
	a.every = every
	a.mu.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.uptimes = append(a.uptimes, alertUptime{origin, reason, errText, up, at})
}

func (a *alertCalls) Cert(_ context.Context, _ int64, _ string, c inbox.CertReading, _ time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.certs = append(a.certs, c)
}

func (a *alertCalls) Domain(_ context.Context, _ int64, domain string, ok bool, errText, expiresAt string, _ time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.domains = append(a.domains, alertDomain{domain, errText, expiresAt, ok})
}

func TestAlertsUptime(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer site.Close()
	broken := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no", http.StatusInternalServerError)
	}))
	defer broken.Close()
	for _, tc := range []struct {
		name, origin string
		up           bool
	}{{"up", site.URL, true}, {"down", broken.URL, false}} {
		m := store.Monitor{ProjectID: 3, Enabled: true, Origin: tc.origin}
		st := &fakeStore{monitors: []store.Monitor{m}}
		al := &alertCalls{}
		r := redirectsRunner(st)
		r.WithAlerts(al)
		r.availability(context.Background(), m)
		if len(al.uptimes) != 1 {
			t.Fatalf("%s: %d Uptime calls, want 1", tc.name, len(al.uptimes))
		}
		got, last := al.uptimes[0], st.lasts(3, m.Origin)
		if got.up != tc.up || len(last) != 1 || got.reason != last[0].Reason || got.errText != last[0].Error {
			t.Errorf("%s: Uptime %+v, stored %+v", tc.name, got, last)
		}
		if !tc.up && got.reason == "" {
			t.Errorf("%s: down with no reason", tc.name)
		}
	}
}

// A check that ends after its monitor was disabled, removed or its project
// archived reports nothing: the notification could not be taken back.
func TestAlertsSkippedWhenMonitorNotLive(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer site.Close()
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tlsSrv.Close()
	rd, _ := fakeRDAP(t, map[string]string{
		"example.com": `{"events":[{"eventAction":"expiration","eventDate":"2027-03-14T04:00:00Z"}]}`,
	})
	al := &alertCalls{}
	st := &fakeStore{} // the monitor was disabled while the checks ran
	r := newRunner(st, allowAll{}, &fakeLog{}, time.Minute, quietLogger(), options{
		allowLoopback: true, bootstrapURL: rd.URL + "/dns.json", now: func() time.Time { return now },
	})
	r.WithAlerts(al)
	r.availability(context.Background(), store.Monitor{ProjectID: 3, Enabled: true, Origin: site.URL})
	r.cert(context.Background(), store.Monitor{ProjectID: 3, Enabled: true, Origin: tlsSrv.URL}, now)
	r.domain(context.Background(), 3, "example.com", now)
	if len(al.uptimes)+len(al.certs)+len(al.domains) != 0 {
		t.Errorf("alerts after disable: %+v", al)
	}
	// Another project's monitor on the same domain does not keep it live.
	st.monitors = []store.Monitor{{ProjectID: 4, Enabled: true, Origin: "https://example.com"}}
	r.domain(context.Background(), 3, "example.com", now)
	if len(al.domains) != 0 {
		t.Errorf("domain alert for a project with no monitor on it: %+v", al.domains)
	}
}

func TestAlertsNotCalledOnShutdown(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer site.Close()
	al := &alertCalls{}
	r := redirectsRunner(&fakeStore{})
	r.WithAlerts(al)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r.availability(ctx, store.Monitor{ProjectID: 3, Origin: site.URL})
	if len(al.uptimes) != 0 {
		t.Errorf("%d Uptime calls after shutdown", len(al.uptimes))
	}
}

func TestAlertsCert(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)

	// No certificate at all: nothing listens.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "https://" + ln.Addr().String()
	ln.Close()
	al := &alertCalls{}
	r := redirectsRunner(&fakeStore{monitors: []store.Monitor{{ProjectID: 3, Enabled: true, Origin: closed}}})
	r.WithAlerts(al)
	r.cert(context.Background(), store.Monitor{ProjectID: 3, Origin: closed}, now)
	if len(al.certs) != 1 || al.certs[0].Read || al.certs[0].Error == "" {
		t.Errorf("no certificate: %+v", al.certs)
	}

	// A certificate the runner does not trust: read, not valid.
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tls.Close()
	al = &alertCalls{}
	r = redirectsRunner(&fakeStore{monitors: []store.Monitor{{ProjectID: 3, Enabled: true, Origin: tls.URL}}})
	r.WithAlerts(al)
	r.cert(context.Background(), store.Monitor{ProjectID: 3, Origin: tls.URL}, time.Now())
	if len(al.certs) != 1 || !al.certs[0].Read || al.certs[0].Valid || al.certs[0].ExpiresAt == "" {
		t.Errorf("invalid certificate: %+v", al.certs)
	}

	// An http origin has no certificate to report.
	al = &alertCalls{}
	r = redirectsRunner(&fakeStore{})
	r.WithAlerts(al)
	r.cert(context.Background(), store.Monitor{ProjectID: 3, Origin: "http://example.com"}, now)
	if len(al.certs) != 0 {
		t.Errorf("http origin: %+v", al.certs)
	}
}

func TestAlertsDomain(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	rd, _ := fakeRDAP(t, map[string]string{
		"example.com": `{"events":[{"eventAction":"expiration","eventDate":"2027-03-14T04:00:00Z"}]}`,
	})
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer failing.Close()
	newR := func(bootstrap string) (*Runner, *alertCalls) {
		al := &alertCalls{}
		st := &fakeStore{monitors: []store.Monitor{
			{ProjectID: 3, Enabled: true, Origin: "https://example.com"},
			{ProjectID: 3, Enabled: true, Origin: "http://127.0.0.1"},
		}}
		r := newRunner(st, allowAll{}, &fakeLog{}, time.Minute, quietLogger(), options{
			allowLoopback: true, bootstrapURL: bootstrap, now: func() time.Time { return now },
		})
		r.WithAlerts(al)
		return r, al
	}

	r, al := newR(rd.URL + "/dns.json")
	r.domain(context.Background(), 3, "example.com", now)
	if len(al.domains) != 1 || !al.domains[0].ok || al.domains[0].expiresAt != "2027-03-14" || al.domains[0].domain != "example.com" {
		t.Errorf("success: %+v", al.domains)
	}

	// An address has no RDAP: unknown, which is no failure.
	r, al = newR(rd.URL + "/dns.json")
	r.domain(context.Background(), 3, "127.0.0.1", now)
	if len(al.domains) != 1 || !al.domains[0].ok || al.domains[0].errText != "" || al.domains[0].expiresAt != "" {
		t.Errorf("unknown: %+v", al.domains)
	}

	// A failed lookup.
	r, al = newR(failing.URL + "/dns.json")
	r.domain(context.Background(), 3, "example.com", now)
	if len(al.domains) != 1 || al.domains[0].ok || al.domains[0].errText == "" {
		t.Errorf("failure: %+v", al.domains)
	}
}

func TestCertDueHourlyWhenInvalid(t *testing.T) {
	now := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	at := func(d time.Duration) string { return now.Add(-d).Format(time.RFC3339) }
	invalid := func(d time.Duration) store.Monitor {
		return store.Monitor{CertExpiresAt: "2027-03-14T00:00:00Z", CertValid: false, CertCheckedAt: at(d)}
	}
	valid := func(d time.Duration) store.Monitor {
		return store.Monitor{CertExpiresAt: "2027-03-14T00:00:00Z", CertValid: true, CertCheckedAt: at(d)}
	}
	for _, tc := range []struct {
		name string
		m    store.Monitor
		want bool
	}{
		{"invalid, 30m", invalid(30 * time.Minute), false},
		{"invalid, 1h", invalid(time.Hour), true},
		{"valid, 1h", valid(time.Hour), false},
		{"valid, 24h", valid(24 * time.Hour), true},
		{"never read", store.Monitor{}, true},
		{"no expiry, 1h", store.Monitor{CertCheckedAt: at(time.Hour)}, false},
	} {
		if got := certDue(tc.m, now); got != tc.want {
			t.Errorf("%s: certDue = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// notifyStore is an in-memory inbox.TrackerStore that keeps what the
// Tracker sends.
type notifyStore struct {
	mu     sync.Mutex
	states map[string]store.NotifyState
	sent   []store.NewNotification
}

func (n *notifyStore) ListNotifyStates(context.Context) ([]store.NotifyState, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := make([]store.NotifyState, 0, len(n.states))
	for _, s := range n.states {
		out = append(out, s)
	}
	return out, nil
}

func (n *notifyStore) PutNotifyState(_ context.Context, s store.NotifyState, nn *store.NewNotification) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.states == nil {
		n.states = map[string]store.NotifyState{}
	}
	n.states[fmt.Sprint(s.ProjectID, s.Kind, s.Subject)] = s
	if nn != nil {
		n.sent = append(n.sent, *nn)
	}
	return nil
}

func (n *notifyStore) DeleteNotifyState(_ context.Context, projectID int64, kind, subject string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.states, fmt.Sprint(projectID, kind, subject))
	return nil
}

func (n *notifyStore) FlushFormBursts(context.Context, time.Time) (int, error) { return 0, nil }

func (n *notifyStore) ListEnabledMonitors(context.Context) ([]store.Monitor, error) { return nil, nil }

// A domain expiry read over RDAP, in the format the runner reports it,
// reaches the real Tracker and warns.
func TestDomainExpiryReachesTracker(t *testing.T) {
	now := time.Date(2027, 3, 7, 10, 0, 0, 0, time.UTC) // 7 days before
	rd, _ := fakeRDAP(t, map[string]string{
		"example.com": `{"events":[{"eventAction":"expiration","eventDate":"2027-03-14T04:00:00Z"}]}`,
	})
	ns := &notifyStore{}
	st := &fakeStore{monitors: []store.Monitor{{ProjectID: 3, Enabled: true, Origin: "https://example.com"}}}
	r := newRunner(st, allowAll{}, &fakeLog{}, time.Minute, quietLogger(), options{
		allowLoopback: true, bootstrapURL: rd.URL + "/dns.json", now: func() time.Time { return now },
	})
	r.WithAlerts(inbox.NewTracker(ns, 4*time.Hour, quietLogger()))
	r.domain(context.Background(), 3, "example.com", now)
	if len(ns.sent) != 1 || ns.sent[0].Type != store.NotifyDomainExpiring || ns.sent[0].Fields["days"] != "7" {
		t.Fatalf("sent %+v, want one domain_expiring at 7 days", ns.sent)
	}
}

// The alerts get the time a check ended, not when it started, so of two
// overlapping checks of one origin the later answer is the later one.
func TestAlertsUptimeAtCompletion(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer site.Close()
	start := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	clock := func() time.Time { return start.Add(time.Duration(calls.Add(1)-1) * time.Minute) }
	al := &alertCalls{}
	m := store.Monitor{ProjectID: 3, Enabled: true, Origin: site.URL}
	r := newRunner(&fakeStore{monitors: []store.Monitor{m}}, allowAll{}, &fakeLog{}, time.Minute, quietLogger(), options{allowLoopback: true, now: clock})
	r.WithAlerts(al)
	ev := r.availability(context.Background(), m)
	if !ev.TS.Equal(start) {
		t.Errorf("row at %v, want the start %v", ev.TS, start)
	}
	if len(al.uptimes) != 1 || !al.uptimes[0].at.After(start) {
		t.Errorf("Uptime %+v, want one after the start %v", al.uptimes, start)
	}
}

// inflight is how many checks and reads are running.
func (r *Runner) inflight() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.slots) + len(r.manuals) + len(r.reads)
}
