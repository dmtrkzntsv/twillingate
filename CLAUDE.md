# CLAUDE.md

## Layout

One binary, one SQLite file, three surfaces (ingest HTTP, MCP, CLI).

```
cmd/twillingate/     subcommands and flags; the only importer of internal/app
internal/app/        composition root: opens the store, wires the surfaces
internal/server/     ingest HTTP API; serves the SDK and helper scripts
internal/api/        private API: MCP endpoint and REST routes, one auth
internal/jobs/       daily pass: salt rotation, aggregation, prune, view rebuild
internal/monitor/    availability, certificate and domain checks
internal/pipeline/   write buffer between ingest and the store
internal/ai/         model calls (OpenRouter or the cloud, AI_DSN)
internal/spam/       form spam classifier: prompt, verdicts, hold and release
internal/inbox/      notifications and delivery to NOTIFY_URL
internal/manage/     project registry and its audited operations
internal/alerts/     metric alerts: definitions, operations, evaluation, backtest
internal/reporting/  dashboards, widgets, components, system dashboards; embeds the web app
internal/reporting/sqlbind/ :name parameters for the external SQL engine
internal/store/      Store interface and rows; store/sqlite owns the migrations
internal/config/     environment loading
internal/identity/   actor hashing and salt rotation
internal/enrich/     User-Agent and URL parsing
internal/geo/        MaxMind lookup
internal/wire/       ingest wire format limits, shared by server and api
internal/native/     structured queries answered in Go over the event files
internal/archive/    event files under data/: NDJSON log, Parquet, retention, sessions, identities
internal/shared/     small generic leaves (civil, clientip, golden, hll, notify, readsql, ...)
internal/sqlcheck/   tests only: prepares every SQL string against a migrated database
sqlengine/           public protocol and client for the external SQL engine; stdlib only
docs/                the contract pages, embedded and served over MCP
sdk/                 browser SDK (TypeScript); the built file is embedded by server
web/                 dashboard app (React); the build is embedded by reporting
deploy/              installer, units, compose, UPGRADES.md; ship/ for `ship install`
```

`app` imports the surfaces (`server`, `api`, `jobs`, `monitor`, `pipeline`);
surfaces import `manage`, `reporting`, `alerts` and leaves, never each other;
`manage`, `alerts` and leaves import only leaves. A surface needing another's
behaviour takes an interface that `app` fills (`server.Enqueuer` is
`pipeline.Buffer`). Each consumer declares the slice of the store it uses
(`jobs.Store`), not `store.Store`. `internal/archtest` enforces this; a new
package goes into its rank table.

A small generic helper is our own leaf under `internal/shared/`, not a
third-party dependency; only a very reputable vendor justifies one.

Refusals are typed (`manage.ErrNotFound`, `ErrConflict`, `ErrInvalid`,
`ErrBusy`, `ErrTimeout`) and matched with `errors.Is`, never by message. REST
answers them 404, 409, 400, 429, 504.

## Web UI

- Clickable things are a `button`, a link or `role="button"`; the base CSS
  gives them the pointer cursor and `web/e2e/cursor.spec.ts` checks it. Don't
  add `cursor-pointer`.
- Nothing scrolls sideways on a 360px phone except a widget's own content
  (`web/e2e/phone.spec.ts`). Single-column grids say `grid-cols-1`; wide
  tables hide columns below `sm`.

## Commits and releases

Conventional Commits, `<type>(<scope>): <subject>`, imperative, lower case, no
period. Release notes come from the log and show only `feat`, `fix` and
`perf`, so anything users should read needs one of those. `!` marks a breaking
change. Scopes follow the tree (`store`, `server`, `api`, `reporting`, `web`,
`sdk`, `deploy`, `ci`, ...); omit for repo-wide changes.

Releases are cut by hand: `gh workflow run release.yml` (optional `version`,
blank means next patch; `dry_run` stops before tagging and publishing, though
the image job still pushes an untagged digest; with `--ref <branch>` it
tests a change to release.yml without saving or pruning the `go-` cache that
pull requests restore). Semver: breaking
changes bump the major. Notes are never hand-edited. Every push to `main`
(except one touching only `docs/superpowers/` or `.claude/`) moves the `edge`
ship channel (`.github/workflows/edge.yml`), nothing else.

## Checks

- `make check` is what PR CI runs; run it before pushing. `make test` (the
  race suite, ~10x slower) runs only in the release workflow.
- Tests needing a migrated database copy one from `internal/store/storetest`
  (`newTestDB` inside `store/sqlite`), never migrate their own.
- `make build` is static, no cgo; `archtest` refuses cgo and DuckDB imports.
- `make ui` (Node 22) builds `web/` into `internal/reporting/ui/`; only
  `components.json` there is committed: commit it after changing a widget
  contract. The SDK bundles (`internal/server/twillingate.js`, `twillingate-vitals.js`) are committed:
  after a change in `sdk/`, run `npm run build` there and commit the result.
  CI checks both for drift.
- `make vuln`: govulncheck and npm audit (`audit-allow.json` accepts an
  advisory with a reason). A stdlib finding means bumping `go.mod` and the
  Dockerfile's `golang:` tag together.
- `internal/sqlcheck` prepares every SQL string passed to `database/sql`. SQL
  built at run time goes in its `dynamic` list with a reason; keep such
  functions small.
- `go test -tags evals ./internal/spam` measures the spam filter against a
  real model (`.github/workflows/ai-evals.yml`); never in `make check`.
- CI runs on pull requests only and skips jobs by path (`changes` in
  `.github/workflows/ci.yml`).

`migrations/054_v1.sql` is the whole v1 schema, numbered 54 so a v0.29
database has nothing pending; older v0 databases are refused. A schema change
is a new SQL file from `055_`.

## Documentation

`docs/twillingate.md` (using it), `docs/reporting.md` (dashboards) and
`docs/deployment.md` (running it) are the contract, served over MCP. Besides
them it holds `litestream.md`, `plausible/` (bound to the shim the collector
serves) and `superpowers/` (plans and specs); add no other pages. Upgrade runbooks go in `deploy/UPGRADES.md`.

Update in the **same commit**:

| Change to | Update |
| --- | --- |
| reserved keys, event names, wire format (`internal/server/`) | `docs/twillingate.md` |
| SDK API, `data-` attributes, defaults (`sdk/src/`) | `docs/twillingate.md` |
| project fields, CLI/MCP that edits them (`internal/manage/`) | `docs/twillingate.md` |
| MCP tools, REST routes, resources (`internal/api/`) | `docs/twillingate.md` |
| reporting tools and routes (`internal/api/ops_reporting.go`) | `docs/reporting.md` |
| components (`web/src/components/widgets/`) | component table and examples in `docs/reporting.md` |
| event file tables (`internal/archive/`) | `docs/twillingate.md`, `schemaFiles` in `internal/api/resources.go`, and the system widgets |
| a migration with pre-checks or a visible change on upgrade day | `deploy/UPGRADES.md` |
| environment variables (`internal/config/`) | `docs/deployment.md` and both env examples |
| install, upgrade, backup, restore (`deploy/`, `Makefile`) | `docs/deployment.md` (and `docs/litestream.md` for data dir, user or image) |
| API auth or client setup (`internal/api/auth.go`, `oauth*.go`) | `docs/deployment.md` |

`internal/api/docs_sync_test.go` checks part of this both ways; the rest is
on you.
