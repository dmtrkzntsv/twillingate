//go:build evals

package spam

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dmtrkzntsv/twillingate/internal/ai"
	"github.com/dmtrkzntsv/twillingate/internal/config"
	"github.com/dmtrkzntsv/twillingate/internal/config/configtest"
)

// The evals send every row of testdata/evals.jsonl to the model in AI_DSN
// (decisions when it names a decision_model, else chat) and print precision
// and recall per threshold. They fail when a genuine row is spam at
// Threshold, when spam recall at Threshold is below 0.9, or when a call
// errors. Never part of make check:
//
//	AI_DSN='openrouter://<key>@openrouter.ai?decision_model=<d>' go test -tags evals ./internal/spam -run Evals -count=1 -v
//
// Only row numbers, ids and scores are printed, never the key.

type evalRow struct {
	ID   string `json:"id"`
	Form struct {
		Name           string   `json:"name"`
		Description    string   `json:"description"`
		ExpectedFields []string `json:"expected_fields"`
	} `json:"form"`
	Submission struct {
		Site     string  `json:"site"`
		Page     string  `json:"page"`
		Referrer string  `json:"referrer"`
		Country  string  `json:"country"`
		Fields   []Field `json:"fields"`
	} `json:"submission"`
	Label string `json:"label"`
}

func (r evalRow) input() Input {
	return Input{Site: r.Submission.Site, Form: r.Form.Name, Description: r.Form.Description,
		ExpectedFields: r.Form.ExpectedFields, Page: r.Submission.Page, Referrer: r.Submission.Referrer,
		Country: r.Submission.Country, Fields: r.Submission.Fields}
}

type evalResult struct {
	line int
	row  evalRow
	v    Verdict
	err  error
}

const evalConcurrency = 4

func TestEvals(t *testing.T) {
	dsn := os.Getenv("AI_DSN")
	if dsn == "" {
		t.Skip("AI_DSN is not set")
	}
	cfg := configtest.Load(t, map[string]string{"AI_DSN": dsn}).AI
	if cfg.Mode != config.AIModeOpenRouter {
		t.Skip("the evals call OpenRouter directly (openrouter://)")
	}
	kind := "chat " + cfg.Model
	if cfg.DecisionModel != "" {
		kind = "decisions " + cfg.DecisionModel
	}
	c := New(ai.New(cfg, ai.StaticToken(cfg.Key), &http.Client{}))
	rows := readEvalRows(t)

	results := make([]evalResult, len(rows))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var fatal error
	var fatalOnce sync.Once
	sem := make(chan struct{}, evalConcurrency)
	var wg sync.WaitGroup
	for i, r := range rows {
		wg.Add(1)
		go func(i int, r evalRow) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			v, err := classifyWithRetry(ctx, c, r.input())
			results[i] = evalResult{line: i + 1, row: r, v: v, err: err}
			if stopsTheRun(err) {
				fatalOnce.Do(func() { fatal = err; cancel() })
			}
		}(i, r)
	}
	wg.Wait()
	if fatal != nil {
		if ai.IsQuota(fatal) {
			t.Fatalf("%s: out of credit (%v)", kind, fatal)
		}
		t.Fatalf("%s: %v (a bad key or model id?)", kind, fatal)
	}

	t.Logf("%s: %d rows", kind, len(results))
	var errs, unanswered int
	for _, r := range results {
		switch {
		case r.err != nil:
			errs++
			t.Errorf("line %d %s: %v", r.line, r.row.ID, r.err)
		case !r.v.Answered:
			unanswered++
			t.Logf("line %d %s (%s): not answered", r.line, r.row.ID, r.row.Label)
		}
	}
	t.Logf("answered %d, not answered %d, errors %d", len(results)-unanswered-errs, unanswered, errs)

	var b strings.Builder
	fmt.Fprintf(&b, "\n%-9s %4s %4s %4s %10s %7s\n", "threshold", "tp", "fp", "fn", "precision", "recall")
	for pct := 50; pct <= 95; pct += 5 {
		th := float64(pct) / 100
		tp, fp, fn := 0, 0, 0
		for _, r := range results {
			flagged := r.v.Answered && r.v.Probability >= th
			switch {
			case flagged && r.row.Label == "spam":
				tp++
			case flagged:
				fp++
			case r.row.Label == "spam":
				fn++
			}
		}
		precision := "n/a"
		if tp+fp > 0 {
			precision = fmt.Sprintf("%.2f", float64(tp)/float64(tp+fp))
		}
		mark := ""
		if th == Threshold {
			mark = "  <- Threshold"
		}
		fmt.Fprintf(&b, "%-9.2f %4d %4d %4d %10s %7.2f%s\n", th, tp, fp, fn, precision, float64(tp)/float64(tp+fn), mark)
	}
	t.Log(b.String())

	// Scores by label, to show the margin around Threshold.
	byScore := append([]evalResult(nil), results...)
	sort.Slice(byScore, func(i, j int) bool { return byScore[i].v.Probability > byScore[j].v.Probability })
	for _, r := range byScore {
		t.Logf("%5.2f %-7s line %2d %s", r.v.Probability, r.row.Label, r.line, r.row.ID)
	}

	// The pass bar, on the production verdict.
	spamRows, caught := 0, 0
	for _, r := range results {
		if r.row.Label == "spam" {
			spamRows++
			if r.v.Spam {
				caught++
			} else {
				t.Logf("missed spam: line %d %s (%.2f)", r.line, r.row.ID, r.v.Probability)
			}
		} else if r.v.Spam {
			t.Errorf("genuine row marked spam: line %d %s (%.2f)", r.line, r.row.ID, r.v.Probability)
		}
	}
	if recall := float64(caught) / float64(spamRows); recall < 0.9 {
		t.Errorf("spam recall at Threshold %.2f = %.2f (%d/%d), want at least 0.9", Threshold, recall, caught, spamRows)
	}
}

// classifyWithRetry retries a rate limit or a 5xx twice, with a pause.
func classifyWithRetry(ctx context.Context, c Classifier, in Input) (Verdict, error) {
	var v Verdict
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		rctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		v, err = c.Classify(rctx, in)
		cancel()
		var he *ai.HTTPError
		if err == nil || !errors.As(err, &he) || (he.Status != http.StatusTooManyRequests && he.Status < 500) || ai.IsQuota(err) {
			return v, err
		}
		select {
		case <-ctx.Done():
			return v, err
		case <-time.After(time.Duration(attempt+1) * 5 * time.Second):
		}
	}
	return v, err
}

// stopsTheRun reports an error no other row will get past: a refused key,
// spent credit, or a bad model id or request.
func stopsTheRun(err error) bool {
	var he *ai.HTTPError
	if !errors.As(err, &he) {
		return false
	}
	switch he.Status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden, http.StatusNotFound:
		return true
	}
	return ai.IsQuota(err)
}

func readEvalRows(t *testing.T) []evalRow {
	t.Helper()
	f, err := os.Open("testdata/evals.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows []evalRow
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r evalRow
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("testdata/evals.jsonl line %d: %v", n, err)
		}
		if r.Label != "spam" && r.Label != "genuine" {
			t.Fatalf("testdata/evals.jsonl line %d: label %q, want spam or genuine", n, r.Label)
		}
		if r.Form.Description == "" {
			t.Fatalf("testdata/evals.jsonl line %d: the form has no description", n)
		}
		rows = append(rows, r)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}
