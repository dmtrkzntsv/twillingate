# Upgrades

One section per release that needs more than re-running the installer or
`docker compose pull`. Newest last. Back up the database first in every
case ([Back up and restore](../docs/deployment.md#back-up-and-restore)).

## v0 to v1

v1 starts the schema over: one migration holds the schema v0's 54 left, so
v1 upgrades only a database v0.29 has migrated.

1. Check the version the database is at:

   ```bash
   sudo -u twillingate sqlite3 /var/lib/twillingate/twillingate.db 'SELECT MAX(version) FROM schema_migrations'
   # compose: the image has no sqlite3, so a throwaway container reads the volume
   docker run --rm --volumes-from "$(docker compose ps -aq twillingate)" alpine:3.20 sh -c \
     'apk add -q sqlite && sqlite3 -readonly /var/lib/twillingate/twillingate.db "SELECT MAX(version) FROM schema_migrations"'
   ```

2. **54** (v0.29.x): install v1 and start it. Nothing runs on the
   database, and v0.29 can still open it if you roll back.
3. **Below 54**: v1 refuses to start, logs `the database is at v0 schema
   version N`, and changes nothing. Install v0.29.0 first
   (`install.sh --version v0.29.0`, or `TWILLINGATE_VERSION=v0.29.0` in the
   compose `.env`), following
   [UPGRADES.md as of v0.29.0](https://github.com/dmtrkzntsv/twillingate/blob/v0.29.0/deploy/UPGRADES.md)
   for the migrations it runs, start it once, then install v1.

What else changes in v1, on the day:

- **Old variable names are ignored**, not refused, so their setting falls
  back to the default. Rename what `twillingate.env` still holds:
  `LISTEN_ADDR` → `INGEST_ADDR`, `PUBLIC_URL` → `INGEST_URL`,
  `CONSOLE_DB_PATH` and `API_DB_PATH` → `CONSOLE_DATABASE_DSN`
  (`sqlite://<path>`), `CONSOLE_QUERY_MAX_ROWS` and `API_QUERY_MAX_ROWS` →
  `CONSOLE_QUERY_ROWS_MAX`, the other `API_*` → `CONSOLE_*`,
  `FORMS_DRAFT_DAYS` → `RETENTION_FORMS_DRAFT_DAYS`,
  `REPORTING_CACHE_SECONDS` / `REPORTING_REFRESH_SECONDS` →
  `REPORTING_CACHE_MAX_AGE` / `REPORTING_REFRESH_MAX_AGE` (durations),
  `EVENTS_DIR` → `DATA_DIR`. `ENGINE_MEMORY_LIMIT`, `ENGINE_MAX_CHILDREN`
  and `QUOTA_CHECK_RATIO` are gone.
- **`POST /api/events` is gone**: collectors post to `/ingest/events`.
- **`$pageview` is not a view**: send `$page_view`.
- **The SDK's `page(fn)` is gone**: register the listener with `onPage(fn)`.
- **`-api` is an unknown flag**: use `-console`. A split install from
  before v0.13 still running `twillingate@api`: `systemctl disable --now
  twillingate@api && systemctl enable --now twillingate@console` first.
- **The console signs in again** in a browser that held only a token an
  older build left in `localStorage`.
