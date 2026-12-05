package spam

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/ai"
	"github.com/dmtrkzntsv/twillingate/internal/config"
	"github.com/dmtrkzntsv/twillingate/internal/store"
	"github.com/dmtrkzntsv/twillingate/internal/store/storetest"
)

// t0 is when the harness's first held submission arrives.
var t0 = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

// clock is the checker's settable now.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

// fakeClassifier answers through fn and records what it was shown.
type fakeClassifier struct {
	mu    sync.Mutex
	calls []Input
	fn    func(ctx context.Context, in Input) (Verdict, error)
}

func (f *fakeClassifier) Classify(ctx context.Context, in Input) (Verdict, error) {
	f.mu.Lock()
	f.calls = append(f.calls, in)
	fn := f.fn
	f.mu.Unlock()
	if fn == nil {
		return Verdict{Answered: true, Probability: 0.1}, nil
	}
	return fn(ctx, in)
}

func (f *fakeClassifier) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.calls) }

// answer is a classifier that always gives p.
func answer(p float64) *fakeClassifier {
	return &fakeClassifier{fn: func(context.Context, Input) (Verdict, error) {
		return Verdict{Answered: true, Probability: p, Spam: p >= Threshold}, nil
	}}
}

// harness is a migrated database with one project whose approved form
// "contact" notifies, and a clock at t0.
type harness struct {
	st      store.Store
	project int64
	clock   *clock
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	h := &harness{st: storetest.Open(t, filepath.Join(t.TempDir(), "spam.db")), clock: &clock{t: t0}}
	audit := store.AuditEntry{Actor: "test", Action: "test"}
	var err error
	if h.project, err = h.st.CreateProject(ctx, store.RegistryProject{Name: "site", AllowedOrigins: "[]"}, audit); err != nil {
		t.Fatal(err)
	}
	approved := t0.Add(-time.Hour)
	f, err := h.st.CreateForm(ctx, store.Form{ProjectID: h.project, Name: "contact", Status: store.FormApproved,
		Purpose: "Sales enquiries", Fields: []string{"email", "message"}, ExpectedFields: []string{"email", "message"},
		CreatedAt: approved, ApprovedAt: &approved}, audit)
	if err != nil {
		t.Fatal(err)
	}
	on := true
	if err := h.st.UpdateForm(ctx, f, &on, nil, audit); err != nil {
		t.Fatal(err)
	}
	return h
}

