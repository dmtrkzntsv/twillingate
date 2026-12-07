# CLAUDE.md

## Layout

One binary, one SQLite file, three surfaces (ingest HTTP, MCP, CLI).
`internal/archtest` fails `make check` when an import points up or sideways.

```
cmd/twillingate/     subcommands and flags; the only importer of internal/app
internal/app/        composition root: opens the store, wires the surfaces
internal/server/     ingest HTTP API; serves the JS SDK and the helper scripts
internal/api/        private API: MCP endpoint and REST routes, one auth
internal/jobs/       daily pass: salt rotation, aggregation, prune, view rebuild
internal/monitor/    availability checks, certificate and domain expiry, written as checks rows
internal/pipeline/   write buffer between ingest and the store
internal/ai/         model calls for the form spam filter: chat completions and decisions, at OpenRouter or through the cloud (AI_DSN)
internal/spam/       the form spam classifier: prompt, verdict parsing and the checker that holds, scores and releases submissions
internal/inbox/      notifications: the type vocabulary's rendering, failing-state tracking for the monitor, delivery to NOTIFY_URL
internal/manage/     project registry snapshot and its audited operations
internal/alerts/     metric alerts: definitions and templates, audited operations, evaluation, backtest and the loop
internal/reporting/  dashboards, widgets and components: validation, operations, system dashboards, cache; embeds the web app
internal/reporting/sqlbind/ the :name parameters of SQL sent to the external SQL engine, and the advice that follows its failures
internal/store/      Store interface and row types; store/sqlite owns every migration (no events: they live in the event files)
internal/config/     environment loading
internal/identity/   actor hashing and salt rotation
internal/enrich/     User-Agent and URL parsing for web hits
internal/geo/        MaxMind lookup
internal/wire/       the ingest wire format's fixed limits, shared by server and api
internal/native/     structured queries (stat, trend, breakdown) answered in Go over the event files
internal/archive/    raw events as files under data/: the per-day NDJSON log, the dump to Parquet, the month merge, retention by file, the derived sessions, identities and aliases, and the table spec the external SQL engine reads
internal/shared/     small generic leaf packages: civil (calendar dates), clientip (the address a request came from, behind trusted proxies), golden (tests' expected answers under testdata/), maindomain (a host's registrable domain), notify (sending to a channel by URL), readsql, sortkey, version
internal/shared/hll/ distinct counts, exact up to 1,024 ids then a HyperLogLog sketch (about ±2%), for internal/native
internal/sqlcheck/   tests only: prepares every SQL string the code hands database/sql against a migrated database
sqlengine/           public protocol and client for an external SQL engine over a Unix socket; stdlib only, importable by other modules
docs/                the three contract pages, embedded and served over MCP
sdk/                 browser SDK source (TypeScript); the built file is embedded by internal/server
web/                 dashboard web app source (React, TypeScript); the build is embedded by internal/reporting
deploy/              installer, systemd unit, compose file, UPGRADES.md; ship/ holds the unit template and env example ship installs
```

`app` imports the surfaces (`server`, `api`, `jobs`, `monitor`, `pipeline`);
surfaces import `manage`, `reporting`, `alerts` and the leaves, never each other; `manage`,
`alerts` and the leaves import only leaves. A surface that needs another's behaviour takes an
interface and `app` passes the implementation (`server.Enqueuer` is
`pipeline.Buffer`). Each consumer declares the slice of the store it uses
(`jobs.Store`, `manage.Store`) rather than `store.Store`. A new package goes
into the rank table in `internal/archtest/archtest_test.go`.

A small generic helper (no twillingate domain in it) is our own code in its
own leaf package under `internal/shared/`, rank 0, rather than a third-party
Go dependency; only a very reputable vendor justifies one. Domain leaves
(`enrich`, `identity`, `geo`, `config`, `inbox`) stay at the top of `internal/`.

