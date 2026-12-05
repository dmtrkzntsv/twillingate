# Form Spam Filter Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Spam view and mark-as-spam for form submissions, an AI filter that fills it in the background, and AI calls proxied through twillingate-cloud with per-account usage rows.

**Architecture:** Spam is a third submission state in SQLite (twillingate). An in-process checker classifies held submissions through `internal/ai` (chat completions or OpenRouter decisions) and releases their notifications and analytics event. Hosted instances call twillingate-cloud's `/ai/v1/*` proxy with an AI-scoped OAuth grant the cloud issuer minted for the user who pressed Connect.

**Tech Stack:** Go, SQLite (modernc), React + TypeScript (twillingate); Go, Postgres, sqlc, React (twillingate-cloud).

**Spec:** `docs/superpowers/specs/2026-12-04-form-spam-filter-design.md` (read it whole before any task; section numbers below refer to it).

## Global Constraints

- twillingate rules in `CLAUDE.md`: archtest ranks (new packages `internal/ai` and `internal/spam` are leaves; add them to `internal/archtest/archtest_test.go`), typed refusals (`manage.ErrNotFound/ErrConflict/ErrInvalid/ErrBusy/ErrTimeout`), docs updated in the same commit per the table, `internal/sqlcheck` must resolve every SQL string (prefer constants), tests needing a migrated DB copy from `internal/store/storetest`, pointer cursor and 360px phone rule in the web app, Conventional Commits with scopes from CLAUDE.md.
- twillingate-cloud rules in its `CLAUDE.md`: features never import each other (`internal/aiproxy` declares interfaces, `internal/server` wires), sqlc for queries (`make sqlc`), typed errors from `shared/errs`, logs never carry tokens or bodies, `make db && make check`.
- Verdict threshold `0.8`; give-up deadline `2 minutes` from `received_at`; sweep every `10 s`; worker tick `2 s`; `4` calls in flight; per-call cap `min(20 s, deadline − now − 2 s)`; value cut `1,000` chars, submission `4 KB`.
- `RETENTION_SPAM_DAYS` default `30`, `0` = forever.
- Never log prompts, completions, field values, tokens.
- Every AI/OAuth HTTP client refuses redirects; plain http only for loopback.
- Local tests only for what changed (unit + typecheck, one e2e spec); full suites run in CI.

## Review Focus

- A submission arriving while AI is down or `AI_DSN` was just removed: it must notify within ~2 minutes and reach analytics (sweep at boot and on ticker; test in Task 7).
- An owner marking "Not spam" on an AI-flagged lead hours later: notification delivered once, `$form_submit` event written with its original timestamp (test in Task 2).
- A model answering garbage, refusing, or being prompt-injected by the submission: never spam (validation tests in Task 6).
- Disconnect racing a Finish in another tab: the connection stays disconnected and the new grant is revoked (test in Task 11).
- A cloud database blip or an invalid operator OpenRouter key: instances must not be marked disconnected (503/502 mapping, test in Tasks 9 and 11).

---

## Phase 1 — Spam state (twillingate)

### Task 1: Spam columns, store operations, retention

**Files:**
- Create: `internal/store/sqlite/migrations/053_spam.sql`
- Modify: `internal/store/forms.go` (types), `internal/store/store.go` (interface), `internal/store/sqlite/forms.go`, `internal/store/sqlite/purge.go`, `internal/config/config.go`, `internal/jobs/jobs.go`, `internal/reporting/read.go` (`spam_purge_after_days` beside `purge_after_days`)
- Test: `internal/store/sqlite/forms_test.go`, `internal/store/sqlite/purge_test.go`, `internal/config/config_test.go`, `internal/jobs/jobs_test.go`

