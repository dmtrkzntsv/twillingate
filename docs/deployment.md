# Deployment

The operator's runbook, served over MCP as `docs://deployment`: installing
twillingate, configuring it, connecting clients, backing it up and getting it
back. Using it is [twillingate.md](twillingate.md). One process serves two
surfaces: ingest, and the console (MCP, REST, the login, the dashboards at
`/app/` and shared widgets at `/share/`). Its state is one SQLite file
(settings) and the event files under `DATA_DIR`.

## Install

Linux on amd64 or arm64 (64-bit only), or Docker on the same. The binary is
static, so any distribution runs it; `install.sh` needs systemd. Plan on 1 GB
of memory. The unit and compose files set `GOMEMLIMIT=256MiB`, a soft target
the process may pass, not a bound. SQL runs on an
[external SQL engine](#external-sql-engine), a process of its own whose memory
comes on top.

### docker compose

The image (`ghcr.io/dmtrkzntsv/twillingate`) runs as uid and gid 10001 and
keeps the database and the event files in the `/var/lib/twillingate` volume.
It has no shell: run CLI commands through
`docker compose exec twillingate twillingate …`.

```bash
mkdir twillingate && cd twillingate
curl -fsSLO https://raw.githubusercontent.com/dmtrkzntsv/twillingate/main/deploy/compose/docker-compose.yml
docker compose up -d
docker compose exec twillingate twillingate project create -name myapp -origin https://myapp.com
docker compose exec twillingate twillingate key issue -project-id 1 -label web
```

Settings go in `.env` beside the compose file.

### systemd

```bash
# From a published release (no checkout needed):
curl -fsSL https://raw.githubusercontent.com/dmtrkzntsv/twillingate/main/deploy/systemd/install.sh | sudo bash
# Or from a checkout (Go and Node 22 on the host): git clone, make build, then
sudo ./deploy/systemd/install.sh          # --user NAME to skip the prompt, --yes for defaults
```

The curl form takes the latest release's tarball for this architecture
(`--version v1.0.0` to pin) and verifies its SHA256. The installer creates a
system account, `/usr/local/bin/twillingate`, `/var/lib/twillingate` (0750,
owned by it), `/etc/twillingate/twillingate.env` and the units, with the
`twillingate@.service` template for a
[split install](#hostnames-and-processes). Re-running it upgrades: the env
file and account are kept, running units are restarted (a stopped one stays
stopped), and it exits non-zero if one stays down. Then edit the env file and
create the first project:

```bash
sudo vi /etc/twillingate/twillingate.env
sudo -u twillingate sh -ac '. /etc/twillingate/twillingate.env; twillingate project create -name myapp -origin https://myapp.com'
sudo -u twillingate sh -ac '. /etc/twillingate/twillingate.env; twillingate key issue -project-id 1 -label web'
sudo systemctl start twillingate
curl -s localhost:8080/healthz            # → {"status":"ok"}
# Ingest check: 202 and {"accepted":1,...}; an Origin outside allowed_origins gets 403.
curl -i -X POST http://localhost:8080/ingest/events \
  -H 'Content-Type: application/json' -H 'Origin: https://myapp.com' \
  -d '{"key":"ak_…","events":[{"name":"$page_view","attributes":{"$host":"myapp.com","$path":"/"}}]}'
```

Every CLI command on a systemd host needs the unit's environment, as above.

### Behind a reverse proxy

Put TLS in front of port 8080: Caddy, nginx or a Cloudflare tunnel. The
systemd install binds to loopback; the compose file publishes `8080` on every
interface, so with a proxy on the same host publish `127.0.0.1:8080:8080`
instead. Any number of hostnames can proxy to it:
`/js/twillingate.js` is rendered per request for the origin it was asked on
(the `Host` header plus the forwarded scheme).

```
t.example.com, t.example.org {
    reverse_proxy 127.0.0.1:8080
}
```

- The proxy must be one of `TRUSTED_PROXIES` (one on the same host or private
  network is, by default), pass `Host` through, append the client to
  `X-Forwarded-For` and set `X-Forwarded-Proto`. Caddy and cloudflared do;
  nginx needs `proxy_set_header Host $host;`,
  `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;` and
  `proxy_set_header X-Forwarded-Proto $scheme;`.
- From a trusted proxy the client's address is the right-most
  `X-Forwarded-For` entry that is not itself a trusted proxy. A proxy that
  hands on the client's header without appending to it lets the client name
  its own address. A request from any other peer is taken as coming from that
  peer, whatever its headers say. `CF-Connecting-IP` is never read.
- Default `local` trusts every peer on loopback and the private ranges. Where
  clients themselves arrive from such an address (rootless Docker or Podman
  port forwarding, a LAN with no proxy, clients on a private network behind
  the proxy), list the proxies' own addresses instead, or `none` with no
  proxy.
- With `GEO_DSN=cloudflare://`, a proxy the internet can reach without
  passing Cloudflare should strip `CF-IPCountry`.
- Without a forwarded scheme the collector uses the scheme of `INGEST_URL`. A
  `Host` that is not a plain hostname (optional port aside) leaves the SDK
  file originless and the SDK dormant with a browser console warning.
- Snippets name `INGEST_URL`; change the `src` per hostname. Keep the console
  on one hostname: the login is bound to it.
- A dashboard loads its widgets over one streamed response
  (`POST /api/widgets/stream`, `text/event-stream`), which a proxy must not
  buffer. Caddy and cloudflared flush it as it comes. nginx honours the
  `X-Accel-Buffering: no` header the console sends; if the configuration
  ignores it, add `proxy_buffering off;` to the console's `location`. The
  stream sends a keepalive every 15 seconds, so a proxy read timeout must be
  longer.

## Configure the collector

Environment variables, read from `/etc/twillingate/twillingate.env` (compose:
`.env`). A variable not in this table is ignored.

| Variable | Meaning |
| --- | --- |
| `INGEST_ADDR` | Address to bind. Default `127.0.0.1:8080` (the docker image sets `0.0.0.0:8080`). |
| `TRUSTED_PROXIES` | The reverse proxies whose `X-Forwarded-For`, `X-Forwarded-Proto` and `CF-IPCountry` are believed: a comma-separated list of IP addresses and CIDR prefixes (`10.0.0.0/8, 2001:db8::1`). `local` stands for loopback, the private and the link-local ranges and may be mixed with others; `none` believes no header. Default `local`. **A proxy that connects from a public address must be listed** (for Cloudflare connecting straight to this server, [its ranges](https://www.cloudflare.com/ips/)), or every visitor counts as the proxy. An unparseable value refuses the boot. See [Behind a reverse proxy](#behind-a-reverse-proxy). |
| `INGEST_DISABLED` | `true` or `1` makes `POST /ingest/events` and `POST /ingest/forms/{name}` refuse every request with `429` and `Retry-After: 3600`, writing nothing. Preflights, the SDK scripts, `/healthz` and the console answer as usual, and `limits` reports `ingest_disabled`. On a split install set it for both processes. An unparseable value refuses the boot. Default `false`. |
| `INGEST_URL` | The collector's public base URL (`https://twillingate.example.com`). Embed snippets and the MCP integration guidance are built from it; unset, they carry a placeholder. Defaults to `CONSOLE_URL` when both surfaces share one listener. Set both when ingest has a hostname of its own, and set it on a separate console process. |
| `DATABASE_DSN` | `sqlite://<path>`. Required. |
| `DATA_DIR` | Directory of the event files. Default `data/` beside the database's file (`/var/lib/twillingate/data`). It may not hold the database, and both processes of a split install need the same value. Its filesystem must support `flock` (not some FUSE or SMB mounts): the ingest process holds `.lock` in it, and a second ingest process refuses to start. To move it: stop the service, move the directory, set the variable, start. |
| `GEO_DSN` | Country lookup: `cloudflare://` (the `CF-IPCountry` header), `maxmind://<license-key>`, or `none://`. Default `cloudflare://`. |
| `LOG_LEVEL` | `debug`, `info`, `warn`, `error`. Default `info`. |
| `LOG_FORMAT` | `json` or `text`. Default `json`. |
| `LOG_FILE` | Log to this path instead of stdout. |
| `BUFFER_FLUSH_MAX_EVENTS` | Flush once this many events are buffered. Default 1000. |
| `BUFFER_FLUSH_INTERVAL` | Flush at least this often. Default `5s`. |
| `BUFFER_CAPACITY` | Bounded queue size; excess is dropped rather than growing memory. Default 10000. |
| `INGEST_LATE_DAYS` | Days back a client timestamp may lie; an older one is clamped to this edge, counted, never dropped. From 1 to `RETENTION_DAYS`. Default 1. |
| `RETENTION_DAYS` | Days the event files are kept, in whole months: a month file is deleted once its last day is older. At least 1. Default 400. |
| `RETENTION_FORMS_DRAFT_DAYS` | Days a form created by its first submission accepts submissions as a draft; unless approved by then, it refuses them and the daily pass archives it. Read when a draft is created or restored. At least 1. Default 7. |
| `ATTRIBUTION_DAYS` | How many days before a form submission its source is looked for ([Form submissions](twillingate.md#form-submissions)). From 1 to `RETENTION_DAYS`. Default 7, or `RETENTION_DAYS` when that is smaller. |
| `RETENTION_ARCHIVED_DAYS` | Days after archiving that the daily pass deletes a project (with its data and widget shares), a dashboard, a widget, a widget share, a form (with its submissions), a form submission or an alert (with its evaluations). 0 keeps archived items forever. Default 30. |
| `RETENTION_SPAM_DAYS` | Days after a form submission was marked as spam that the daily pass deletes it, whatever `RETENTION_ARCHIVED_DAYS` says; one that was also archived goes at the earlier deadline. 0 keeps spam forever. Default 30. |
| `CONSOLE_AUTH_DSN` | Authentication for the console (MCP, REST and the dashboards' data): `token://<token>?password=…` for the built-in browser login (see [The console](#the-console)), or `oauth://<issuer-host>` for your own identity provider. Unset, bare `serve` skips the console with a warning. |
| `CONSOLE_ADDR` | Give the console its own listener. Defaults to `INGEST_ADDR` (shared). |
| `CONSOLE_URL` | The console's public origin, no path (`https://console.example.com`). The login, share links and notification links are built on it. Defaults to `INGEST_URL`. |
| `CONSOLE_DATABASE_DSN` | Database the console reads for queries, as `sqlite://<path>` (a copy or replica of the store, say). Defaults to `DATABASE_DSN`. |
| `CONSOLE_QUERY_TIMEOUT` | Time limit of one query: reads, the `query` operation and a widget's SQL. Default `30s`. |
| `CONSOLE_QUERY_ROWS_MAX` | Row cap on the `query` operation and a widget's SQL. Default 1000. |
| `SQL_ENGINE_SOCKET` | Path of the Unix socket of the [external SQL engine](#external-sql-engine). Unset, SQL is refused and everything else works. Default empty. |
| `REPORTING_CACHE_MAX_AGE` | How long an ordinary widget data request reuses a `sql` or `query` widget's loaded value. 0 turns the cache off, for `fresh=true` requests too. Default `15m`. |
| `REPORTING_REFRESH_MAX_AGE` | A `fresh=true` request reuses a result younger than this instead; must not exceed `REPORTING_CACHE_MAX_AGE` when that is non-zero. Default `1m`. A dashboard with auto-refresh on reloads every max(`REPORTING_CACHE_MAX_AGE`, `REPORTING_REFRESH_MAX_AGE`) while its window has focus; both 0 removes the option. |
| `MONITOR_INTERVAL` | Seconds between a project's availability checks, 10 to 3600. Default 120. A project gets one check per interval; its enabled monitors take turns ([Monitoring](twillingate.md#monitoring)). |
| `MONITOR_TIMEOUT` | Seconds a site has to answer before the check counts as down, 1 to 60 and below `MONITOR_INTERVAL`. Default 5. Also the limit of the daily certificate read. |
| `MONITOR_DISABLED` | `true` stops all monitoring: no check runs, no row is written, a check on demand is refused. Monitors can still be edited. Default `false`. |
| `AI_DSN` | The model behind the form spam filter. `openrouter://<key>@openrouter.ai?model=<model>&decision_model=<model>` calls OpenRouter with your key: use a dedicated key with a spending limit set at OpenRouter. `twillingate://?model=<model>&decision_model=<model>` calls the [twillingate cloud](#ai-through-twillingate-cloud). At least one of `model` (chat completions) and `decision_model` (decisions); an empty one turns that kind off. `json=0` stops sending the reply's JSON schema to chat models that refuse one. Any other parameter, or an unparseable value, refuses the boot. Unset, AI is off; set, nothing is checked until `SPAM_FILTER` is `on`. Default empty. |
| `SPAM_FILTER` | `on` sends every project's new form submissions to the model `AI_DSN` names; `off` sends and holds nothing, and marking spam by hand still works. `on` without `AI_DSN`, or any other value, refuses the boot. Default `off`. |
| `NOTIFY_URL` | The one channel [notifications](#notifications) are sent to, in one of the formats below. Unset, they stay in the console's inbox. A URL that does not parse refuses the boot. It holds secrets: keep it in the env file. Default empty. |
| `NOTIFY_REMIND_HOURS` | Hours between the reminders of a site still down, a certificate or domain still failing, or a silence alert still breached. 1 to 168. Default 4. |
| `NOTIFY_BRIEF_OUTAGE_SECONDS` | An outage shorter than this, from the first failed check to the good one, is one `uptime_blip` notification instead of a down and an up; the down notification waits this long. 0 to 3600; 0 sends down and up for every outage. Default 60. |
| `NOTIFY_PUBLIC_ONLY` | `on` sends notifications to public addresses only: a `NOTIFY_URL` host that is loopback, private, link-local or another special-purpose address (as uptime checks refuse) fails for good, with `blocked_destination`; no redirect is followed and no proxy is used; the address is checked again on the socket, so a name that resolves differently later cannot get past it. `off` sends anywhere, a host on your network included. Any other value refuses the boot. Default `off`. |

Day counts end in `_DAYS` and take a whole number; every other time
(`BUFFER_FLUSH_INTERVAL`, `CONSOLE_QUERY_TIMEOUT`, `REPORTING_*_MAX_AGE`) is a
duration with a unit: `90s`, `15m`, `1h`.

### Notifications

Each notification ([what raises one](twillingate.md#notifications)) is an
item in the console's inbox and, with `NOTIFY_URL` set, the same message in
one channel: a title led by an emoji and the project
(`🔥 Blog · https://blog.example is down`) and a link to the console page
under `CONSOLE_URL`. Form field values are never sent. With
`MONITOR_DISABLED`, forms still notify and no monitor reminder is sent.

| Channel | `NOTIFY_URL` |
| --- | --- |
| Telegram | `telegram://<bot-token>@telegram?chats=<chat-id>[,<chat-id>…]` |
| ntfy | `ntfy://[<user>:<password>@]<host>/<topic>`; `?scheme=http` for a server without TLS |
| Slack | `slack://hook:<a>-<b>-<c>@webhook`, from the webhook URL `https://hooks.slack.com/services/<a>/<b>/<c>` |
| Discord | `discord://<token>@<webhook-id>`, from the webhook URL `https://discord.com/api/webhooks/<webhook-id>/<token>` |
| JSON webhook | `generic://<host>[:<port>]/<path>[?<query>]` (HTTPS) or `generic+http://…`: a POST of `{"title","body","link"}` |
| Email | `smtp://[<user>:<password>@]<host>[:<port>]?from=<address>&to=<address>[,<address>…]`; port 587 by default, STARTTLS required unless `&starttls=no` |

A send is tried within seconds. A temporary failure (a network error, a
timeout, a 5xx, 408 or 429, an SMTP 4xx) is retried after 1, 5 and 15
minutes, then hourly, until the notification is 6 hours old; any other
failure is final. A notification not tried within an hour of its creation
(the process was down, say) is skipped. A failure is logged and shown as the
service and a category: `auth_failed` or `refused` with the HTTP status or
SMTP code, `unreachable`, `timeout`, `blocked_destination` (with
`NOTIFY_PUBLIC_ONLY=on`) or `invalid`; never the URL, the host or the
destination's own error text. Text from a form's name is escaped, so it neither
formats nor pings (`*name*`, `@everyone`). With several Telegram chats, a
send that one chat accepted counts as sent.

### AI through twillingate cloud

With `AI_DSN=twillingate://?model=…&decision_model=…`, `SPAM_FILTER=on` and
`CONSOLE_AUTH_DSN=oauth://<cloud host>`, the spam filter's calls go to that
cloud and are attributed to the instance owner's account.

- There is no Connect step: the instance gets its grant when the owner signs
  in to the console, for every project on it. A static or API token cannot
  hand one over.
- A grant refused for good (revoked at the cloud, expired, the account no
  longer the owner) marks the connection broken: AI stays off, one
  `ai_disconnected` notification is raised, and the owner's next console
  sign-in repairs it.
- A cloud that cannot be reached, or an instance paused at the cloud, only
  pauses the checks; submissions held meanwhile are released as genuine at
  their 2 minutes.
- After changing `CONSOLE_AUTH_DSN` or `CONSOLE_URL`, the stored connection
  is ignored until the owner signs in again.
- The refresh token is stored unencrypted in the database (`ai_connection`),
  so it is in every backup and readable by whoever reads the database. It can
  only spend the account's AI credit for this instance and can be revoked at
  the cloud. Each refresh rotates it, so a restored backup shows as
  disconnected until the owner's next sign-in.
- To stop AI on an instance, set `SPAM_FILTER=off`.

### Low-resource hosts

- Use a 64-bit OS (Raspberry Pi OS 64-bit on a Pi 3, 4, 5 or Zero 2 W).
- Raise `BUFFER_FLUSH_INTERVAL` (say `30s`): fewer, larger writes.
- Keep `GOMEMLIMIT` and keep `GEO_DSN` off `maxmind://`, which holds a
  database in memory.
- Lower `RETENTION_DAYS` if the event files outgrow the disk.

## The console

The console is the authenticated surface: streamable HTTP MCP at
`https://twillingate.example.com/mcp` and REST under
`https://twillingate.example.com/api/`, on one listener, behind one
`CONSOLE_AUTH_DSN`. There is no stdio server: every client talks to the
running collector over the network.

> **A connected session reads every non-archived project, personal data
> included, and can use the management tools.** There is no per-project
> scoping. Treat the token and the password as admin credentials.

### Set it up

The binary runs its own login: every client connects through a browser page
that asks for a password.

1. Mint the token. `keygen -console` prints `CONSOLE_AUTH_DSN=token://ar_…`:
   ```bash
   sudo -u twillingate sh -ac '. /etc/twillingate/twillingate.env; twillingate keygen -console'
   # compose: docker compose exec twillingate twillingate keygen -console
   ```
2. Set it in `/etc/twillingate/twillingate.env` (compose: `.env`) with a
   password, in single quotes (the commands above load the file with `sh`,
   where an unquoted `&` cuts the value short). The login also needs the
   public address, as `INGEST_URL` or `CONSOLE_URL`:
   ```
   CONSOLE_AUTH_DSN='token://ar_…?password=<password>'
   INGEST_URL=https://twillingate.example.com
   ```
3. Restart, then check that `/mcp` asks for a login:
   ```bash
   sudo systemctl restart twillingate        # compose: docker compose up -d
   curl -si -X POST https://twillingate.example.com/mcp | grep -i www-authenticate
   # → WWW-Authenticate: Bearer resource_metadata="https://twillingate.example.com/.well-known/oauth-protected-resource/mcp"
   ```

| Parameter | Meaning |
| --- | --- |
| `password` | What the login page asks for; setting it turns the login on. Wrong ones are limited per client address (an IPv6 one by its /64): five a minute, twenty an hour, then `429` until the window ends; browsers that never signed in here also share fifty a minute between them. No minimum length is enforced. In the DSN, percent-encode `&` as `%26`, `#` as `%23`, `%` as `%25`, `;` as `%3B` and `+` as `%2B`. |
| `resource` | The console origin, no path, when it must differ from `CONSOLE_URL` (its default). A value with a path refuses the boot. |
| `redirect` | An extra host clients may return to, such as `redirect=app.example.com`; repeat once per host. |
| `insecure` | `insecure=1` lets the console origin be plain `http` on any host (`http://homelab:8290` on a tailnet); without it, `http` refuses the boot except on `localhost`, `127.0.0.1` and `[::1]`. Use it only where the link itself encrypts (Tailscale, WireGuard, a VPN). MCP web connectors such as claude.ai still need `https`. |

Clients may return to these hosts without a `redirect=` entry, at any port
and path:

- `localhost`, `127.0.0.1` and `[::1]`, over `http` or `https`;
- `claude.ai`, `chatgpt.com` and Gemini's
  `oauth-redirect.googleusercontent.com`,
  `oauth-redirect-sandbox.googleusercontent.com` and
  `oauth-redirect-test.googleusercontent.com`, over `https` (Google's relay is
  shared by every Gemini user, so enter the password only on a login you
  started yourself);
- the dashboards' own callback, exactly `<resource>/app/callback` (the console origin with its configured port, no query).

Any other host is refused until added as `redirect=<host>`, then works over
`https`, matched exactly (`claude.ai` does not admit `foo.claude.ai`). A
self-chosen token must not contain `?`.

### Connect a client

The console shows these steps with the server's own `/mcp` address under
**MCP** in the sidebar (`/app/mcp`), and on the Projects page
until the first project exists.

- **claude.ai, Claude Desktop:** Settings → Connectors → **Add custom
  connector**, URL `https://twillingate.example.com/mcp`, client id and
  secret empty.
- **ChatGPT:** the same URL, OAuth authentication.
- **Gemini:** connect an MCP server → **Cloud MCP**, the same URL, client id
  and secret empty.
- **Claude Code:**
  `claude mcp add --transport http twillingate https://twillingate.example.com/mcp`,
  then `/mcp` → *Authenticate*.
- **Codex:**
  `codex mcp add twillingate --url https://twillingate.example.com/mcp`,
  which opens the sign-in (else `codex mcp login twillingate`).
- **Any other MCP client** uses the same URL. If its login stops at "The
  redirect URI's host is not allowed", the page and the
  `mcp login: redirect rejected` log line name the URI; add its host as
  `redirect=<host>`.

Access tokens last an hour and refresh silently, each refresh extending the
login by 30 days. Logins are not stored, so there is no per-client
revocation:

| Change | Effect |
| --- | --- |
| new token or password | every client logs in again |
| new `resource` | every client logs in again |
| `password` removed | issued tokens are voided |
| `redirect` edited | new logins follow the new list; connected clients are unaffected |
| client unused 30 days | it logs in again |
| restart or upgrade | connected clients are unaffected |

A client that can send headers can present the token itself instead of
logging in, over MCP or the REST routes
([twillingate.md#http-api](twillingate.md#http-api)). A bare
`CONSOLE_AUTH_DSN='token://ar_…'` turns the login off and leaves only this.

```bash
curl -H "Authorization: Bearer ar_…" \
  "https://twillingate.example.com/api/projects/1/views/overview?from=…&to=…"
claude mcp add --transport http twillingate https://twillingate.example.com/mcp \
  --header "Authorization: Bearer ar_…"
```

Rotating means a new token and a restart, then re-adding any client that
holds the old header.

### Other auth modes

```bash
CONSOLE_AUTH_DSN='oauth://auth.example.com[?resource=<origin>][&audience=<aud>]'
```

For an identity provider you already run (Keycloak, Auth0, Authentik, …):
the server validates the JWTs it issues and serves no login page. `resource`
defaults to `CONSOLE_URL` and must be an origin with no path;
`oauth+insecure://` allows a plain-http provider in development. The provider
must supply:

1. **RFC 8414 metadata** at `<issuer>/.well-known/oauth-authorization-server`
   with a `jwks_uri`. Many providers publish only OIDC discovery, so check:
   `curl -s https://auth.example.com/.well-known/oauth-authorization-server | jq .jwks_uri`.
   The server fetches it at startup and refuses to boot without it. A token
   signed with an unknown `kid` makes it read the keys again, at most once a
   minute: after a key rotation, wait that long before judging it.
2. **Asymmetrically signed JWT access tokens** (RS/ES/PS); HMAC, `alg=none`
   and opaque tokens are rejected.
3. **An `aud` claim containing the resource origin or `<origin>/mcp`**, or
   the `audience=` value when one is set. Without a match, logins loop.
4. **For claude.ai:** Dynamic Client Registration (RFC 7591), or a hand-made
   client whose id is entered in the connector.

### Hostnames and processes

`CONSOLE_ADDR` gives the console its own listener; unset, it shares the
ingest one. Put the console on its own hostname when you can, with
`CONSOLE_URL` set to that origin: only `/ingest/`, `/js/` and `/healthz` have
to be public. For separate processes, use the `twillingate@.service`
template: its instances run `serve -ingest` and `serve -console`. Naming a
flag makes that surface's misconfiguration a hard error, where a bare `serve`
warns and skips the console.

```bash
sudo systemctl disable --now twillingate
sudo systemctl enable --now twillingate@ingest twillingate@console
```

Disable the bare unit first: enabling both it and an instance binds the same
listeners at the next boot. An upgrade restarts running instances and leaves
the bare unit disabled.

> **A console-only process still runs the daily pass against
> `DATABASE_DSN`.** Set `CONSOLE_DATABASE_DSN` (what the console reads) and
> `DATABASE_DSN` (what the pass writes) deliberately: aimed at a copy of the
> database, a console-only unit writes to that copy on every pass.

### External SQL engine

twillingate answers SQL (SQL widgets and `query`'s `sql`) on an external SQL
engine: a separate process that serves a small HTTP and JSON protocol on a
Unix socket and reads the event files from its own read-only mount of
`DATA_DIR`. Set `SQL_ENGINE_SOCKET` to its socket. The SQL is DuckDB's
dialect. Structured queries, the analytics tools and the built-in dashboards
need no engine.

- **Without one**, SQL is refused as `invalid` with "SQL needs an external SQL
  engine (SQL_ENGINE_SOCKET)", `list_components` leaves `sql` out of
  `source_types`, and a stored SQL widget stays, its card showing the refusal.
- **At start**, a `serve` with the console calls `GET /v1/health`. Another
  protocol version stops the start; no answer is a logged warning, and each
  query tries again, so the engine may start before or after twillingate. A
  query the engine cannot answer is refused with "the SQL engine failed
  (SQL_ENGINE_SOCKET)", the cause logged.
- **The socket is unauthenticated**: whoever can connect reads every
  project's events. Put it in a directory only the twillingate service user
  (or a group the two services share) can traverse, mode `0750`, the socket
  at `0660`, for example `/run/twillingate/sql-engine.sock`; with containers,
  a volume mounted in both. Mount `DATA_DIR` into the engine read-only.

The protocol, version 1 (types, a client and fixtures:
[sqlengine/protocol.go](https://github.com/dmtrkzntsv/twillingate/blob/main/sqlengine/protocol.go)):

- `GET /v1/health` answers `{"protocol": 1, "engine": "<name> <version>"}`.
- `POST /v1/query` takes `{"sql", "args", "max_rows", "mode", "page",
  "scope", "confine", "tables"}`. `mode` is `rows` (the statement's rows),
  `text` (every cell as text), `shape` (the columns only), `page` (a
  filtered, sorted page of a remote table, with `__tw_matched` and
  `__tw_total` appended) or `count` (`["total","matched"]` for a page with no
  row). In mode `page`, a `page.limit` of 0 means `max_rows` and a larger one
  is refused. `tables` names the files to read, per project (Parquet files,
  logs, session files and the days they do not cover, identities, aliases),
  every path relative to `DATA_DIR`, with the event and attribute rules to
  apply. The deadline travels as `X-Timeout-Ms`, a cancelled request as the
  connection closing.
- A success is `{"columns", "rows", "truncated"}`: each cell JSON null, a
  boolean, a number or a string (dates, times, timestamps, UUIDs, NaN and the
  infinities). twillingate reads at most 256 MiB of an answer.
- An error is `{"error": {"kind", "message"}}` with status 400 (`refused`,
  `sql`), 409 (`stale`: a file the table spec names is gone), 503 with
  `Retry-After` (`busy`), 504 (`timeout`) or 500 (`out_of_memory`,
  `out_of_memory_loading_logs`, `exited`, `internal`).
- twillingate sends each query as it comes and waits up to
  `CONSOLE_QUERY_TIMEOUT`: an engine that runs fewer at once queues the rest
  and answers `busy` only when it cannot. `busy` is not retried (the client
  gets a `busy` refusal, 429 with `Retry-After` over REST); after `stale`, twillingate rebuilds
  the table spec and sends the query again, three attempts in all.

#### Engine requirements

- **Unknown fields.** Ignore any request field, top level or nested, that
  version 1 does not define: version 1 grows by adding fields. twillingate
  ignores unknown fields of an answer the same way.
- **The eight tables.** `events`, `views`, `product`, `measures`, `checks`,
  `sessions`, `identities` and `aliases`, with the columns, types and
  meanings in [Writing SQL against the event files](twillingate.md#writing-sql-against-the-event-files).
  `events` is the union, by column name, of the spec's Parquet files and
  open logs, without the rows of family `checks` (a row with no family
  stays), with one `attr_<key>` VARCHAR column per attribute key any of them
  carries. `views`, `product`, `measures` and `checks` are the rows of one
  `family`, `measures` with `bucket` added. A column a file lacks reads
  NULL. The `v` key of a log line (its format version) is no column.
- **Rules on read.** Apply `tables.rules` to `events`, `views`, `product`
  and `measures`, never to the other four tables. Their meaning is in
  [Event and attribute rules](twillingate.md#event-and-attribute-rules); on
  the wire a merge is a `rename`, and:
  - an event rule matches the project, the family and the exact name,
    case-sensitively. A `rename` reads the event under `to`; a `block` leaves
    it out, as does a `rename` whose `to` is blocked in the same project and
    family;
  - an attribute rule covers the project's `product` and `measures` rows
    only and matches its key's column case-insensitively, as DuckDB matches
    column names. A renamed or blocked key's column reads NULL on those
    rows. The target's column reads the target's own value, else the values
    of the keys renamed into it, in key order (a `coalesce`); a target no
    file has is added as a column. A rename whose key and target are the
    same column changes nothing; one onto a blocked key only blanks the key.
- **The open logs.** Each `.log` is NDJSON, one event per line, shaped like
  its Parquet row: the same column names, attributes flat as `attr_<key>`
  with the key as sent, empty fields left out. Keep the first line per `id`,
  in file order (a resend appends the same `id` again), and skip a line that
  does not parse (ingest may be writing the last one). Read `ts` and
  `received_at` as TIMESTAMP, `day` as DATE, `project_id`, `display_width`,
  `display_height` and `consent` as BIGINT, `value` and `sample_rate` as
  DOUBLE, and every other key as text, never inferring a type from the
  values. Of keys equal but for case, the first in byte order keeps its name
  and each next one is named `<key>_<n>`, the first `n` free (`attr_Plan`,
  `attr_plan_1`).
- **Sessions.** `sessions` is the union of the spec's session files and, for
  each project's `session_gaps` (days the files do not cover, both ends
  inclusive), the sessions derived from that project's views of those days,
  before the rules. A view with a `session_id` belongs to that declared
  session; any other starts a new one when it is the actor's first view of
  the day or comes more than 30 minutes (1,800 seconds) after the actor's
  previous view. The day is part of the session's key, so midnight UTC cuts
  a session. Views at the same second are ordered by `id`; `duration_sec` is
  the whole seconds between the first and the last view.
- **Identities and aliases.** When the spec names a project's file, use it
  and fold in what the project's open logs add; when it names none (`""`),
  derive the table from every event of the project. Folding keeps one row
  per key: the earliest `first_seen`, the latest `last_seen`, the counts
  added up and the `name` sent with the latest event that carried one.
- **`scope`.** With a project id, each table reads only that project's rows,
  as if the SQL had filtered `project_id`; `null` reads every project the
  spec names.
- **`confine`.** Refuse, as `refused` and before anything runs, SQL that
  reads anything but the eight tables and its own `WITH` names: a table
  function other than `range`, `generate_series` and `unnest`, a file named
  in `FROM`, a name with a schema or catalog (`main.events`), any other
  table or view, and `SHOW`. A path inside a string compared as text is just
  text. Whatever `confine` says, run one read-only statement, never write,
  read no file the spec does not name, and refuse a spec path that is
  absolute or climbs out of `DATA_DIR`.
- **Arguments.** `args` binds `$tw_<name>` parameters, always as strings;
  the SQL casts them (`CAST($tw_project AS BIGINT)`). A `$tw_p<n>` name is
  the page's own.
- **`text` and `page` cells.** Every cell as text, column names, column
  order and row order kept: NULL as `""`, a DOUBLE, FLOAT or DECIMAL as its
  DOUBLE's shortest text without a trailing `.0` (`100`, `3.5`), any other
  value as DuckDB casts it to VARCHAR.
- **`page` and `count`.** Filters and sort compare those cells as
  [Filtering and paging a table](reporting.md#filtering-and-paging-a-table)
  defines: equality on the exact text, `<` and `>` as numbers when the value
  is a decimal number and as code-point text otherwise, empty cells matching
  only `!=` and `not in`, non-empty before empty, numbers before text, ties
  broken by every column in order; without `sort`, the query's own order. A
  `distinct` page answers the columns `value` (the cell), `rows` (its row
  count, as text), then the two counts: one row per value among the rows
  that pass the filters on the other columns (a filter on the distinct
  column itself is ignored), the most rows first, then by value in sort
  order; its `__tw_matched` counts values.
- **Status and deadline.** Answer each error kind with its status, `stale`
  whenever a spec file is missing or vanishes mid-read. Stop a query when
  `X-Timeout-Ms` passes (504 `timeout`) or the connection closes.

### Troubleshooting a connection

| Symptom | Cause and fix |
| --- | --- |
| `404` on `/mcp` or `/api/` | The console is off: `CONSOLE_AUTH_DSN` is unset, or the env file was not loaded. `journalctl -u twillingate \| grep 'console disabled'` shows the warning. (A DSN that is set but does not parse stops the process instead.) |
| `401` on connect | Run the curl from [Set it up](#set-it-up). A `401` carrying the `resource_metadata` challenge means the server is fine: the client or the password is the problem. |
| Connects but no tools, a refused redirect host, a right password not recognised | The endpoint path, the redirect hosts and the password's percent-encoding: see [Set it up](#set-it-up). |
| "Too many attempts" for every login at once | The proxy in front is not in `TRUSTED_PROXIES`, so all logins share one address's limit. |
| Login loops in `oauth://` mode | The token's `aud` does not match: see [Other auth modes](#other-auth-modes). |

## Dashboards at /app/

Wherever the console is served, `/app/` serves the dashboards beside it:
`https://twillingate.example.com/app/`. The root of the console's listener
redirects there; an ingest-only listener answers 404. Agents build the
dashboards over MCP ([reporting.md](reporting.md)). The page loads without a
login and reads everything through `/api/`, with the same login as any other
client:

- **`token://` with a password:** the page shows the login on its own host
  and returns to `/app/callback` there. On `CONSOLE_URL`'s host that needs no
  entry; any further hostname needs `redirect=<host>`. The login trusts only
  configured hosts, never a request header. A login lasts 30 days from last
  use.
- **A bare `token://`:** the page asks for the token.
- **`oauth://`:** the page reads the provider's RFC 8414 metadata at the
  issuer root, registers itself by dynamic client registration (RFC 7591)
  and logs in, returning to `/app/callback` on the host it is opened on,
  which the provider must allow. It calls the provider from the browser, so
  the provider's metadata, registration and token endpoints must allow
  cross-origin requests. A provider without dynamic registration, with an
  issuer that has a path, or publishing only
  `/.well-known/openid-configuration` gets the token prompt instead.

The page installs as an app from the browser and needs no proxy or CDN rules
of its own.

### Shared widgets on a private console

A shared widget is public at `CONSOLE_URL/share/<id>`: a page and two images
that need no token ([reporting.md](reporting.md#sharing-a-widget)).
`CONSOLE_URL` is also the login's origin, so a console on a LAN or tailnet
keeps one public hostname for both: the internet reaches only `/share/*`
there, and `/app/`, `/api/`, `/mcp` and the login answer under the same
hostname only to private addresses. Your own machines must then reach the
proxy over the private network: split DNS, or the proxy's tailnet address
for that name. With Caddy in front of a console on `127.0.0.1:8080`:

```
console.example.com {
	@private remote_ip private_ranges 100.64.0.0/10
	handle /share/* {
		reverse_proxy 127.0.0.1:8080
	}
	handle @private {
		reverse_proxy 127.0.0.1:8080
	}
	handle {
		respond 404
	}
}
```

`private_ranges` covers the loopback and private IPv4 and IPv6 ranges;
`100.64.0.0/10` adds a tailnet. `remote_ip` reads the connection's own
address, so behind a further proxy or CDN use `client_ip` with
`trusted_proxies` instead. A console that is already public needs nothing.

## Operate and recover

### Routine operations

| Task | Command |
| --- | --- |
| Logs | `journalctl -u twillingate -f` |
| Restart | `systemctl restart twillingate` |
| Upgrade (systemd) | `curl -fsSL …/install.sh \| sudo bash`: restarts the running service and reports the old and new version |
| Upgrade (compose) | `docker compose pull && docker compose up -d`. Never `down -v`: the data lives in the named volume. Pin with `TWILLINGATE_VERSION=v1.0.0` in `.env`. |
| Upgrade from v0 | Follow [UPGRADES.md](https://github.com/dmtrkzntsv/twillingate/blob/main/deploy/UPGRADES.md) (not served over MCP) first |
| Apply migrations only | `twillingate migrate` |
| Database size | `du -h /var/lib/twillingate/twillingate.db` |
| Recent config changes | `sqlite3 …/twillingate.db "SELECT * FROM audit_log ORDER BY ts DESC LIMIT 20"` |

The daily pass runs at 03:00 UTC and once at every start, so downtime skips
no day. It archives the widget shares and draft forms past their date,
purges what was archived `RETENTION_ARCHIVED_DAYS` ago, prunes alert
evaluations older than 400 days, vacuums the database and records the sizes
`usage` reads. The visitor salt rotates at 00:00 UTC. With `LOG_FILE` set,
install `deploy/logrotate/twillingate` into `/etc/logrotate.d/`.

The ingest process keeps every event as files under `DATA_DIR`: a log per
project and day, written as events arrive, turned into a Parquet day file
after the day ends and into a month file once the month is final. The pass
also derives `sessions/`, `identities.parquet` and `aliases.parquet` in each
project's directory, and deletes a month file once its last day is
`RETENTION_DAYS` old. The scheduled pass does this file work after a random
delay of up to 30 minutes; the pass at start does not wait. Each run logs
`archive: pass` at `info` with what it did; a project whose step failed logs
`archive: maintenance` with the error, and the next pass retries it.

### Back up and restore

Back up two things, in this order:

1. **The database**, `/var/lib/twillingate/twillingate.db` (compose: in the
   `data` volume): projects, keys, rules, forms and their submissions,
   dashboards, alerts. Copy it with SQLite's online backup, as below; a
   plain `cp` of a live database can catch a half-written page and misses
   the committed writes still in its `-wal` file. For a
   continuous off-host copy instead, run litestream beside the collector:
   <https://github.com/dmtrkzntsv/twillingate/blob/main/docs/litestream.md>
   (not served over MCP).
2. **The event files**, `data/` beside it (or `DATA_DIR`), with any tool
   (`cp -a`, `rsync`, `restic`). Every event is there and nowhere else. The
   derived `sessions/`, `identities.parquet` and `aliases.parquet` may be
   left out: the next pass rebuilds them.

The daily pass renames, merges and deletes files in `data/`, so a copy taken
while it runs can miss a month: do not copy `data/` between 03:00 and 03:45
UTC or right after a start, or repeat the copy until it changes nothing.
Between passes only the logs change, and they only grow, so a copy taken
while the service runs is correct.

```bash
sudo -u twillingate sqlite3 /var/lib/twillingate/twillingate.db \
  ".backup '/var/lib/twillingate/backup.db'"
sqlite3 /var/lib/twillingate/backup.db 'PRAGMA quick_check;'         # expect: ok
sqlite3 /var/lib/twillingate/backup.db "SELECT COUNT(*) FROM projects;"   # expect: your project count
```

The image carries no `sqlite3`: under compose, `docker compose stop
twillingate`, copy `twillingate.db` out of the volume, and start it again.

To check the copy of `data/`, list each project's newest dated file, which
should be today's or yesterday's. The files are `0640`, so run it as the
service user:

```bash
sudo -u twillingate sh -c 'for d in /var/lib/twillingate/data/*/; do echo "$d $(ls "$d" | grep -E "^[0-9]{4}-[0-9]{2}(-[0-9]{2})?\." | sort | tail -1)"; done'
# compose: the image has no shell, so list them from a throwaway container
docker run --rm --volumes-from "$(docker compose ps -q twillingate)" alpine:3.20 sh -c 'for d in /var/lib/twillingate/data/*/; do echo "$d $(ls "$d" | grep -E "^[0-9]{4}-[0-9]{2}(-[0-9]{2})?\." | sort | tail -1)"; done'
```

To restore, on the old host or a fresh one after [installing](#install):
stop the service, put the database copy at
`/var/lib/twillingate/twillingate.db` and the event files at `data/`, both
owned by the service user, delete any `twillingate.db-wal` and
`twillingate.db-shm`, and start the service. Restore both from the same
backup, before the first start: the daily pass deletes the `data/` directory
of any project the database does not know. A database from an earlier v1
release migrates on start; one from v0 follows
[UPGRADES.md](https://github.com/dmtrkzntsv/twillingate/blob/main/deploy/UPGRADES.md).

Two things do not survive: the visitor salt (rotated daily anyway, so at
most a day of continuity) and whatever arrived after the copy was taken.
