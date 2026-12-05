package spam

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/ai"
	"github.com/dmtrkzntsv/twillingate/internal/store"
)

// The checker's timing (spec §5.4). The deadline itself is
// store.SpamCheckDeadline, two minutes from receipt.
const (
	// SweepInterval is how often the sweep gives up overdue rows; it also
	// runs once at start.
	SweepInterval = 10 * time.Second
	// WorkInterval is how often the workers claim rows, besides a Wake.
	WorkInterval = 2 * time.Second
	// MaxInFlight caps the model calls out at once.
	MaxInFlight = 4
	// SweepBatch bounds each give-up transaction; a sweep drains batch
	// after batch until none is overdue.
	SweepBatch = 200
	// callTimeout caps one call; callMargin is what it leaves before the
	// deadline, for the verdict's write.
	callTimeout = 20 * time.Second
	callMargin  = 2 * time.Second
	// minTimeLeft: a row with less left is the sweep's; the claim already
	// leaves such rows out, this catches one that aged after its claim.
	minTimeLeft = store.SpamClaimMinLeft
	// pauseFor is how long the workers stop after a spent quota, a rate
	// limit, a server error or a refused token.
	pauseFor = 30 * time.Second
)

// Store is what the checker needs of the store.
type Store interface {
	ClaimSpamCheck(ctx context.Context, now time.Time, limit int) ([]store.ClaimedCheck, error)
	ApplySpamVerdict(ctx context.Context, c store.ClaimedCheck, v store.SpamVerdict, now time.Time) (bool, error)
	GiveUpSpamChecks(ctx context.Context, now time.Time, limit int) (int, error)
	ReleaseUnchecked(ctx context.Context, c store.ClaimedCheck, now time.Time) error
	ProjectSpamFilter(ctx context.Context, projectID int64) (bool, error)
}

// errNotPermitted aborts a call whose project turned its filter off, or
// whose filter could not be read, right before the request.
var errNotPermitted = errors.New("spam: the project's spam filter is off or unreadable")

// Checker checks held submissions in the background and fails open: a
// row nobody judged in time is released as genuine by the sweep, which
// runs on its own ticker, never behind a model call, and whether or not AI
// is configured. Workers claim rows (each once), ask the classifier with
// the project's filter re-read right before every request, and write each
// verdict in its own short transaction. Run it in one process only, the
// one that writes the event files.
type Checker struct {
	st     Store
	cls    Classifier // nil: AI not configured
	logger *slog.Logger

	available func() bool // nil: available whenever cls is set

	now                   func() time.Time
	sweepEvery, workEvery time.Duration
	sweepBatch            int
	maxInFlight           int
	callTimeout           time.Duration

	wake  chan struct{}
	calls sync.WaitGroup // the checks out

	mu          sync.Mutex
	inFlight    int
	pausedUntil time.Time
	lastErr     string
	lastErrAt   time.Time
}

// NewChecker returns a checker over st asking cls; cls nil means AI is not
// configured: rows a worker claims are released unchecked, and the sweep
// still gives up what an earlier run held.
func NewChecker(st Store, cls Classifier, logger *slog.Logger) *Checker {
	return &Checker{st: st, cls: cls, logger: logger, now: time.Now,
		sweepEvery: SweepInterval, workEvery: WorkInterval, sweepBatch: SweepBatch, maxInFlight: MaxInFlight,
		callTimeout: callTimeout,
		wake:        make(chan struct{}, 1)}
}

// SetAvailable sets the test of AI being usable right now (the cloud
// connection not broken, say), asked before each call; false releases the
// row unchecked. Set it before Run.
func (c *Checker) SetAvailable(fn func() bool) { c.available = fn }

// Wake asks the workers to claim now rather than at the next tick, after
// a held write. It never blocks.
func (c *Checker) Wake() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// LastError is the latest failed call's error (a status and an error
// type, never a prompt), "" when none failed since the last verdict.
func (c *Checker) LastError() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastErr
}

// ClearLastErrorBefore forgets the last error if it was recorded before t:
// the AI connection was installed or refreshed at t, so a refused token
// from before it says nothing about the connection now.
func (c *Checker) ClearLastErrorBefore(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.lastErr != "" && c.lastErrAt.Before(t) {
		c.lastErr = ""
	}
}