**Interfaces:**
- Produces:
  - Migration 053: `submissions` gains `spam_at TEXT`, `spam_by TEXT`, `spam_score REAL`, `spam_check TEXT`, `spam_claimed_at TEXT`, `held_notice INTEGER NOT NULL DEFAULT 0`; `forms` gains `draft_announced INTEGER NOT NULL DEFAULT 1`; `projects` gains `spam_filter INTEGER NOT NULL DEFAULT 1`; the two partial indexes from spec §4.1.
  - `type SubmissionView string` with `ViewInbox = "inbox"`, `ViewArchived = "archived"`, `ViewSpam = "spam"`, `ParseSubmissionView(s string) (SubmissionView, error)` in `internal/store/forms.go`.
  - `type SpamInfo struct { At *time.Time; By string; Score *float64; Check string }`; `Submission.Spam SpamInfo` (set by GetSubmission, FindSubmissions and the table query).
  - `Form.SpamSubmissions int` (ListForms); `Form.Submissions`/`NewSubmissions` count the inbox view only.
  - `func viewPredicate(v store.SubmissionView) string` in `internal/store/sqlite/forms.go`: the one SQL fragment for a view (spec §4.1), used by every list, count, selection and export.
  - `(*DB).SetSubmissionsSpam(ctx, projectID int64, ids []string, spam bool, a store.AuditEntry) (int, error)`: spec §4.1 actions *Mark as spam* / *Not spam*; audit `submission.spam` / `submission.not_spam`. (Task 2 adds the release of held notices on Not spam and Restore.)
  - `SetSubmissionsArchived` extended: archiving a spam row clears `spam_at`, sets `pending_event=NULL`, `held_notice=0`. Marking an archived row spam keeps `archived_at`; `PurgeArchived` deletes by `archived_at` regardless of `spam_at` (earlier deadline wins).
  - `(*DB).PurgeSpam(ctx, days int) (int, error)`, same shape and guard as `PurgeArchived` (rows with `unlogged_event` are kept).
  - `config.Retention.SpamDays int` from `RETENTION_SPAM_DAYS` (default `DefaultSpamDays = 30`, negative refused).
  - Daily pass calls `PurgeSpam` when `SpamDays > 0`, independent of `ArchivedDays`.

- [ ] **Step 1: Write failing store tests** — `TestSubmissionViewsAreExclusive` (one row in each view, ListForms counts 1/1/1, a list per view returns exactly its row), `TestMarkSpamThenNotSpamReturnsToInbox` (archived row → spam → not spam lands in inbox with `ArchivedAt == nil`, `Spam.By == "user"`), `TestArchiveSpamRowDropsHeldEvent` (`pending_event` NULL after), `TestSpamMarkKeepsArchiveDeadline` (archived 31 days ago, marked spam today, spam days 0 → purged by the archived pass), `TestPurgeSpamKeepsOutboxRows`, `TestPurgeSpamOldOnly` (31-day-old spam deleted, 29-day-old kept, audit row `submission.purge`).
- [ ] **Step 2: Run** `go test ./internal/store/sqlite -run 'Spam|SubmissionViews' -count=1` — expect FAIL (undefined).
- [ ] **Step 3: Implement** the migration, types, `viewPredicate`, `SetSubmissionsSpam`, the archive change, `PurgeSpam`.
- [ ] **Step 4: Config and jobs tests** — `TestRetentionSpamDaysDefault` (30), `TestRetentionSpamDaysNegative` (error names the variable); jobs test that the daily pass purges spam with `ArchivedDays=0`. Implement, run `go test ./internal/config ./internal/jobs ./internal/store/... -count=1` — PASS.
- [ ] **Step 5: Run** `go test ./internal/sqlcheck ./internal/archtest -count=1` — PASS.
- [ ] **Step 6: Commit** `feat(store): spam state for submissions with its own retention` (include `docs/deployment.md` for `RETENTION_SPAM_DAYS`).

### Task 2: Held notices, draft announcement, attribution cutoff

**Files:**
- Modify: `internal/store/forms.go` (`NewSubmission.Hold bool`), `internal/store/sqlite/forms.go` (`WriteSubmission`, `PendingSubmissions`, `AttributeSubmission`, `ExpireDrafts`), `internal/store/sqlite/notifications.go`
- Test: `internal/store/sqlite/forms_test.go`, `internal/store/sqlite/notifications_test.go`, `internal/jobs/attribution_test.go`