Refusals are typed (`manage.ErrNotFound`, `manage.ErrConflict`,
`manage.ErrInvalid`, `manage.ErrBusy`, `manage.ErrTimeout`; all the
store's own values) and matched with `errors.Is`; message text is for
humans, never for matching. REST answers them 404, 409, 400, 429 and 504,
in that order.

## Web UI

Everything clickable shows the pointer cursor. `web/src/index.css` sets it
once, in the base layer, for enabled buttons, links and the interactive
ARIA roles, and `web/e2e/cursor.spec.ts` fails on a visible, enabled
control without it. Make a new clickable element one of those (a `button`,
a link, or `role="button"` on anything else) rather than adding a
`cursor-pointer` class; a deliberate other cursor goes in that spec's
`ALLOWED`, with the reason.

Nothing scrolls sideways on a 360px phone: not the page, not a section in
it (only a widget's own content may, inside its card).
`web/e2e/phone.spec.ts` visits every page, with a project whose name and
origins are too long for one line. A single-column grid says
`grid-cols-1` (an implicit `auto` column grows to its longest nowrap
line); a table with more columns than a phone fits hides or folds the
least needed ones below `sm`.

## Commits and releases

[Conventional Commits](https://www.conventionalcommits.org/):
`<type>(<scope>): <subject>`, imperative, lower case, no trailing period.
The release notes are generated from the log, so the subject is the changelog
entry. Only `feat`, `fix` and `perf` appear in the notes; `docs`, `refactor`,
`test`, `build`, `ci`, `chore` and `style` are valid and expected but never
appear in the notes, so anything a user should read about needs one of the
three published types. `!` before the colon (or a `BREAKING CHANGE:` footer)
marks a breaking change. Scopes match the tree: `store`, `server`, `jobs`,
`config`, `api`, `manage`, `pipeline`, `archive`, `geo`, `reporting`,
`shared`, `ai`, `spam`, `sdk`, `web`, `cmd`, `deploy`, `ci`; omit for repo-wide changes.

Releases are cut by hand with `gh workflow run release.yml` (optional `version`
input; blank means next patch). Pushing to `main` publishes no release, only the `edge` channel (below). Pre-1.0:
breaking changes bump the minor. The workflow has six jobs: `version`
settles the tag (the input, or the next patch) and refuses a malformed or
existing one; then three run side by side: `build` cross-compiles both
architectures' static tarballs on one runner (`make dist`), checks them
static and smoke-tests the amd64 binary, `test` runs `make check`, then the
race suite `make test`, and `image` (`build docker image`) pushes the
multi-arch image untagged, by digest; `release` (`build and publish
release`) waits for all four, tags, hands the tarballs and their checksums
to `npx changelogithub`, then tags the image with the version and `latest`;
`r2` (`publish to R2`) then runs `make ship-publish`, which hands `dist/ship/`
(both plain binaries, `deploy/ship/`'s unit template and env example, staged
by `make ship-dist`, which `make dist` runs first) to `ship publish` as the
version and `latest`; it can be re-run alone. A failure before `release` publishes nothing, and a `dry_run` dispatch
stops before `release`. Several commits
can ship under one version; notes are not hand-edited.

Every push to `main` (but one touching only `docs/superpowers/` or
`.claude/`) runs `.github/workflows/edge.yml`, which moves the `edge` channel
of the ship bucket to main's head (`make ship-dist`, then `make ship-publish
CHANNELS=edge`): `ship install twillingate --version edge`. It publishes
`dist/ship/` only: no tag, no GitHub release, no image, no immutable ship
version, and of the tests it runs only `scripts/smoke.sh`. An edge binary reports `git describe`
(`v0.27.1-3-g20c3b2f`); `release` dispatches the workflow as its last step,
so after a release edge describes itself from the new tag.

## Checks

`make check` (vet, the coverage gate without `-race`, the SQLite-free packages
with it) is what pull request CI runs; run it before pushing.
`make build` compiles one static binary without cgo (`CGO_ENABLED=0`; no C
toolchain, and `internal/archtest` refuses a cgo or DuckDB import); `make test` runs the whole suite under `-race`, about
ten times slower because modernc SQLite is instrumented too, so CI runs it only
in the release workflow. Each package must stay under go test's 10-minute
default there: a test that needs a migrated database copies one from
`internal/store/storetest` (or `snapshotAt` inside `store/sqlite`), never
migrates its own, which costs about 9s under `-race`. CI runs on pull requests only (nothing on push to
`main`) and skips jobs whose inputs a pull request does not touch: the path
rules are in the `changes` job of `.github/workflows/ci.yml`. The
SDK bundle `internal/server/twillingate.js` is committed: after any change in
`sdk/`, run `npm run build` there and commit the result, or CI's drift check
fails. The `web/` build is not committed: `make ui` (a prerequisite of
`build`, `test` and `check`, so they need Node 22) builds it into
`internal/reporting/ui/`, which the binary embeds; a bare `go build` without
it serves a 503 at `/app/`. Only `internal/reporting/ui/components.json` is
committed, since the Go server validates widgets against it: after changing a
widget contract, commit the regenerated file, or CI's `web` job (typecheck,
tests, build, then the drift check on that file) fails. Its `e2e` job runs
the Playwright suite against a built binary (`cd web && npm run e2e`).

`.github/workflows/ai-evals.yml` measures the form spam check against a real
model (`go test -tags evals ./internal/spam`, decisions and chat) weekly, on
demand and on pull requests touching `internal/spam/` or `internal/ai/`; it
reads the provider from the repository secret `AI_DSN`
(`openrouter://<key>@openrouter.ai`, the workflow adds the models) and skips
without it. Never in `make check`.

`make vuln` checks for known vulnerabilities, as `.github/workflows/vuln.yml`
does on every pull request and weekly: `govulncheck` over the Go code (what
the code can reach, the standard library of the Go release in `go.mod`
included, so a finding there means bumping `go.mod` and the Dockerfile's
`golang:` tag together), and `npm audit` over what `web/` and `sdk/` ship
(`scripts/npm-audit.mjs`: high and critical fail unless the directory's
`audit-allow.json` accepts the advisory with its reason; development tools
are reported only).

`internal/sqlcheck` (tests only) reads every SQL string the code under
`internal/` passes to `database/sql`'s `…Context` methods or to a wrapper
that hands it on, and prepares it against a migrated database: an unknown
column, a wrong argument count or a Scan that reads the wrong number of
columns fails `make check`. A query built at run time cannot be read from
the source, so its function goes in that package's `dynamic` list with the
reason; prefer constants, locals and `placeholders(n)`, which it resolves.
An entry covers its whole function, so keep functions that build SQL small.
A Go migration step runs against its own version's schema, so its file goes
in `migrationSteps` instead.

Migrations own the schema except the objects in `processOwned`
(`internal/store/sqlite/migrate.go`): today only `v_events_flat`, which the
process built before the events left SQLite and nothing builds now. An old
database may still hold it, and the migrations through 041 rebuild `events`
under it, so the migrator drops it before every pending migration; a
migration never names it, and a test refuses one that does.

## Documentation

Three pages, all served over MCP, all the contract rather than a summary:
`docs/twillingate.md` (`docs://twillingate`) for using twillingate,
`docs/reporting.md` (`docs://reporting`) for building dashboards, and
`docs/deployment.md` (`docs://deployment`) for running it. `docs/` holds those
three, `docs/litestream.md` (a backup guide for a tool twillingate ships no
code for, so not served over MCP), and `docs/plausible/README.md`, which
stays separate because it documents bytes the collector serves at
`/js/plausible-shim.js` and a test binds it to them; do not add files there (dashboard material belongs in
`docs/reporting.md`). Per-migration upgrade runbooks live in
`deploy/UPGRADES.md`.

Update in the **same commit** as the change:

| Change to | Update |
| --- | --- |
| reserved keys or event names (`internal/server/ingest.go`), the wire format (`handlers.go`) | `docs/twillingate.md` |
| the SDK's public API, `data-` attributes or defaults (`sdk/src/`) | `docs/twillingate.md` |
| project fields or the CLI/MCP surface that edits them (`internal/manage/`) | `docs/twillingate.md` |
| MCP tools, REST routes, resources (`internal/api/ops_*.go`, `expose.go`, `rest.go`, `resources.go`) | `docs/twillingate.md` |
| reporting tools, routes and resources (`internal/api/ops_reporting.go`) | `docs/reporting.md` |
| components (`web/src/components/widgets/`) | the component table and examples in `docs/reporting.md` |
| the event files' tables (`internal/archive/`) | `docs/twillingate.md` and `schemaFiles` in `internal/api/resources.go` |
| columns the system dashboards read (`internal/archive/`) | the system widgets, which `TestSystemDashboards` in `internal/reporting/system_test.go` runs |
| a migration with pre-checks or a visible change on upgrade day | `deploy/UPGRADES.md` |
| environment variables (`internal/config/`) | `docs/deployment.md` |
| install, upgrade, backup or restore procedure (`deploy/`, `Makefile`) | `docs/deployment.md`, and `docs/litestream.md` when it touches the data directory, the service user or the image |
| API auth modes or client setup (`internal/api/auth.go`, `oauth*.go`) | `docs/deployment.md` |

`internal/api/docs_sync_test.go` binds part of this in both directions
(reserved keys, tool names, routes, views, SDK symbols, environment variables,
the closed vocabularies, components and their worked examples), reading the
specific table that claims each fact.
The rest is on you.