// hold writes a submission held for a check, received at at.
func (h *harness) hold(t *testing.T, id string, at time.Time) {
	t.Helper()
	ev := store.Event{ID: id, ProjectID: h.project, Family: store.FamilyProduct, EventName: store.FormSubmitEvent,
		TS: at, ReceivedAt: at, Host: "shop.example.com", Path: "/contact", ReferrerSource: "news.example.org",
		Country: "DE", ActorKind: store.ActorConnection, ActorID: "c1"}
	if _, _, err := h.st.WriteSubmission(context.Background(), store.NewSubmission{
		Submission: store.Submission{ProjectID: h.project, ID: id, Form: "contact", ReceivedAt: at,
			Fields: map[string]string{"message": "hello", "email": id + "@x.io"}},
		DraftUntil: at.Add(24 * time.Hour), Event: ev, Hold: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func (h *harness) checker(cls Classifier) *Checker {
	c := NewChecker(h.st, cls, slog.New(slog.DiscardHandler))
	c.now = h.clock.now
	return c
}

// spamOf is the submission's spam state.
func (h *harness) spamOf(t *testing.T, id string) store.SpamInfo {
	t.Helper()
	s, err := h.st.GetSubmission(context.Background(), h.project, "contact", id)
	if err != nil {
		t.Fatal(err)
	}
	return s.Spam
}

// notices counts the submissions the project's form_submission
// notifications announced, bursts flushed first (releases close together
// fold into one notification with a count).
func (h *harness) notices(t *testing.T) int {
	t.Helper()
	if _, err := h.st.FlushFormBursts(context.Background(), t0.Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	ns, err := h.st.ListNotifications(context.Background(), store.NotificationFilter{})
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, x := range ns {
		if x.Type == store.NotifyFormSubmission {
			var c int
			fmt.Sscan(x.Fields["count"], &c)
			n += c
		}
	}
	return n
}

// eventually polls cond for up to ten seconds (SQLite is far slower under
// the race detector).
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// step claims what the checker would on a tick and waits for those calls.
func step(c *Checker) {
	c.dispatch(context.Background())
	c.calls.Wait()
}

func TestCheckerSpamVerdictMovesToSpamSilently(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	h.clock.set(t0.Add(time.Second))
	cls := answer(0.95)
	step(h.checker(cls))
	s := h.spamOf(t, "s1")
	if s.At == nil || !s.At.Equal(t0.Add(time.Second)) || s.By != "ai" || s.Score == nil || *s.Score != 0.95 || s.Check != "done" {
		t.Fatalf("spam = %+v, want marked by ai at 0.95, done", s)
	}
	if n := h.notices(t); n != 0 {
		t.Fatalf("%d notifications for a spam verdict, want none", n)
	}
	want := Input{Site: "shop.example.com", Form: "contact", Description: "Sales enquiries",
		ExpectedFields: []string{"email", "message"}, Page: "/contact", Referrer: "news.example.org", Country: "DE",
		Fields: []Field{{"email", "s1@x.io"}, {"message", "hello"}}}
	got := cls.calls[0]
	if got.Site != want.Site || got.Form != want.Form || got.Description != want.Description ||
		!slices.Equal(got.ExpectedFields, want.ExpectedFields) || got.Page != want.Page || got.Referrer != want.Referrer ||
		got.Country != want.Country || !slices.Equal(got.Fields, want.Fields) {
		t.Fatalf("classifier saw %+v\nwant %+v", got, want)
	}
}

func TestCheckerNotSpamNotifies(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	h.clock.set(t0.Add(time.Second))
	step(h.checker(answer(0.2)))
	if s := h.spamOf(t, "s1"); s.At != nil || s.Check != "done" || s.Score == nil || *s.Score != 0.2 {
		t.Fatalf("spam = %+v, want not spam, done, 0.2", s)
	}
	if n := h.notices(t); n != 1 {
		t.Fatalf("%d notifications, want the released one", n)
	}
}

// A model that did not answer is not spam: released, with no score.
func TestCheckerUnansweredIsReleased(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	cls := &fakeClassifier{fn: func(context.Context, Input) (Verdict, error) { return Verdict{}, nil }}
	step(h.checker(cls))
	if s := h.spamOf(t, "s1"); s.At != nil || s.Check != "done" || s.Score != nil {
		t.Fatalf("spam = %+v, want released without a score", s)
	}
	if n := h.notices(t); n != 1 {
		t.Fatalf("%d notifications, want 1", n)
	}
}

// With no AI configured, the sweep at boot still gives up a row held by
// an earlier run, so removing AI_DSN never strands one.
func TestSweepGivesUpOverdueAtBootWithoutAI(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	h.clock.set(t0.Add(3 * time.Minute))
	c := h.checker(nil)
	c.sweepEvery, c.workEvery = time.Hour, time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	eventually(t, "the boot sweep", func() bool { return h.spamOf(t, "s1").Check == "failed" })
	cancel()
	<-done
	if s := h.spamOf(t, "s1"); s.At != nil {
		t.Fatalf("given-up row is spam: %+v", s)
	}
	if n := h.notices(t); n != 1 {
		t.Fatalf("%d notifications, want the released one", n)
	}
}

// Each sweep drains every overdue row, batch after batch.
func TestSweepDrainsEveryBatch(t *testing.T) {
	h := newHarness(t)
	for i := range 5 {
		h.hold(t, fmt.Sprintf("s%d", i), t0.Add(time.Duration(i)*time.Second))
	}
	h.clock.set(t0.Add(time.Hour))
	c := h.checker(nil)
	c.sweepBatch = 2
	c.sweep(context.Background())
	for i := range 5 {
		if s := h.spamOf(t, fmt.Sprintf("s%d", i)); s.Check != "failed" {
			t.Fatalf("s%d = %+v, want failed", i, s)
		}
	}
}

// A model call that hangs does not hold the sweep: the row is released at
// its deadline while the call is still out.
func TestSweepNotBlockedBySlowClassifier(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	h.clock.set(t0.Add(10 * time.Second))
	started := make(chan struct{})
	cls := &fakeClassifier{fn: func(ctx context.Context, _ Input) (Verdict, error) {
		close(started)
		<-ctx.Done()
		return Verdict{}, ctx.Err()
	}}
	c := h.checker(cls)
	c.sweepEvery, c.workEvery = 5*time.Millisecond, time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	<-started
	h.clock.set(t0.Add(store.SpamCheckDeadline + time.Second))
	eventually(t, "the sweep's give-up", func() bool { return h.spamOf(t, "s1").Check == "failed" })
	if n := h.notices(t); n != 1 {
		t.Fatalf("%d notifications, want the released one", n)
	}
	cancel()
	<-done // Run returns once the call is back
	if s := h.spamOf(t, "s1"); s.Check != "failed" {
		t.Fatalf("after the call returned: %+v", s)
	}
}

// A verdict that lands past the deadline is dropped; the sweep's give-up
// stands.
func TestLateVerdictDropped(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	h.clock.set(t0.Add(time.Second))
	cls := &fakeClassifier{fn: func(context.Context, Input) (Verdict, error) {
		h.clock.set(t0.Add(store.SpamCheckDeadline))
		return Verdict{Answered: true, Probability: 0.99, Spam: true}, nil
	}}
	c := h.checker(cls)
	step(c)
	if s := h.spamOf(t, "s1"); s.At != nil || s.Check != "pending" {
		t.Fatalf("late verdict applied: %+v", s)
	}
	c.sweep(context.Background())
	if s := h.spamOf(t, "s1"); s.At != nil || s.Check != "failed" {
		t.Fatalf("after the sweep: %+v, want failed, not spam", s)
	}
	if n := h.notices(t); n != 1 {
		t.Fatalf("%d notifications, want the released one", n)
	}
}

// A second wake while a call is out never pays for the same row again.
func TestSecondClaimDoesNotDoubleCall(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	release := make(chan struct{})
	cls := &fakeClassifier{fn: func(context.Context, Input) (Verdict, error) {
		<-release
		return Verdict{Answered: true, Probability: 0.1}, nil
	}}
	c := h.checker(cls)
	ctx := context.Background()
	c.dispatch(ctx)
	eventually(t, "the first call", func() bool { return cls.count() == 1 })
	c.dispatch(ctx)
	c.dispatch(ctx)
	close(release)
	c.calls.Wait()
	step(c)
	if n := cls.count(); n != 1 {
		t.Fatalf("%d calls for one row, want 1", n)
	}
}

// At most four calls are out at once; a wake claims only free slots, so a
// row is never claimed to wait behind busy workers.
func TestCheckerKeepsFourInFlight(t *testing.T) {
	h := newHarness(t)
	for i := range 6 {
		h.hold(t, fmt.Sprintf("s%d", i), t0)
	}
	release := make(chan struct{})
	cls := &fakeClassifier{fn: func(context.Context, Input) (Verdict, error) {
		<-release
		return Verdict{Answered: true, Probability: 0.1}, nil
	}}
	c := h.checker(cls)
	ctx := context.Background()
	c.dispatch(ctx)
	eventually(t, "four calls", func() bool { return cls.count() == 4 })
	c.dispatch(ctx)
	if s := h.spamOf(t, "s5"); s.Check != "pending" {
		t.Fatalf("s5 = %+v", s)
	}
	close(release)
	c.calls.Wait()
	if n := cls.count(); n != 4 {
		t.Fatalf("%d calls with every slot taken, want 4", n)
	}
	step(c)
	if n := cls.count(); n != 6 {
		t.Fatalf("%d calls after the slots freed, want 6", n)
	}
}

// The project's filter is read from the database right before the request
// goes out; off, nothing is sent and the row is released unchecked.
func TestFilterOffRightBeforeSendReleasesWithoutCalling(t *testing.T) {
	h := newHarness(t)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"model":"m","choices":[{"message":{"content":"{\"spam_probability\":0.1}"}}]}`)
	}))
	defer srv.Close()
	client := ai.New(config.AIConfig{Mode: config.AIModeOpenRouter, ChatURL: srv.URL + "/chat", Model: "m", JSONSchema: true},
		ai.StaticToken("k"), srv.Client())
	c := h.checker(New(client))

	// On: the request is sent and the verdict lands.
	h.hold(t, "on", t0)
	step(c)
	if n := requests.Load(); n != 1 {
		t.Fatalf("%d requests with the filter on, want 1", n)
	}
	if s := h.spamOf(t, "on"); s.Check != "done" {
		t.Fatalf("on = %+v, want done", s)
	}

	// Held while on, turned off before the check.
	h.hold(t, "off", t0)
	off := false
	if err := h.st.UpdateProject(context.Background(), store.RegistryProject{ID: h.project, Name: "site",
		AllowedOrigins: "[]", SpamFilter: &off}, store.AuditEntry{Actor: "test", Action: "project.update"}); err != nil {
		t.Fatal(err)
	}
	step(c)
	if n := requests.Load(); n != 1 {
		t.Fatalf("%d requests after the filter went off, want still 1", n)
	}
	if s := h.spamOf(t, "off"); s.Check != "" || s.At != nil || s.Score != nil {
		t.Fatalf("off = %+v, want released unchecked", s)
	}
	if n := h.notices(t); n != 2 {
		t.Fatalf("%d notifications, want both released", n)
	}
}

// AI unavailable at claim time (none configured, or a broken cloud
// connection): released at once, unchecked, with no call.
func TestCheckerReleasesUncheckedWhenAIUnavailable(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "none", t0)
	step(h.checker(nil))
	if s := h.spamOf(t, "none"); s.Check != "" {
		t.Fatalf("no classifier: %+v, want unchecked", s)
	}
	h.hold(t, "down", t0)
	cls := answer(0.99)
	c := h.checker(cls)
	c.SetAvailable(func() bool { return false })
	step(c)
	if s := h.spamOf(t, "down"); s.Check != "" || cls.count() != 0 {
		t.Fatalf("unavailable: %+v after %d calls, want unchecked and none", s, cls.count())
	}
	if n := h.notices(t); n != 2 {
		t.Fatalf("%d notifications, want 2", n)
	}
}

// A row with less than three seconds left is the sweep's.
func TestCheckerLeavesARowNearItsDeadlineToTheSweep(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	h.clock.set(t0.Add(store.SpamCheckDeadline - 2*time.Second))
	cls := answer(0.1)
	step(h.checker(cls))
	if cls.count() != 0 || h.spamOf(t, "s1").Check != "pending" {
		t.Fatalf("%d calls, %+v; want none, still pending", cls.count(), h.spamOf(t, "s1"))
	}
}

// A call's context is capped at 20 s, and at 2 s before the deadline.
func TestCallContextIsCapped(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "early", t0)
	h.hold(t, "late", t0.Add(-time.Minute-50*time.Second))
	h.clock.set(t0.Add(time.Second))
	left := map[string]time.Duration{}
	var mu sync.Mutex
	cls := &fakeClassifier{fn: func(ctx context.Context, in Input) (Verdict, error) {
		d, _ := ctx.Deadline()
		mu.Lock()
		left[in.Fields[0].Value] = time.Until(d)
		mu.Unlock()
		return Verdict{Answered: true, Probability: 0.1}, nil
	}}
	step(h.checker(cls))
	// late arrived 1m51s before now: 9 s to its deadline, so 7 s.
	if d := left["late@x.io"]; d > 7*time.Second || d < 6*time.Second {
		t.Errorf("late call's context = %v, want about 7s", d)
	}
	if d := left["early@x.io"]; d > 20*time.Second || d < 19*time.Second {
		t.Errorf("early call's context = %v, want about 20s", d)
	}
}

// A spent quota, a 429 or a 5xx pauses the workers 30 s; the rows wait
// (and fail open through the sweep if the pause outlasts them).
func TestQuotaErrorPausesWorkers(t *testing.T) {
	for name, err := range map[string]error{
		"quota":   &ai.HTTPError{Status: http.StatusTooManyRequests, Type: "insufficient_quota"},
		"credits": &ai.HTTPError{Status: http.StatusPaymentRequired},
		"rate":    &ai.HTTPError{Status: http.StatusTooManyRequests},
		"502":     &ai.HTTPError{Status: http.StatusBadGateway},
		"500":     &ai.HTTPError{Status: http.StatusInternalServerError},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.hold(t, "s1", t0)
			h.clock.set(t0.Add(time.Second))
			first := err
			cls := &fakeClassifier{fn: func(context.Context, Input) (Verdict, error) {
				if first != nil {
					e := first
					first = nil
					return Verdict{}, e
				}
				return Verdict{Answered: true, Probability: 0.1}, nil
			}}
			c := h.checker(cls)
			step(c)
			if c.LastError() == "" {
				t.Fatal("no last error after a failed call")
			}
			h.hold(t, "s2", t0.Add(2*time.Second))
			h.clock.set(t0.Add(30 * time.Second))
			step(c)
			if cls.count() != 1 || h.spamOf(t, "s2").Check != "pending" {
				t.Fatalf("%d calls while paused, s2 %+v; want 1, pending", cls.count(), h.spamOf(t, "s2"))
			}
			h.clock.set(t0.Add(32 * time.Second))
			step(c)
			if cls.count() != 2 || h.spamOf(t, "s2").Check != "done" {
				t.Fatalf("%d calls after the pause, s2 %+v; want 2, done", cls.count(), h.spamOf(t, "s2"))
			}
			if c.LastError() != "" {
				t.Fatalf("last error %q after a verdict, want cleared", c.LastError())
			}
			if s := h.spamOf(t, "s1"); s.Check != "pending" {
				t.Fatalf("s1 = %+v, want left to the sweep", s)
			}
		})
	}
}

// A 401 pauses the workers (the AI client reports the refused token to
// the cloud connection, which breaks itself).
func TestUnauthorizedPauses(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	h.hold(t, "s2", t0.Add(time.Second))
	cls := &fakeClassifier{fn: func(context.Context, Input) (Verdict, error) {
		return Verdict{}, &ai.HTTPError{Status: http.StatusUnauthorized, Type: "invalid_token"}
	}}
	c := h.checker(cls)
	c.maxInFlight = 1
	step(c)
	if cls.count() != 1 || !strings.Contains(c.LastError(), "401") {
		t.Fatalf("%d calls, last error %q; want the 401", cls.count(), c.LastError())
	}
	h.clock.set(t0.Add(10 * time.Second))
	step(c)
	if cls.count() != 1 {
		t.Fatalf("%d calls while paused, want 1", cls.count())
	}
}

// The last error is forgotten once the AI connection is installed or
// refreshed after it, and kept when that happened before it.
func TestLastErrorClearedByALaterRepair(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	cls := &fakeClassifier{fn: func(context.Context, Input) (Verdict, error) {
		return Verdict{}, &ai.HTTPError{Status: http.StatusUnauthorized, Type: "invalid_token"}
	}}
	c := h.checker(cls)
	h.clock.set(t0.Add(time.Second))
	step(c)
	if !strings.Contains(c.LastError(), "401") {
		t.Fatalf("last error %q, want the 401", c.LastError())
	}
	c.ClearLastErrorBefore(t0)
	if c.LastError() == "" {
		t.Fatal("a repair before the failure cleared it")
	}
	c.ClearLastErrorBefore(t0.Add(2 * time.Second))
	if c.LastError() != "" {
		t.Fatalf("last error %q after a later repair, want cleared", c.LastError())
	}
}

// Any other failure (a transport error, say) leaves the row to the sweep
// and does not pause.
func TestOtherErrorsDoNotPause(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	h.hold(t, "s2", t0.Add(time.Second))
	cls := &fakeClassifier{fn: func(context.Context, Input) (Verdict, error) {
		return Verdict{}, errors.New("ai: request: connection refused")
	}}
	c := h.checker(cls)
	c.maxInFlight = 1
	step(c)
	step(c)
	if cls.count() != 2 || c.LastError() == "" {
		t.Fatalf("%d calls, last error %q; want 2 and one recorded", cls.count(), c.LastError())
	}
}

// Wake checks a new row at once, between ticks.
func TestWakeChecksAtOnce(t *testing.T) {
	h := newHarness(t)
	h.clock.set(t0.Add(time.Second))
	cls := answer(0.1)
	c := h.checker(cls)
	c.sweepEvery, c.workEvery = time.Hour, time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { c.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	h.hold(t, "s1", t0)
	c.Wake()
	c.Wake() // never blocks
	eventually(t, "the woken check", func() bool { return h.spamOf(t, "s1").Check == "done" })
}

// failingStore claims through the real store and fails every other call.
type failingStore struct{ Store }

var errStore = errors.New("database is locked")

func (failingStore) ApplySpamVerdict(context.Context, store.ClaimedCheck, store.SpamVerdict, time.Time) (bool, error) {
	return false, errStore
}
func (failingStore) GiveUpSpamChecks(context.Context, time.Time, int) (int, error) {
	return 0, errStore
}
func (failingStore) ReleaseUnchecked(context.Context, store.ClaimedCheck, time.Time) error {
	return errStore
}
func (failingStore) ProjectSpamFilter(context.Context, int64) (bool, error) { return false, errStore }

// A store that fails leaves the rows pending, for a later sweep: nothing
// panics or blocks, and a filter that cannot be read sends nothing.
func TestCheckerSurvivesStoreErrors(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer srv.Close()
	client := ai.New(config.AIConfig{Mode: config.AIModeOpenRouter, ChatURL: srv.URL + "/chat", Model: "m"},
		ai.StaticToken("k"), srv.Client())
	c := NewChecker(failingStore{h.st}, New(client), slog.New(slog.DiscardHandler))
	c.now = h.clock.now
	step(c)
	if n := requests.Load(); n != 0 {
		t.Fatalf("%d requests with the filter unreadable, want none", n)
	}

	h.hold(t, "s2", t0)
	cls := answer(0.1)
	c = NewChecker(failingStore{h.st}, cls, slog.New(slog.DiscardHandler))
	c.now = h.clock.now
	step(c)
	c.sweep(context.Background())
	if cls.count() != 1 {
		t.Fatalf("%d calls, want 1", cls.count())
	}
	for _, id := range []string{"s1", "s2"} {
		if s := h.spamOf(t, id); s.Check != "pending" {
			t.Errorf("%s = %+v, want still pending", id, s)
		}
	}
}

// slowFilterStore reads the filter only once the call's time is up.
type slowFilterStore struct{ Store }

func (slowFilterStore) ProjectSpamFilter(ctx context.Context, _ int64) (bool, error) {
	<-ctx.Done()
	return false, ctx.Err()
}

// A call whose time runs out (here, on the filter read right before the
// request) is a failed call: nothing is sent and the row stays pending,
// for the sweep to settle as failed; it is never released as unchecked.
func TestCallTimeoutLeavesTheRowToTheSweep(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer srv.Close()
	client := ai.New(config.AIConfig{Mode: config.AIModeOpenRouter, ChatURL: srv.URL + "/chat", Model: "m"},
		ai.StaticToken("k"), srv.Client())
	c := NewChecker(slowFilterStore{h.st}, New(client), slog.New(slog.DiscardHandler))
	c.now = h.clock.now
	c.callTimeout = 20 * time.Millisecond
	step(c)
	if n := requests.Load(); n != 0 {
		t.Fatalf("%d requests, want none", n)
	}
	if s := h.spamOf(t, "s1"); s.Check != "pending" {
		t.Fatalf("s1 = %+v, want still pending", s)
	}
	if c.LastError() == "" {
		t.Fatal("a timed-out call left no last error")
	}
	h.clock.set(t0.Add(store.SpamCheckDeadline))
	c.sweep(context.Background())
	if s := h.spamOf(t, "s1"); s.Check != "failed" {
		t.Fatalf("after the sweep: %+v, want failed", s)
	}
}

// claimHook runs after each claim through the real store.
type claimHook struct {
	Store
	after func([]store.ClaimedCheck)
}

func (s claimHook) ClaimSpamCheck(ctx context.Context, now time.Time, limit int) ([]store.ClaimedCheck, error) {
	cs, err := s.Store.ClaimSpamCheck(ctx, now, limit)
	if err == nil {
		s.after(cs)
	}
	return cs, err
}

// A claimed row that does not read is released unchecked, without a call.
func TestUnreadableRowIsReleasedUnchecked(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	cls := answer(0.99)
	c := NewChecker(claimHook{h.st, func(cs []store.ClaimedCheck) {
		for i := range cs {
			cs[i].Err = errors.New("submission s1: stored fields do not read")
		}
	}}, cls, slog.New(slog.DiscardHandler))
	c.now = h.clock.now
	step(c)
	if s := h.spamOf(t, "s1"); s.Check != "" || cls.count() != 0 {
		t.Fatalf("s1 = %+v after %d calls, want released unchecked and none", s, cls.count())
	}
	if n := h.notices(t); n != 1 {
		t.Fatalf("%d notifications, want the released one", n)
	}
}

// A row that aged past three seconds left between its claim and its check
// is the sweep's too.
func TestCheckerLeavesARowThatAgedAfterItsClaim(t *testing.T) {
	h := newHarness(t)
	h.hold(t, "s1", t0)
	h.clock.set(t0.Add(time.Second))
	cls := answer(0.1)
	c := NewChecker(claimHook{h.st, func([]store.ClaimedCheck) {
		h.clock.set(t0.Add(store.SpamCheckDeadline - 2*time.Second))
	}}, cls, slog.New(slog.DiscardHandler))
	c.now = h.clock.now
	step(c)
	if cls.count() != 0 || h.spamOf(t, "s1").Check != "pending" {
		t.Fatalf("%d calls, %+v; want none, still pending", cls.count(), h.spamOf(t, "s1"))
	}
}