**Interfaces:**
- Consumes: Task 1 columns.
- Produces:
  - `NewSubmission.Hold bool`: when true, `WriteSubmission` stores `spam_check='pending'`, records `held_notice` bits (1 = submission notice owed under today's condition, 2 = this write created the draft) and sets the new draft's `draft_announced=0`; it emits no notification.
  - Unheld writes to a form with `draft_announced=0` emit `form_draft_created` and set it to 1.
  - `func (d *DB) releaseHeld(ctx, tx *sql.Tx, projectID int64, ids []string, now time.Time) error`: spec §4.3 Release — emits owed notices (submission via `notifySubmission`, draft via the existing draft notice) timestamped `now`, sets `draft_announced=1`, clears `held_notice`.
  - `PendingSubmissions` and `AttributeSubmission`'s conditional update exclude `spam_at IS NOT NULL` and `spam_check = 'pending'` (in the WHERE before LIMIT).
  - `ExpireDrafts` emits no expiry notice for `draft_announced=0`.
  - `SetSubmissionsSpam(spam=false)` and `SetSubmissionsArchived(archived=false)` call `releaseHeld` for the affected rows in their transaction; any user action on a `pending` row sets `spam_check='done'`.

- [ ] **Step 1: Failing tests** — `TestHeldWriteNotifiesNothing`; `TestReleaseDeliversOnce` (release twice → one notification); `TestSpamThenNotSpamDeliversHeldNotice` (held → AI spam (simulate by setting spam fields in the test via `SetSubmissionsSpam`) → not spam → exactly one notification with `created_at` ≈ release time); `TestDraftAnnouncedByFirstGenuineSubmission` (held first submission marked spam, then an unheld write → one `form_draft_created`); `TestExpireUnannouncedDraftIsSilent`; `TestPendingSubmissionsSkipsSpamAndPending` (spam row and pending row excluded, normal row returned, with `limit=1` the normal row is still returned); attribution test `TestNotSpamReleasesEventWithOriginalTime` (event TS equals receipt time, lands in that day's file, including a receipt on the last day of the previous month).
- [ ] **Step 2: Run** `go test ./internal/store/sqlite ./internal/jobs -run 'Held|Release|Draft|Pending|NotSpam' -count=1` — FAIL.
- [ ] **Step 3: Implement** per the Interfaces block.
- [ ] **Step 4: Run** the same plus `go test ./internal/sqlcheck -count=1` — PASS.
- [ ] **Step 5: Commit** `feat(store): hold a checked submission's notices and event until its verdict`.

### Task 3: Manage and API surface

**Files:**
- Modify: `internal/manage/forms.go`, `internal/manage/forms_query.go`, `internal/manage/registry.go` + project ops (`spam_filter`), `internal/store/sqlite` project read/update, `internal/api/ops_forms.go`, `internal/api/ops_projects.go` (or wherever `update_project` lives), `docs/twillingate.md`
- Test: `internal/manage/forms_test.go`, `internal/api/ops_forms_test.go`, `internal/api/docs_sync_test.go` (must stay green)

**Interfaces:**
- Consumes: Tasks 1–2.
- Produces:
  - `manage.QuerySubmissions(ctx, db, f, view store.SubmissionView, pg)` (replaces the `archived bool` parameter; `AllSubmissions` likewise).
  - `manage.MarkSpam(ctx, projectID, ids, actor)` / `manage.MarkNotSpam(...)` beside `ArchiveSubmissions`.
  - MCP+REST: `list_submissions` `view` (alias `archived`; disagreement → 400 via `manage.ErrInvalid`), response adds `spam` map keyed by id (omitted with `distinct`); `mark_spam` → `POST /api/projects/{project_id}/submissions/spam`, `mark_not_spam` → `…/not-spam`, selector `ids | form+filters(+view) | search`; `archive_submissions`/`restore_submissions` accept `view`; `get_submission`/`find_submissions` add `spam {at, by, score, check}`; `list_forms` adds `spam_submissions`; `export_submissions` `view`; `update_project`/`list_projects` `spam_filter`.
  - `manage.Project.SpamFilter bool`.

- [ ] **Step 1: Failing API tests** — `TestListSubmissionsView` (inbox/archived/spam, alias, conflict 400), `TestMarkSpamBySearch`, `TestMarkNotSpamByIDs`, `TestSpamMapKeyedByID`, `TestUpdateProjectSpamFilter`.
- [ ] **Step 2: Run** `go test ./internal/api ./internal/manage -run 'Spam|View' -count=1` — FAIL.
- [ ] **Step 3: Implement**; document every new tool, route and field in `docs/twillingate.md` (the sync test reads its tables).
- [ ] **Step 4: Run** `go test ./internal/api ./internal/manage ./internal/sqlcheck -count=1` — PASS.
- [ ] **Step 5: Commit** `feat(api): spam view, mark_spam and mark_not_spam`.

### Task 4: Web — Spam view, actions, filter switch

**Files:**
- Modify: `web/src/lib/api.ts`, `web/src/lib/queries.ts`, `web/src/lib/forms.ts`, `web/src/hooks/use-form-actions.ts`, `web/src/components/forms/FormPage.tsx`, `web/src/components/forms/SubmissionDrawer.tsx`, the project settings Overview tab component (find under `web/src/components/projects/` or `web/src/pages/`)
- Test: colocated `*.test.tsx` for FormPage, SubmissionDrawer, the settings card; `web/e2e/forms.spec.ts` (or the existing forms e2e) gains one spam flow

**Interfaces:**
- Consumes: Task 3 API.
- Produces: `type Shown = 'active' | 'archived' | 'spam'`; `actions.markSpam(projectId, selector)`, `actions.markNotSpam(projectId, selector)`; `SubmissionsQuery.view`; `Form.spam_submissions`; `Submission.spam?: {at, by, score, check}`; a `SpamFilterCard` component (switch + disclosure text from spec §4.5; AI state area left as a slot Task 7/11 fill).

- [ ] **Step 1: Failing component tests** — "N spam" link opens the Spam view with heading "Spam" and the purge note; toolbar per view exactly as spec §4.5; drawer shows "Marked as spam by AI (92%)" for `{by:'ai', score:0.92}` and "Marked as spam by you"; "Checking…" for `check:'pending'`; settings switch calls `update_project` with `spam_filter`.
- [ ] **Step 2: Run** `cd web && npx vitest run src/components/forms` — FAIL.
- [ ] **Step 3: Implement.** Buttons are `button` elements (cursor rule); the view header wraps on 360px.
- [ ] **Step 4: Run** `cd web && npx tsc --noEmit && npx vitest run src/components/forms src/components/projects` — PASS; then `make build` and `cd web && npx playwright test e2e/<forms spec> --trace off` — PASS.
- [ ] **Step 5: Commit** `feat(web): spam view and mark as spam for form submissions`.

## Phase 2 — AI in twillingate

### Task 5: `internal/ai` client and `AI_DSN`

**Files:**
- Create: `internal/ai/client.go`, `internal/ai/decide.go`, `internal/ai/errors.go`, tests beside them
- Modify: `internal/config/config.go` (`AIConfig`), `internal/archtest/archtest_test.go`, `docs/deployment.md`
- Reference (port, trim): `/home/dmitry/dev/econumo/econumo/internal/infra/ai/{client.go,decide.go}`, `/home/dmitry/dev/econumo/econumo/internal/config/config.go` (AI DSN parse, ~lines 679–791)

**Interfaces:**
- Produces:
  - `config.AIConfig{ Mode string /* "", "openrouter", "cloud" */; Key string; ChatURL, DecisionsURL string; Model, DecisionModel string; JSONSchema bool; Insecure bool }` parsed from `AI_DSN` per spec §5.1 (`twillingate://` requires `CONSOLE_AUTH_DSN=oauth://`, URLs derived from that issuer: `<issuer>/ai/v1/chat/completions`, `<issuer>/ai/v1/decisions`).
  - `type TokenSource interface { Token(ctx context.Context) (string, error) }`; `ai.StaticToken(string) TokenSource`.
  - `ai.New(cfg config.AIConfig, ts TokenSource, hc *http.Client) *Client` (hc nil → default with `CheckRedirect` returning `http.ErrUseLastResponse`).
  - `(*Client).Complete(ctx, ChatRequest) (ChatResponse, error)`; `ChatRequest{ System, User string; Schema json.RawMessage; MaxTokens int }`; `ChatResponse{ Content string; Model string }`.
  - `(*Client).Decide(ctx, state any, questions map[string]Question) (map[string]Answer, error)`; `Question{ Type: "noul"|"choice"; Instructions string; Criteria map[string]string }`; `Answer{ Type string; Noul *float64; Choice string; Confidence *float64 }` (refusal/missing/wrong type omitted from the map).
  - `type HTTPError struct{ Status int; Type string }` with `Error()`; helpers `IsUnauthorized(err) bool`, `IsQuota(err) bool`.
  - `(*Client).HasChat() bool`, `HasDecisions() bool`.
  - Both `Complete` and `Decide` take an optional `BeforeSend func(ctx context.Context) error` (field on the request or a `ai.WithBeforeSend(ctx, fn)` context value) called immediately before **every** HTTP request, the schema-fallback retry included; its error aborts the call.

- [ ] **Step 1: Failing tests** with `httptest.Server`: DSN table (openrouter URLs, cloud URLs from issuer, missing models error, `twillingate://` without oauth console error, loopback http), `TestCompleteSendsSchemaAndRetriesOnlyOnSchemaError` (a 400 mentioning `response_format` → retried without schema; a different 400 → error, schema stays on), `TestDecideDropsRefusalsAndWrongTypes`, `TestNoRedirects` (302 → error), `TestBearerFromTokenSource`, `TestHTTPErrorClassifies401And429`, `TestBeforeSendRunsBeforeRetry` (hook fails on the 2nd call → exactly one upstream request).
- [ ] **Step 2: Run** `go test ./internal/ai ./internal/config -count=1` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./internal/ai ./internal/config ./internal/archtest -count=1` — PASS.
- [ ] **Step 5: Commit** `feat(config): AI_DSN with chat completions and decisions`.

### Task 6: `internal/spam` classifier and evals

**Files:**
- Create: `internal/spam/classify.go`, `internal/spam/prompts/spam.md`, `internal/spam/prompts/embed.go` (or `//go:embed` in classify.go), `internal/spam/classify_test.go`, `internal/spam/evals_test.go` (`//go:build evals`), `internal/spam/testdata/evals.jsonl`
- Modify: `internal/archtest/archtest_test.go`

**Interfaces:**
- Consumes: Task 5 `ai.Client`.
- Produces:
  - `type Input struct{ Site, Form, Description string; ExpectedFields []string; Page, Referrer, Country string; Fields []Field }`, `Field{ Name, Value string }` (Description = `store.Form.Purpose`, cut to 1,000 chars; it travels in `state.form`, never in the instructions).
  - `type Classifier interface{ Classify(ctx context.Context, in Input) (Verdict, error) }`; `spam.New(c *ai.Client) Classifier` (decisions when `HasDecisions()`, else chat).
  - `type Verdict struct{ Answered bool; Probability float64; Spam bool }` — `Spam = Answered && Probability >= Threshold`; `const Threshold = 0.8`.
  - `func Trim(in Input) Input`: 1,000 chars per value, 4 KB total.

- [ ] **Step 1: Failing tests** — `TestDecisionsRequestCarriesSubmissionInStateNotInstructions` (instructions contain no field value and no form description; `state.form.description` equals the input's), `TestChatSchemaIsSpamProbability`, `TestInvalidOutputIsNotAnswered` (missing key, NaN, 1.5, -0.1, non-JSON, refusal → `Answered=false, Spam=false`), `TestThreshold` (0.79 no, 0.8 yes), `TestTrimLimits`.
- [ ] **Step 2: Run** `go test ./internal/spam -count=1` — FAIL.
- [ ] **Step 3: Implement**; write ≥ 40 eval rows (each row carries a form description; ≥ 15 spam incl. 3 prompt-injection attempts and 2 off-purpose pitches, ≥ 20 genuine incl. very short, rude, off-topic-but-human, non-English, a lead quoting spam). The evals test prints precision/recall at 0.5…0.95 and fails if any genuine row is spam at `Threshold`.
- [ ] **Step 4: Run** `go test ./internal/spam -count=1` — PASS. If `~/.config/openrouter.key` exists, run the evals once: `K=$(cat ~/.config/openrouter.key); AI_DSN="openrouter://$K@openrouter.ai?decision_model=<a decisions model>&model=<a cheap chat model>" go test -tags evals ./internal/spam -run Evals -v 2>&1 | sed "s/$K/<key>/g"`; report numbers; adjust the prompt (not the threshold) if a genuine row fails. HTTP 402 → tell the user.
- [ ] **Step 5: Commit** `feat(spam): classify a submission as spam with decisions or chat`.

### Task 7: Checker, ingest hold, AI status

**Files:**
- Create: `internal/spam/checker.go` (or a new surface package if archtest requires — the checker needs the store: declare `spam.Store` interface), `internal/spam/checker_test.go`
- Modify: `internal/store/sqlite/forms.go` (`PendingSpamChecks`, `ClaimSpamCheck`, `ApplySpamVerdict`, `GiveUpSpamChecks`, `ReleaseUnchecked`, `ProjectSpamFilter`), `internal/server/forms.go` (set `Hold`), `internal/app/app.go` (wire client, classifier, checker in the event-file process; `server` gets an `AIAvailable func() bool` and the registry's `spam_filter`), `internal/api/ops_ai.go` (new: `ai_status`, `GET /api/ai`), `docs/twillingate.md`, `web/src/components/.../SpamFilterCard` (show models for openrouter mode)
- Test: checker tests with a fake classifier and a migrated DB; API test for `ai_status`

**Interfaces:**
- Consumes: Tasks 1–2 store, Task 6 `Classifier`.
- Produces:
  - `ClaimedCheck` carries everything `spam.Input` needs, including the form's `Purpose` and `ExpectedFields` (joined from `forms`).
  - Store: `ClaimSpamCheck(ctx, now time.Time, limit int) ([]ClaimedCheck, error)` (conditional on `spam_check='pending' AND spam_claimed_at IS NULL AND received_at > now-2m`, sets `spam_claimed_at=now`); `ApplySpamVerdict(ctx, c ClaimedCheck, v Verdict, now time.Time) (bool, error)` (conditional on pending + same claim + not overdue; spam or release); `GiveUpSpamChecks(ctx, now time.Time, limit int) (int, error)` (overdue → `failed` + release); `ReleaseUnchecked(ctx, c ClaimedCheck, now) error` (`spam_check=NULL` + release); `ProjectSpamFilter(ctx, projectID) (bool, error)` (reads the DB).
  - `spam.Checker{...}`, `(*Checker).Run(ctx)`, `(*Checker).Wake()`; constants from Global Constraints.
  - `type AIStatus struct{ Configured bool; Mode string; Connected bool; Account string; Models struct{Chat, Decision string}; LastError string }` returned by `ai_status`.

- [ ] **Step 1: Failing tests** — `TestCheckerSpamVerdictMovesToSpamSilently`, `TestCheckerNotSpamNotifies`, `TestSweepGivesUpOverdueAtBootWithoutAI` (no classifier configured, pending row 3 min old → released, notified), `TestSweepNotBlockedBySlowClassifier` (classifier blocks until ctx done; row still released at the deadline), `TestLateVerdictDropped` (verdict applied after the deadline → no change), `TestSecondClaimDoesNotDoubleCall`, `TestFilterOffRightBeforeSendReleasesWithoutCalling`, `TestQuotaErrorPausesWorkers`, ingest test `TestFormIngestHoldsWhenAIAvailableAndFilterOn`.
- [ ] **Step 2: Run** `go test ./internal/spam ./internal/server ./internal/store/sqlite -run 'Checker|Sweep|Verdict|Claim|Hold' -count=1` — FAIL.
- [ ] **Step 3: Implement**; network I/O outside transactions; each sweep drains batches of 200 until none overdue.
- [ ] **Step 4: Run** `make check` — PASS.
- [ ] **Step 5: Commit** `feat(spam): check new submissions in the background and fail open`.

## Phase 3 — twillingate-cloud

Work in a new branch of `/home/dmitry/dev/twillingate/twillingate-cloud` from `origin/main` (use a worktree; the main checkout is on a stale branch). Read its CLAUDE.md first. `export PATH=/usr/local/go/bin:$PATH; make db && make check`.

### Task 8: Issuer — the `ai` scope, AI tokens, revocation

**Files:**
- Create: migration `internal/infra/storage/migrate/migrations/pgsql/<date>.sql` (`scope text NOT NULL DEFAULT ''` on the codes and grants tables), `internal/issuer/revoke.go`
- Modify: `internal/infra/storage/sqlc/schema.sql`, `query/pgsql/issuer.sql` (+ `make sqlc`), `internal/issuer/authorize.go`, `consent.go`, `token.go`, `metadata.go` (`revocation_endpoint`, `scopes_supported: ["ai"]`), `service.go` (route `/oauth/revoke`), `web/src/pages/Approve.tsx` (AI wording), Connected apps UI label
- Test: `internal/issuer/flow_test.go` and new tests

**Interfaces:**
- Produces: AI access token claims `aud: ["<PUBLIC_URL>/ai"]`, `instance: "<name>"`, `scope: "ai"`, `grant: "<grant uuid>"`, plus the usual; `POST /oauth/revoke` (form: `token`, `client_id`) → 200 always, revokes the grant also for a token rotated away within the grace.
- Rules (spec §7.1, incl. round-3 additions: `ai` grants exempt from auto-replacement at exchange; refresh for a non-running instance answers `temporarily_unavailable`): `scope` other than `ai` → `invalid_scope`; `scope=ai` only from a client whose sole redirect URI equals `<instance origin>/app/ai/callback`; consent always shown for `ai`; scope carried consent → code → grant → refresh.

- [ ] **Step 1: Failing tests** — `TestAIScopeRequiresInstanceAICallback`, `TestAIScopeAlwaysShowsConsent`, `TestAITokenClaims`, `TestRefreshKeepsAIScope`, `TestUnknownScopeRejected`, `TestRevokeByCurrentAndJustRotatedToken`, `TestPlainTokensUnchanged`, `TestAIGrantNotReplacedAtExchange`, `TestAIRefreshWhileArchivedIsTemporarilyUnavailable` (same refresh token works after reactivation).
- [ ] **Step 2: Run** `go test ./internal/issuer -count=1` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make check` — PASS.
- [ ] **Step 5: Commit** `feat(issuer): an ai scope whose grant can spend AI credit, and token revocation`.

### Task 9: `internal/aiproxy`

**Files:**
- Create: `internal/aiproxy/{proxy.go,request.go,auth.go,admission.go,usage.go}` + tests; migration for `ai_usage` (spec §7.4 columns incl. `grant_id`, `status`, `http_status`, `reserved_usd`); sqlc queries `InsertAIUsagePending`, `SettleAIUsage`, `AIChargeSince`, `GetAIGrantCheck`
- Modify: `internal/config/config.go` (`AI_DSN`, `AI_ALLOWED_MODELS`, `AI_WEEKLY_COST_LIMIT_USD`, `AI_MAX_IN_FLIGHT`=4, `AI_MAX_OUTPUT_TOKENS`=1024, `AI_MAX_QUESTIONS`=10, `AI_RESERVE_USD`=0.01), `internal/server/server.go` (wire `KeySet` from issuer keys, `GrantCheck` from queries; routes `POST /ai/v1/chat/completions`, `POST /ai/v1/decisions` only when `AI_DSN` set), `internal/test/archtest`, `CLAUDE.md` (route convention `/ai/*`), `README.md`/`.env.example`
- Reference: `/home/dmitry/dev/econumo/billing/internal/aiproxy/{proxy.go,limit.go}`

**Interfaces:**
- Consumes: Task 8 claims.
- Produces: `aiproxy.New(Options{Upstream ChatURL/DecisionsURL, Key, AllowedModels, Limits..., Keys KeySet, Grants GrantCheck, Usage UsageStore, Issuer string}) *Proxy`, `(*Proxy).Chat`, `(*Proxy).Decisions` (`http.HandlerFunc`). `KeySet{ PublicKeys() map[string]*ecdsa.PublicKey }`; `GrantCheck{ CheckAIGrant(ctx, grantID, accountID uuid.UUID, instanceName string) (instanceID uuid.UUID, err error) }` returning `errs.ErrNotFound` for a credential failure and other errors for outages.

- [ ] **Step 1: Failing tests** — allowlist (extra field 400, `stream` 400, model not allowed 400, `max_tokens` missing/too big 400, >10 questions 400, body >64 KiB 413); auth (wrong aud 401, no scope 401, revoked grant 401, grant DB error 503, non-member 401); upstream 401 → 502; usage (pending row before forward, settled with exact cost incl. BYOK sum, 2xx without usage keeps reservation, upstream 4xx cost 0); auth also refuses an inactive account, a stale credentials generation and an expired grant (401), a non-running instance 503 `instance_unavailable`; decisions with media keys 400; admission in one advisory-locked transaction (5th concurrent 429 `rate_limited`, charge+reserve over limit 429 `insufficient_quota`, cold account loads from DB before deciding); logs contain no body (capture slog).
- [ ] **Step 2: Run** `go test ./internal/aiproxy -count=1` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make check` — PASS.
- [ ] **Step 5: Commit** `feat: proxy AI calls to OpenRouter with per-account usage and a weekly cap`.

### Task 10: Provisioning value

**Files:**
- Modify: `internal/provisioning/values.go` (+test), `deploy/winterflow/twillingate/compose.yml` (variable `AI_DSN` mapped to the container), `internal/config/config.go` (`INSTANCE_AI_MODEL`, `INSTANCE_AI_DECISION_MODEL`), `deploy/README.md` (rollout procedure from spec §7.5), `docs/superpowers/specs/` (copy the cloud sections of the spec as `<date>-ai-proxy-design.md` pointing back to the twillingate spec)

- [ ] **Step 1: Failing tests** — values include `AI_DSN=twillingate://?model=m&decision_model=d` when set, `AI_DSN=""` explicitly when unset; values hash changes with it.
- [ ] **Step 2–4:** implement, `make check` PASS.
- [ ] **Step 5: Commit** `feat(deploy): pass instances their AI_DSN`.

Push the cloud branch and open a draft PR there.

## Phase 4 — Cloud connection (twillingate)

### Task 11: Connect, token source, `ai_disconnected`

**Files:**
- Create: migration `054_ai_connection.sql` (`ai_connection`, `ai_connect_attempts` per spec §6.1), `internal/ai/cloud.go` (token source + OAuth calls; no store import — takes a `ConnStore` interface), `internal/store/sqlite/ai.go`, `internal/api/ops_ai.go` additions (`POST /api/ai/connect`, `/api/ai/connect/finish`, `/api/ai/disconnect`), `web/src/pages/AICallback.tsx` (route `/ai/callback` under `/app/`)
- Modify: `internal/inbox/render.go` + notification type vocabulary (`ai_disconnected`), `internal/app/app.go` (cloud token source in the checker process; daily refresh hook in jobs), `web/src/App.tsx`, `SpamFilterCard` (Connect/Disconnect/account/last error), `docs/twillingate.md`, `docs/deployment.md`
- Test: `internal/ai/cloud_test.go` (fake issuer with `httptest`), `internal/api/ops_ai_test.go`, web tests for the card and callback

**Interfaces:**
- Consumes: Task 5 `TokenSource`, Task 7 checker, Task 8 issuer behaviour (fake it in tests with the same claims).
- Produces: `ai.CloudSource` implementing `TokenSource` with `Start(ctx, sub, returnTo) (authorizeURL string, err)`, `Finish(ctx, sub, code, state, iss string) error`, `Disconnect(ctx) error`, `Status(ctx) (Connected bool, Account, LastError string)`, `RefreshDaily(ctx)`; errors map to `manage.ErrInvalid` (bad attempt), `manage.ErrConflict` (generation moved).

- [ ] **Step 1: Failing tests** — `TestFinishRejectsOtherCallerSub`, `TestFinishRejectsExpiredOrUsedAttempt`, `TestFinishAfterDisconnectIsConflictAndRevokes`, `TestFinishChecksAudScopeInstanceSub`, `TestRefreshRotationPersistsBeforeUse`, `TestStaleRefreshCannotOverwriteNewGeneration`, `TestInvalidGrantBreaksOnceAndNotifiesOnce`, `TestProxy503DoesNotBreak`, `TestTemporarilyUnavailableDoesNotBreak`, `TestSuccessfulInstallRevokesPredecessor`, `TestTwoFinishesWinnerCanRefresh`, `TestConnectionIgnoredWhenIssuerChanged`, `TestNoRedirectsFollowed`.
- [ ] **Step 2: Run** `go test ./internal/ai ./internal/api -run 'Finish|Refresh|Grant|Connection|Proxy503|Redirect' -count=1` — FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `make check`; web `npx tsc --noEmit && npx vitest run` for the changed files — PASS.
- [ ] **Step 5: Commit** `feat(api): connect an instance to cloud AI with a user's grant`.

### Task 12: End to end against a local cloud

- [ ] Run the cloud (`make db && make run` with `DEV_SIGNIN=1`, `PADDLE_ENV=fake`, `AI_DSN=openrouter://$K@openrouter.ai`, allowed models, a limit) and a twillingate instance with `CONSOLE_AUTH_DSN=oauth+insecure://localhost:<port>` and `AI_DSN=twillingate://?decision_model=…`; connect from the console, send one spam and one genuine submission, confirm the Spam view, the notification, and one `ai_usage` row per call with account and instance. Filter the key from all output. Record the result in the PR description; fix what breaks.

---

## After implementation

1. Codex UI review of the web changes (most capable model), fix findings.
2. `agent-review` skill on both branches; push; CI green; draft PRs.
