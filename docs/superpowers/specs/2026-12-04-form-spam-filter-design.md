# Form spam filter, AI through the cloud

Status: draft for review. Two repositories: twillingate (this one) and
twillingate-cloud (`/home/dmitry/dev/twillingate/twillingate-cloud`, current
code on `origin/main`).

## 1. Why

Forms receive spam. Today nothing stops it beyond the ingest key, the Origin
check, `expected_fields` and drafts expiring unapproved (the forms spec left
spam out of scope, `2026-10-05-forms-design.md`). The owner wants:

- a **Spam** view next to **Archived** for each form;
- to **mark a response as spam** (and back);
- spam **deleted after X days**, like archived items;
- an **AI filter** that moves spam there on its own;
- AI calls on hosted instances to go **through twillingate-cloud**, as
  econumo's go through billing, so the operator can see in the cloud's
  database which account spends AI credit. No per-instance proxy sidecar
  (unlike twillingate-sql).
- AI support built like econumo's: **both kinds of call**, chat completions
  (LLM) and OpenRouter decisions, behind one DSN.

## 2. Goals, non-goals, anti-goals

Goals
- Spam is a third state of a submission, beside active and archived, with
  its own view, actions, API and retention.
- With AI configured, new submissions are checked in the background and
  spam is moved to the Spam view without a notification.
- One AI client in twillingate (`internal/ai`) speaking chat completions and
  decisions, to OpenRouter directly (self-hosted, own key) or to the cloud
  (hosted).
- The cloud proxies both kinds of call to OpenRouter, authenticates the
  caller with a token the cloud's own OAuth issuer minted for a user, and
  records one usage row per call with the account and instance.

Non-goals (v1)
- No admin CLI or UI for AI usage in the cloud: the operator reads the
  `ai_usage` table.
- No per-plan AI pricing or metered billing.
- No learning from the owner's spam/not-spam marks (no few-shot examples, no
  sender reputation). The marks are stored, so this can come later.
- No honeypot or rate limit on form ingest (worth doing separately).
- No streaming.

Anti-goals (a failure even if it works)
- A real lead silently lost. A false positive must be visible, recoverable
  and rare: high threshold, refusal and error mean "not spam", the Spam view
  keeps it for X days, "Not spam" restores it fully.
- A form post that waits on the AI. Ingest latency must not change.
- An AI outage, an exhausted budget or a broken cloud connection that stops
  notifications. Everything fails open.