// Run sweeps at once and every sweepEvery, and claims every workEvery and
// on a Wake, until ctx is done; it returns once the calls out are back.
func (c *Checker) Run(ctx context.Context) {
	defer c.calls.Wait()
	var sweeper sync.WaitGroup
	defer sweeper.Wait()
	sweeper.Go(func() {
		t := time.NewTicker(c.sweepEvery)
		defer t.Stop()
		for {
			c.sweep(ctx)
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	})
	t := time.NewTicker(c.workEvery)
	defer t.Stop()
	for {
		c.dispatch(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-c.wake:
		}
	}
}

// sweep gives up every overdue row, a bounded batch at a time.
func (c *Checker) sweep(ctx context.Context) {
	for ctx.Err() == nil {
		n, err := c.st.GiveUpSpamChecks(ctx, c.now(), c.sweepBatch)
		if err != nil {
			if ctx.Err() == nil {
				c.logger.Error("spam check sweep failed", "error", err)
			}
			return
		}
		if n > 0 {
			c.logger.Info("spam checks given up at their deadline", "submissions", n)
		}
		if n < c.sweepBatch {
			return
		}
	}
}

// dispatch claims as many rows as there are free slots and checks each in
// its own goroutine. Only Run's loop (or a test) calls it, so the free
// count can only grow underneath it.
func (c *Checker) dispatch(ctx context.Context) {
	now := c.now()
	c.mu.Lock()
	free, paused := c.maxInFlight-c.inFlight, now.Before(c.pausedUntil)
	c.mu.Unlock()
	if free <= 0 || paused || ctx.Err() != nil {
		return
	}
	claimed, err := c.st.ClaimSpamCheck(ctx, now, free)
	if err != nil {
		if ctx.Err() == nil {
			c.logger.Error("spam check claim failed", "error", err)
		}
		return
	}
	for _, cc := range claimed {
		c.mu.Lock()
		c.inFlight++
		c.mu.Unlock()
		c.calls.Go(func() {
			defer func() {
				c.mu.Lock()
				c.inFlight--
				c.mu.Unlock()
				c.Wake() // a slot is free: claim what waits
			}()
			c.check(ctx, cc)
		})
	}
}

// check judges one claimed row. Anything but a verdict or a refusal to
// send leaves the row pending for the sweep to release at its deadline.
func (c *Checker) check(ctx context.Context, cc store.ClaimedCheck) {
	if cc.Err != nil {
		c.logger.Warn("spam check skipped: the submission does not read; released unchecked",
			"project", cc.ProjectID, "submission", cc.ID, "error", cc.Err)
		c.releaseUnchecked(ctx, cc)
		return
	}
	left := cc.ReceivedAt.Add(store.SpamCheckDeadline).Sub(c.now())
	if left < minTimeLeft {
		return
	}
	if c.cls == nil || (c.available != nil && !c.available()) {
		c.releaseUnchecked(ctx, cc)
		return
	}
	call, cancel := context.WithTimeout(ctx, min(c.callTimeout, left-callMargin))
	defer cancel()
	v, err := c.cls.Classify(ai.WithBeforeSend(call, c.permit(cc.ProjectID)), inputOf(cc))
	switch {
	case err == nil:
		var score *float64
		if v.Answered {
			score = &v.Probability
		}
		applied, err := c.st.ApplySpamVerdict(ctx, cc, store.SpamVerdict{Spam: v.Spam, Score: score}, c.now())
		if err != nil {
			if ctx.Err() == nil {
				c.logger.Error("spam verdict not written", "project", cc.ProjectID, "submission", cc.ID, "error", err)
			}
			return
		}
		c.setLastError("")
		if !applied {
			c.logger.Info("spam verdict dropped: the submission was settled first", "project", cc.ProjectID, "submission", cc.ID)
		}
	case ctx.Err() != nil:
		// Shutting down: the sweep releases the row at its deadline.
	case call.Err() != nil:
		// The call's own time ran out (the filter read included): a failed
		// call, left pending for the sweep, never released as unchecked.
		c.failed(cc, err)
	case errors.Is(err, errNotPermitted):
		c.releaseUnchecked(ctx, cc)
	default:
		c.failed(cc, err)
	}
}

// permit is the hook the AI client calls right before each request: the
// project's spam_filter as the database has it now, not as ingest saw it.
func (c *Checker) permit(projectID int64) func(context.Context) error {
	return func(ctx context.Context) error {
		on, err := c.st.ProjectSpamFilter(ctx, projectID)
		if err := ctx.Err(); err != nil {
			return err // out of time, not a refusal: the row stays pending
		}
		if err != nil {
			return fmt.Errorf("%w: %w", errNotPermitted, err)
		}
		if !on {
			return errNotPermitted
		}
		return nil
	}
}

func (c *Checker) releaseUnchecked(ctx context.Context, cc store.ClaimedCheck) {
	if err := c.st.ReleaseUnchecked(ctx, cc, c.now()); err != nil && ctx.Err() == nil {
		c.logger.Error("spam check release failed", "project", cc.ProjectID, "submission", cc.ID, "error", err)
	}
}

// failed records a failed call and pauses the workers after a spent
// quota, a rate limit, a server error or a refused token (the AI client
// tells the cloud connection which token was refused, and it breaks
// itself). The row waits for the sweep.
func (c *Checker) failed(cc store.ClaimedCheck, err error) {
	c.setLastError(err.Error())
	c.logger.Warn("spam check failed; the submission is released at its deadline",
		"project", cc.ProjectID, "submission", cc.ID, "error", err)
	var he *ai.HTTPError
	if !errors.As(err, &he) {
		return
	}
	if he.Status == http.StatusUnauthorized || he.Status == http.StatusTooManyRequests ||
		he.Status >= http.StatusInternalServerError || ai.IsQuota(err) {
		until := c.now().Add(pauseFor)
		c.mu.Lock()
		if until.After(c.pausedUntil) {
			c.pausedUntil = until
		}
		c.mu.Unlock()
	}
}

func (c *Checker) setLastError(s string) {
	now := c.now()
	c.mu.Lock()
	c.lastErr, c.lastErrAt = s, now
	c.mu.Unlock()
}

// inputOf is what the classifier is shown of a claimed row, its fields
// in name order.
func inputOf(cc store.ClaimedCheck) Input {
	in := Input{Site: cc.Site, Form: cc.Form, Description: cc.Purpose, ExpectedFields: cc.ExpectedFields,
		Page: cc.Page, Referrer: cc.Referrer, Country: cc.Country}
	names := make([]string, 0, len(cc.Fields))
	for k := range cc.Fields {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		in.Fields = append(in.Fields, Field{Name: k, Value: cc.Fields[k]})
	}
	return in
}