- Form content stored or logged anywhere outside the instance. The cloud
  forwards bodies and never logs or keeps them (as billing's aiproxy).

## 3. Approaches considered

Where the spam logic lives
- **(chosen) In twillingate; the cloud is only an OpenRouter proxy.** Prompt,
  threshold and state live with the forms. Self-hosted installs use the same
  code with their own OpenRouter key. Same shape as econumo + billing.
- The cloud owns a `/spam/check` endpoint. Rejected by the owner: logic in
  the wrong place, self-hosters left out.

How the instance authenticates to the cloud (decided by the owner: a token
the cloud's OAuth issuer minted for a user, the same kind the instance
already accepts)
- **(chosen) The instance is an OAuth client of the cloud.** A console user
  clicks **Connect** once; the instance runs the authorization-code flow
  (PKCE) against the cloud issuer, keeps the refresh token, and sends a fresh
  access token (an ES256 JWT, `sub` = that user's account) with every AI
  call. Needed because spam checks run in the background on anonymous
  submissions, when no user's request (and so no user's bearer token) is at
  hand. The console's own tokens cannot be reused: the SPA holds its refresh
  token in the browser, and sharing it would trip the issuer's rotation
  replay detection.
- A per-instance secret delivered as an encrypted winterflow variable.
  Rejected: it identifies the instance, not a user, and would be the portal's
  first secret value (the provisioning spec keeps every value non-secret).
- The portal pushing short-lived instance tokens over its cloud→instance
  channel. Rejected: same identity problem, plus a boot gap.

Kind of AI call for the spam check
- **(chosen) Decisions when `decision_model` is set, else chat completions
  with a JSON schema.** Decisions are built for typed yes/no answers (a
  probability, no text, 3–5× faster in econumo's measurements); chat is the
  fallback for a DSN that names only `model` (both kinds are supported, per
  the owner). Econumo never redoes a failed decision as chat; neither does
  this: the kind is chosen by configuration, not by failure.

## 4. Spam state (twillingate)

### 4.1 Data

Migration (next number) on `submissions`:

| column | meaning |
| --- | --- |
| `spam_at TEXT NULL` | RFC 3339 UTC; set = the submission is spam |
| `spam_by TEXT NULL` | `ai` or `user`: who made the latest spam/not-spam call |
| `spam_score REAL NULL` | the AI's probability (0–1), when the AI judged it |
| `spam_check TEXT NULL` | `pending` (waiting for the AI), `done`, `failed` (gave up); NULL = never subject to a check |

Partial index on `(project_id, form, spam_at) WHERE spam_at IS NOT NULL`,
and one on `spam_check = 'pending'` for the checker.

A submission is in exactly one view:
- **inbox**: `spam_at IS NULL AND archived_at IS NULL`
- **archived**: `spam_at IS NULL AND archived_at IS NOT NULL`
- **spam**: `spam_at IS NOT NULL` (whatever `archived_at` says)

Marking spam sets `spam_at`, `spam_by='user'`. "Not spam" clears `spam_at`
and `archived_at` (back to the inbox), sets `spam_by='user'`, and leaves
`spam_score` for the record. A user's call is final: the checker never
touches a row whose `spam_check` is not `pending`, and marking either way
sets a pending row's `spam_check` to `done`.

Projects table: `spam_filter INTEGER NOT NULL DEFAULT 1`, the per-project
switch. The AI only checks a project's submissions when AI is available
(§5) and the switch is on. Opting in to sending form content to a model is
the instance-level act of configuring AI (self-hosted: setting `AI_DSN`;
hosted: a user pressing Connect, §6.1); the switch lets an owner keep one
project out.

### 4.2 Retention

`RETENTION_SPAM_DAYS`, default 30, 0 keeps spam forever. The daily pass
deletes submissions whose `spam_at` is older, in the same place and the same
way as `PurgeArchived` (one transaction per project, audited as `retention`
/ `submission.purge`). Archived purge keeps working on `archived_at` but
skips rows with `spam_at` set (spam has its own clock). The UI gets the
value next to `purge_after_days`.

### 4.3 Side effects

`WriteSubmission` does more than insert the row; each piece gets a rule.

- **Notifications.** When the submission's project has the filter on and AI
  is available, `WriteSubmission` stores `spam_check='pending'` and does not
  notify (neither the per-submission notification nor a new draft form's
  `form_draft_created`). The checker notifies when it rules "not spam", or
  when it gives up (§5.4). Spam never notifies. With no check, behaviour is
  unchanged. Burst folding stays as is: the checker calls the same
  `notifySubmission` path at verdict time.
- **The `$form_submit` event.** It already waits in `pending_event` for the
  attribution job. The job also waits while `spam_check='pending'` (up to
  the give-up window) and skips rows with `spam_at` set, leaving the event
  pending. "Not spam" therefore releases the event on the next pass; purge
  deletes it with the row. So spam never reaches analytics or the monthly
  allowance. *Builder to verify* that an event released days late is
  written correctly (event time vs. the day file it lands in); if late
  events for past days are a problem, drop the event instead when the row
  becomes spam and accept that "Not spam" loses it.
- **Counts.** The forms list's new-count badge and the inbox count exclude
  spam; a `spam_submissions` count is added beside `archived_submissions`.
  `last_submitted_at` is set at receipt as today (my call: it is a receipt
  time, and the verdict comes seconds later).
- **Draft forms.** Submissions to an unknown name still create the draft
  (the form must exist to hold the row), but its notification waits for the
  verdict like any other. A draft whose every submission is spam simply
  expires unapproved.
- **Pending rows in the UI.** Shown in the inbox with a small "Checking…"
  mark (my call: hiding them would make a just-sent test submission look
  lost).

### 4.4 API (MCP and REST, `internal/api/ops_forms.go`)

- `list_submissions`: new `view` = `inbox` | `archived` | `spam`
  (default `inbox`). `archived=true` stays as an alias of `view=archived`;
  giving both is a 400 unless they agree.
- `mark_spam` / `mark_not_spam`: POST
  `/api/projects/{project_id}/submissions/spam` and `…/not-spam`, the same
  single selector as archive (`ids` | `form`+`filters` | `search`), audited
  `submission.spam` / `submission.not_spam` with the count.
- `get_submission`, `find_submissions`, `list_submissions` rows: a `spam`
  object `{at, by, score, check}` (absent when never spam and never
  checked), so agents see why something is there.
- `list_forms`: `spam_submissions`.
- `export_submissions` (CSV): `view` like `list_submissions`.
- `update_project`: `spam_filter` boolean.
- AI status: `GET /api/ai` → `{configured, kind: "openrouter"|"cloud"|null,
  connected, account, models: {chat, decision}, last_error}`; MCP tool
  `ai_status`. Connect/disconnect are REST only (§6.1).

Docs in the same commit: `docs/twillingate.md` (tools, routes, fields),
`docs/deployment.md` (`AI_DSN`, `RETENTION_SPAM_DAYS`), `deploy/UPGRADES.md`
only if the migration needs a note.

### 4.5 Web

- `FormPage.tsx`: the active view's header gets "N spam" next to
  "N archived"; the Spam view mirrors the Archived view (back arrow, "Spam"
  heading, "Deleted N days after being marked" note). Toolbar on a
  selection: inbox → Archive, Spam; archived → Restore, Spam; spam → Not
  spam. Export works per view.
- `SubmissionDrawer.tsx`: a "Spam" / "Not spam" action beside Archive /
  Restore, and a line "Marked as spam by AI (92%) · deleted on …" or "by
  you".
- Pending rows: "Checking…" mark in the list and the drawer.
- Project settings, Overview tab: "Spam filter" switch with one line saying
  what is sent where; disabled with a hint when AI is not available.
- Instance settings (where notifications are configured): an **AI** section.
  Self-hosted with `openrouter://`: shows the models, read-only. Hosted
  (`twillingate://`): Connect / Disconnect, the connected account, last
  error.
- Pointer cursor and the 360px phone rule apply (`cursor.spec.ts`,
  `phone.spec.ts`).

## 5. AI in twillingate

### 5.1 Configuration

`AI_DSN`, parsed like econumo's `ECONUMO_AI_DSN` (only the two schemes that
support both kinds):

```
openrouter://<key>@openrouter.ai?model=<m>&decision_model=<d>
    -> https://openrouter.ai/api/v1/chat/completions, https://openrouter.ai/api/alpha/decisions
twillingate://app.twillingate.dev?model=<m>&decision_model=<d>
    -> https://app.twillingate.dev/ai/v1/chat/completions, https://app.twillingate.dev/ai/v1/decisions
```

- At least one of `model` and `decision_model` is required; an empty one
  turns that kind off.
- `json=0` turns the JSON schema off for chat (econumo's switch).
- Loopback hosts use plain http (tests, local cloud).
- `twillingate://` carries no key. It requires `CONSOLE_AUTH_DSN=oauth://`
  with the same host (the issuer whose tokens the cloud accepts); config
  refuses a mismatch at boot.
- Unset: AI is off; manual spam works.
- Hosted instances get `AI_DSN` from the portal as a plain winterflow
  value (it holds no secret), §7.4.

### 5.2 Package `internal/ai` (domain leaf)

Ported from econumo's `internal/infra/ai` (client, decide, keys), trimmed to
OpenRouter's wire format:

- `Complete(ctx, req)`: chat completions, non-streaming, optional
  `response_format: json_schema, strict`; on a 400 with a schema, retry once
  without and keep schemas off for the process (econumo's rule). 90 s
  timeout.
- `Decide(ctx, state, questions)` and `DecideAll` (split at 200 questions,
  4 parts at once, a failed part loses only its answers). Answers:
  `noul` probability or `choice`; refusal / missing / wrong type = not
  answered. 30 s timeout.
- Short keys (`s1`, `s2`, …) for entities, never ids.
- Auth is a `TokenSource` interface: static bearer for `openrouter://`, the
  cloud connection (§6.1) for `twillingate://`.
- Errors carry the HTTP status; a 429 `insufficient_quota` and a 401 are
  distinguishable so the caller can report them.
- Never logs prompts, completions or field values: ids, model, status, and
  error type only.

`internal/archtest`'s rank table gets `ai` (leaf) and `spam` (leaf importing
`ai`).

### 5.3 Package `internal/spam`: the classifier

- Input per submission: site host, form name, page path, referrer host,
  country, and fields as `name: value` lines. Each value cut to 1,000
  characters, the whole submission to 4 KB. Never the submission id, IP,
  actor hash, user id or install id.
- **Decisions** (when `decision_model` is set): `state` = `{site, language:
  "any"}`; one `noul` question per submission:
  instructions from `internal/spam/prompts/spam.md` (embedded) with the
  submission inlined; criteria `true`: "spam: unsolicited advertising, SEO
  or link-building offers, crypto or investment pitches, scams, phishing,
  gibberish or text filled in by a bot", `false`: "a genuine message a
  person wrote to this site's owner, including short, rude or off-topic
  ones". Up to 50 submissions per request.
- **Chat** (only `model`): one completion per up to 20 submissions,
  `response_format` schema `{verdicts: [{key, spam: bool, confidence:
  number}]}`; spam probability = confidence when `spam`, else
  1 − confidence.
- Verdict: spam when probability ≥ `0.8` (constant, tuned by evals);
  anything else, including unanswered, is not spam.
- Evals: `internal/spam/testdata/evals.jsonl`, labelled synthetic
  submissions (spam and real leads, several languages, short messages).
  `go test -tags evals ./internal/spam` runs them against a real model when
  `AI_DSN` is set and reports precision/recall per threshold; skipped
  otherwise and never in `make check`. Pass bar: no real lead flagged at the
  chosen threshold, ≥ 0.9 spam recall.

### 5.4 The checker loop

Runs in the process like the inbox dispatcher (wired in `internal/app`).

- Every 5 s (and on a wake after a write): load up to 200 `pending` rows,
  oldest first, across projects; drop rows whose project has the filter off
  or AI unavailable to `spam_check=NULL` and notify them as usual.
- Classify; in one transaction per batch apply each verdict to rows still
  `pending`: spam → `spam_at=now, spam_by='ai', spam_score, spam_check='done'`;
  not spam → `spam_score, spam_check='done'` and notify.
- On an AI error: back off (5 s, doubling, max 2 min); a 429 or a broken
  connection backs off to the max and records `last_error`.
- **Give up after 2 minutes** from `received_at`: `spam_check='failed'`,
  notify as usual. The row stays in the inbox; it is never re-checked.
- On boot, pending rows older than the window are given up at once.

## 6. Cloud connection (twillingate side)

### 6.1 Connect

Only with `AI_DSN=twillingate://…`.

1. A console user clicks **Connect** (Settings → AI). The SPA calls
   `POST /api/ai/connect`, which returns an authorize URL; the browser
   follows it.
2. The instance registers (once, cached in the DB) a public client with the
   issuer's dynamic client registration, redirect URI
   `<CONSOLE_URL>/api/ai/callback`, and builds the authorize URL:
   PKCE S256, `state` (stored server-side with the verifier, 10 minutes),
   `resource=<instance origin>`.
3. The cloud signs the user in, checks membership, shows consent, and
   redirects to the callback with a code.
4. `GET /api/ai/callback` (unauthenticated route, protected by `state`)
   exchanges the code at the issuer's token endpoint, verifies the access
   token like any console token, and stores the connection; then redirects
   to the AI settings page with a success or error fragment.

Table `ai_connection` (one row): `issuer`, `client_id`, `refresh_token`,
`account` (the token's `sub`), `connected_at`, `refreshed_at`,
`last_error`. Access token in memory only.

### 6.2 Token source

- Returns the cached access token while more than 5 minutes are left; else
  refreshes. One refresh at a time (mutex). The rotated refresh token is
  written to the DB before the new access token is used; a crash between
  token response and write loses the grant (the next refresh is a replay,
  the issuer revokes the family), which shows as disconnected.
- `invalid_grant` (revoked, replayed, expired, account no longer a member):
  the connection is marked broken (`last_error`), AI is unavailable, the
  checker gives up pending rows on schedule, and one Inbox notification of
  a new type `ai_disconnected` is written (closed vocabulary: renderer,
  docs).
- The daily pass refreshes once, so a quiet instance never hits the
  issuer's 90-day idle limit.
- Disconnect: `POST /api/ai/disconnect` forgets the row (best-effort
  nothing at the issuer: there is no revocation endpoint).

## 7. Cloud proxy (twillingate-cloud)

### 7.1 Routes

New feature package `internal/aiproxy`, registered outside `/api/v1`
(add `/ai/*` to the route convention in CLAUDE.md):

- `POST /ai/v1/chat/completions` → OpenRouter `/api/v1/chat/completions`
- `POST /ai/v1/decisions` → OpenRouter `/api/alpha/decisions`

Handling copied from billing's `internal/aiproxy`: body ≤ 1 MiB (413), a JSON
object (400), `stream: true` refused (400), forwarded byte for byte with the
operator's key, reply status/content-type/body relayed (≤ 4 MiB), upstream
error or timeout 502, 55 s upstream timeout, errors in OpenAI's shape
`{"error":{"message","type"}}`. CORS: none (server-to-server).

Model allowlist: `AI_ALLOWED_MODELS` (comma-separated, required when the
proxy is on); a request naming another model is a 400. Keeps a leaked token
from spending on expensive models.

### 7.2 Authentication

`Authorization: Bearer <JWT>`:
- verified with the issuer's own key set (current and previous key; the
  same code path as JWKS but in-process), ES256 only, `iss` = PUBLIC_URL,
  `exp` required;
- one `aud` value must be an instance origin
  (`instanceurl.Base.Name`); that instance must exist and be `running`, and
  `sub` must have a membership on it. Otherwise 401 `invalid_token`
  (unknown instance and non-member look the same).
- Attribution: `account_id = sub`, `instance_id` = the audience's instance.

Any token the issuer minted for that instance (console, MCP client, the AI
connection) works: they all speak for the same account on the same
instance, so spending is attributed correctly whichever is used.

`aiproxy` must not import `issuer` or `instances` (archtest); it declares
small interfaces (`KeySet`, `InstanceMembership`) that `internal/server`
wires.

### 7.3 Usage and limit

Migration: `ai_usage(id uuid pk, account_id uuid, instance_id uuid, kind
text ('chat'|'decision'), model text, input_tokens int, output_tokens int,
cost_usd numeric NULL, generation_id text NULL, duration_ms int,
created_at timestamptz)`, index `(account_id, created_at)`. One row per 2xx
reply; cost from the reply (`usage.cost`, plus
`cost_details.upstream_inference_cost` when `usage.is_byok`, summed exactly),
inserted after the reply is flushed, on a detached 5 s context; a failed
insert is logged and the reply still goes out.

`AI_WEEKLY_COST_LIMIT_USD` per account (UTC week from Monday), the soft cap
from billing's `limit.go` (in-memory, reloaded from `ai_usage` every
5 minutes). Over it: 429 `insufficient_quota`. It is also the only defence
against a form flood burning credit.

Logs: account, instance, model, generation id, status. Never bodies, never
upstream error bodies.

### 7.4 Config and provisioning

- `AI_DSN=openrouter://<key>@openrouter.ai` (the upstream; unset = routes
  not registered, 404).
- `AI_ALLOWED_MODELS`, `AI_WEEKLY_COST_LIMIT_USD`.
- `INSTANCE_AI_DSN`, e.g.
  `twillingate://app.twillingate.dev?decision_model=…&model=…`, passed to
  every managed instance as the winterflow variable `AI_DSN` (plain value)
  through `internal/provisioning/values.go` and the compose template; empty
  = instances have no AI. A change redeploys instances via the values hash.

### 7.5 Issuer

No change needed: dynamic registration accepts the instance's
`/api/ai/callback` redirect, the resource rule already names the instance,
membership is checked, consent is shown for non-console clients. (Builder:
confirm the consent page text reads sensibly for "twillingate AI on
<instance>"; the client name comes from registration.)

## 8. Order of work

1. twillingate: spam state, views, actions, API, retention, UI (useful with
   no AI).
2. twillingate: `internal/ai`, `internal/spam`, the checker, `AI_DSN` with
   `openrouter://`, evals; testable straight against OpenRouter.
3. twillingate-cloud: the proxy, auth, usage, limit, provisioning value.
4. twillingate: the cloud connection (`twillingate://`, connect flow, token
   source), end-to-end against a local cloud.

## 9. Left to the builder

- Migration numbers, file splits, exact names inside packages.
- The checker's home (a small loop in `internal/app` or a new surface
  package) within the archtest rules.
- The exact prompt wording, tuned by the evals.
- Whether late `$form_submit` release works (§4.3) and the fallback if not.
