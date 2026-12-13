# twillingate

What an AI agent, or a person, needs to set up a project, get a site or app
sending data, and answer questions from what comes back. The MCP endpoint
serves this file verbatim as `docs://twillingate`. Installing and operating
the server is in [deployment.md](deployment.md); building dashboards is in
[reporting.md](reporting.md).

---

## What twillingate is

One Go binary. It collects views (page views from websites, screen views from
apps and CLIs), product events, measures and form submissions, and answers
questions about them over an API (MCP or HTTP) and in dashboards at `/app/`.
Events are files under `DATA_DIR`; projects, keys, forms and dashboards are in
one SQLite file. IP addresses and User-Agent strings are never stored: the IP
becomes a country at ingest, the User-Agent is checked for crawlers, and both
are discarded. The SDK writes nothing to a visitor's device unless the tag
declares [consent](#consent-and-storage).

| Command | Does |
| --- | --- |
| `twillingate serve -ingest` | Ingestion: `POST /ingest/events`, `POST /ingest/forms/{name}`, the SDK at `/js/twillingate.js` and its Web Vitals add-on at `/js/twillingate-vitals.js`, `/healthz` |
| `twillingate serve -console` | The console: MCP at `/mcp`, REST at `/api/`, the login, the dashboards at `/app/`, shared widgets at `/share/` (public) |
| `twillingate serve` | Both, on one listener unless `CONSOLE_ADDR` says otherwise |
| `twillingate project`, `key`, `form`, `monitor` | Registry management, below |
| `twillingate migrate` | Applies schema migrations and exits |
| `twillingate keygen -console` | Prints a new console credential as a `CONSOLE_AUTH_DSN` line |
| `twillingate version` | Prints the version |

---

## Set up a project

Projects are managed through the CLI or, over the API (MCP or HTTP), through
these tools.

| Operation | CLI | MCP tool | Notes |
| --- | --- | --- | --- |
| Create a project | `twillingate project create` | `create_project` | The tool issues a first key unless `skip_key: true` and returns the new `project_id`; the CLI creates the project without a key |
| Change one | `twillingate project update` | `update_project` | `name` renames it; `allowed_origins` replaces the whole list, `[]` clears it |
| List them | `twillingate project list` | `list_projects` | In the order you set, a new project last |
| Reorder them | `twillingate project move` | `move_project` | `after` is the project to follow, archived ones included; `0` puts it first |
| Archive / restore | `twillingate project archive` / `restore` | `archive_project` / `restore_project` | Reversible until the purge, below |
| Delete | `twillingate project delete` | none | CLI only; permanent, with all the project's data |
| Issue an ingest key | `twillingate key issue` | `issue_ingest_key` | Returns the key and a paste-ready snippet |
| List keys | `twillingate key list` | `list_ingest_keys` | The tool returns each key with its install tag; the CLI lists the keys only |
| Disable / enable a key | `twillingate key disable` / `enable` | `disable_ingest_key` / `enable_ingest_key` | By `label` |
| Read a project's monitors | `twillingate monitor list` | `list_monitors` | See [Monitoring](#monitoring) |
| Change a monitor | `twillingate monitor set` | `update_monitor` | An omitted field keeps its value; returns what `list_monitors` does |
| Check one now | `twillingate monitor check` | `check_monitor` | The tool returns at once: poll `list_monitors`. The CLI waits for the result (up to 2×`MONITOR_TIMEOUT`+20 s) |
| Rename, merge or block an event | none | `rename_event`, `merge_event`, `block_event` | `family` is `product` or `measures`. See [Event and attribute rules](#event-and-attribute-rules) |
| List / remove event rules | none | `list_event_rules` / `remove_event_rule` | |
| Rename, merge or block an attribute | none | `rename_attribute`, `merge_attribute`, `block_attribute` | Custom keys only |
| Remove an attribute rule | none | `remove_attribute_rule` | `list_attributes` shows each rule on the keys it touches |
| Get paste-ready setup | none | `integration_guide` | `platform` is `web`, `spa`, `server` or `mobile`; returns the whole setup as markdown with the live key filled in. Reach for it before hand-assembling a snippet |

**Confirm the collector hostname before pasting.** Snippets use `INGEST_URL`,
but a collector can answer on several hostnames; ask which one this site uses
and change the snippet's `src`. The SDK posts to the origin it was loaded from.

**Archiving is reversible, but not forever.** The daily pass deletes an
archived project (with all its data), dashboard, widget, form, form submission
or alert (with its evaluations) once it has been archived longer than
`RETENTION_ARCHIVED_DAYS` (default 30; 0 keeps archived items forever).

```bash
twillingate project create -name "My App" -origin https://myapp.com
twillingate project list                                 # id  name
twillingate project update -id 1 -name "My App 2"
twillingate project update -id 1 -origin https://myapp.com -origin https://www.myapp.com   # replaces the whole list
twillingate project update -id 1 -clear-origins
twillingate project move -id 3 -after 1                  # 3 right after 1; -after 0: first
twillingate project archive -id 1                        # reversible: `project restore`
twillingate project delete -id 1 -force                  # permanent; without -force it only asks
twillingate key issue -project-id 1 -label web
twillingate key list -project-id 1
twillingate key disable -project-id 1 -label ios-2025
```

| Key | Meaning |
| --- | --- |
| `project_id` | Integer key assigned on create, never reissued after a delete. The `project_id` column on every stored row, the argument of every tool, route and CLI command, and the segment of every dashboard URL. Never transmitted by clients. |
| `name` | Display name. Required; free text, need not be unique. |
| `ingest_keys` | The project's `{key, label, disabled}` credentials; ingest needs one that is not disabled. |
| `allowed_origins` | Origins allowed to post for this project. `*` is a wildcard: `https://*.example.com` covers every subdomain, a bare `*` allows any origin. Add `tauri://localhost` or `app://.` for Electron/Tauri. |

### Ingest keys

The key identifies the project: no payload carries a project field. Keys are
**public by design**: they ship in binaries and page source, so their job is
revocation, not secrecy. To retire one, issue the replacement, ship clients,
watch the old label fall to zero in the per-minute `ingest summary` log line,
then disable it. Disabling is reversible, and a key is never deleted.

### Event and attribute rules

A project declares no attributes: every key its events carry is a column of
the [event files](#writing-sql-against-the-event-files) and breaks down, with
no cap. `list_attributes` lists the keys a project's events carried over a
range.

A project can rename a name (an event or an attribute key), merge it into
another, or block it. What differs between the two:

| | Events | Attributes |
| --- | --- | --- |
| Scope | names of the `product` and `measures` families (`family` says which); views and every `$` name are refused | custom keys on product and measures events; views keep theirs as sent. A `$` key, a key containing `"` and one longer than 64 characters are refused |
| A block drops | the event | the key only; the event is stored without it |
| Ingest warning on a block | one per dropped event | once per key per batch |
| An event carrying both `from` and `to` | not applicable | the target wins: `to`'s value is kept. Of several keys renamed to one target that arrive without it, the first in key order wins |
| Where rules are listed | `list_event_rules`: `action` is `rename` (left by a rename or a merge) or `block` | `list_attributes`: a blocked key is `blocked`, the keys renamed or merged into a key are its `aliases`; both are listed even with nothing in the range |

The rest holds for both:

- **Applied on read and at ingest.** The event files keep every event as it
  was sent, and every read of them (dashboards, `query`, the analytics tools)
  applies the project's rules at once, history included. Ingest applies them
  too, so an event sent after the rule is stored as the rule says, with no
  warning for a rename or merge. Nothing stored is rewritten.
- **One rule per name.** Blocking a renamed name replaces the rename, and
  renaming a blocked name replaces the block. Every rule operation is audited.
- **Rename** gives a name one not in use. It first looks for `to` in the
  project's whole history, read through the rules as they stand; if `to` has
  data the rename is refused (`conflict`): merge instead. A name only a rule
  fills counts: once `A` is renamed to `B`, renaming `C` to `B` is refused and
  merging `C` into `B` is not. If the files cannot be read, the rename fails
  with a server error and nothing is written. `from` needs no stored data.
- **Merge** does the same onto a name that may already have data, without
  looking in the files. Reads count both names under `to`, so unique users and
  groups over merged days are exact. `from` needs no data: that is how an
  alias is added for an app version not yet shipped.
- **Chains.** Renaming or merging `B` into `C` retargets every rule `A → B` to
  `A → C`, so a rule's target is never another rule's source. Renaming `B` to
  `A` while `A → B` exists deletes that rule first. Renaming or merging onto a
  name that is itself renamed to a third one is `conflict`: use that third
  name, or remove its rule first.
- **Never onto a blocked name** (`conflict`). Neither a rename nor a merge
  drops what it moves: to stop receiving something, block it.
- **Block.** Ingest answers `2xx` with a [warning](#responses-and-retry), so a
  client does not retry; blocking `B` also drops what is renamed to `B`. Reads
  leave the stored history out from the moment the block is written. Nothing
  is deleted: the files keep it until its month leaves `RETENTION_DAYS`.
  Events queued in the seconds before the block commits may still be stored.
- **Removing a rule** stops reads applying it. Events stored before a rename
  or merge read under their own name again; those ingest stored under the
  target while the rule held stay there. A removed block shows the stored
  history again; what was sent while it held was dropped and stays gone.
- **Widget SQL is not rewritten.** A widget or `query` that names the old
  event or key (`attr_old`) finds nothing from the rename on; edit it.
- **Refusals.** `invalid`: a name out of scope, an empty one, a rename or
  merge onto itself. `not_found`: an unknown project, or removing a rule that
  does not exist. `conflict`: as above.

### Monitoring

A project can have an availability monitor on each of its sites: the server
fetches the origin and records whether it answered. The results land in the
event files beside the site's own events, so a drop in conversions can be
lined up with an outage in the same [structured queries](#structured-queries)
and dashboards.

**Schedule.** `MONITOR_INTERVAL` (default 120 seconds;
[deployment.md](deployment.md#configure-the-collector)) is the time between a
project's availability checks: **one per interval, however many monitors it
has**. Its enabled monitors take turns in origin order, so five of them are
each checked every 10 minutes at the default; `list_monitors` answers each
one's real frequency as `check_every_seconds`. A monitor whose check is still
running skips its turn. `MONITOR_DISABLED=true` stops all of it: nothing runs
and no row is written, monitors can still be edited, and `check_monitor` is
refused.

**Which origins.** An origin has a monitor when it is one of the project's
`allowed_origins`, an exact `http://` or `https://` one: no wildcard, no bare
`*`, no `tauri://` or `app://`. A non-default port is allowed as listed.
Anything but an origin (`https://myapp.com/status`) is refused: a page other
than the root is the monitor's `path`. `list_monitors` reads every eligible
origin, one with no settings as off. Removing an origin from `allowed_origins`
removes its monitor.

| Setting | Meaning | Clear with |
| --- | --- | --- |
| `enabled` | Whether the origin is checked | `false` |
| `path` | The page the check requests instead of the root, such as `/healthz` or `/api/status?deep=1`. Starts with a single `/`, may carry a query, no `#`, backslash, space or control character, at most 500 characters. The certificate and domain readings are the origin's, whatever the `path` | `""` or `/` |
| `contains` | Text the final page must contain: case-sensitive, at most 200 characters, searched in the first 1 MB of the body | `""` |
| `redirect_to` | Another of the project's monitor origins the check must end up at, such as `https://example.com` on the monitor of `https://www.example.com`. The site is up only when its redirects end at that origin and it answers there. If that origin leaves `allowed_origins` and no other entry covers it, the checks fail with `redirect` | `""` |

```bash
twillingate monitor list -project-id 1
twillingate monitor set -project-id 1 -origin https://www.myapp.com -enable -redirect-to https://myapp.com
twillingate monitor set -project-id 1 -origin https://api.myapp.com -enable -path /healthz -contains '"status":"ok"'
twillingate monitor set -project-id 1 -origin https://myapp.com -disable
twillingate monitor check -project-id 1 -origin https://myapp.com
```

**What is checked.** One `GET` of the origin's root, or of its `path`, with a
limit of `MONITOR_TIMEOUT` seconds (default 5) and no retries; each check is
one row. The site is up when the final status is 2xx and, with `contains`, the
text is on the page, and, with `redirect_to`, the final answer came from that
origin. The request sends no cookies and its User-Agent starts with
`twillingate-monitor/`.

- **Redirects** are followed, but every hop must match the project's
  `allowed_origins` (wildcard patterns count; a bare `*` does not). A redirect
  anywhere else is not followed and fails with `reason` `redirect`, the target
  in `error`: a project listing only `https://example.com` whose site
  redirects to `https://www.example.com` reads as down until it adds the `www`
  origin. Up to 5 hops are followed; a 6th fails with `redirect`
  (`too many redirects`).
- **Private addresses** are refused on every install: an origin or redirect
  hop that resolves to a loopback, private, link-local, CGNAT, multicast, 6to4
  or unspecified address fails with `blocked`. A site reachable only on a LAN
  cannot be monitored.
- **An `http://` origin** has no certificate check: its daily `cert` row has
  no value. Its domain check still runs.

**The `checks` table.** Every check is a row of the `checks` family in the
project's event files, read through the `checks` table in structured queries
(`table: "checks"`) and in SQL alike. They are left out of `events` and of
every traffic count; `usage` reports them apart, as `checks`.

| Row | Written | `value` | Attributes |
| --- | --- | --- | --- |
| `uptime` | every check | response time in milliseconds, to the end of the body or to the failure | `origin`; `up` (`1` or `0`); `status`, the final HTTP status, absent without a response; `reason` and `error` when down; `redirects`, the redirect hops followed (`"0"` when none; on a failed check, the count reached) |
| `cert` | once a day per origin and when the monitor is enabled | whole days left, absent on an `http://` origin | `origin`; `expires` (`YYYY-MM-DD`), `issuer`, `valid` (`1` or `0`), `error`, why it did not verify; only `origin` on an `http://` origin |
| `domain` | once a day per main domain of the project (the registrable domain: `shop.example.com` and `example.com` share one lookup and one date) | calendar days (UTC) until the registration expires, 0 on the day itself, absent when unknown | `domain`; `expires` (`YYYY-MM-DD`) |

The domain's expiry is read over RDAP. A top-level domain with no RDAP
service, an answer without an expiration and a host under a private suffix
(`x.github.io`) read as unknown, which is not a failure. A lookup that fails,
or a certificate that could not be read at all (the site unreachable, the
handshake failed), keeps the last reading, writes no row and is tried again an
hour later; `cert.error` in `list_monitors` says why meanwhile. A certificate
that was read but does not verify is a reading, with `valid` `0`.

**Checking now.** `check_monitor` asks for one check of an origin's three
readings (availability, certificate, main domain) outside the schedule. The
call returns before the check ran: poll `list_monitors` until that monitor's
`check.finished_at` is not empty and at or past `check.requested_at`, then
read the result in `last`. If `last.checked_at` is still before
`check.requested_at`, the check did not run (the server was down for 2
minutes, stopped mid-check, or the monitor was turned off). A request is
refused when the monitor is off, when one is pending on it, and within 60
seconds of its last one. `twillingate monitor check` needs the server up; it
waits up to twice `MONITOR_TIMEOUT` plus 20 seconds and prints `last`, and
exits 1 if the check did not finish or did not run.

`reason` is a closed vocabulary, on every failed `uptime` row. A network
`error` is short fixed text: `no such host`, `DNS lookup failed`,
`connection refused`, `connection failed`, `TLS handshake failed`,
`no complete answer in time`.

| `reason` | When |
| --- | --- |
| `dns` | the name does not resolve |
| `connect` | connection refused or unreachable |
| `timeout` | no complete answer within the limit |
| `tls` | certificate invalid, expired, or for another name |
| `http_4xx` | final status 400 to 499 |
| `http_5xx` | final status 500 to 599, and any other non-2xx |
| `redirect` | a redirect off the project's origins, more than 5 hops, or, with `redirect_to`, an answer from any other origin |
| `content` | the `contains` text is missing |
| `blocked` | resolves to a private address |

---

## Instrument a website

The collector serves its own SDK at `/js/twillingate.js`. The served file
carries the collector's origin, so nothing but the key is configured. Load it
as a tag or inject the same tag from code; bundling the module is not
supported.

### Snippet mode

```html
<script defer src="https://twillingate.example.com/js/twillingate.js"
        data-key="ak_9f3c…"></script>
```

`twillingate key issue`, `issue_ingest_key` and `list_ingest_keys` answer this
snippet ready to paste, with `src` on `INGEST_URL`.

| Attribute | `init()` option | Meaning |
| --- | --- | --- |
| `data-key` | `key` | The project's ingest key. Required to auto-init; without it the tag loads dormant for `init()` from code. |
| `data-identity` | `identity` | `anonymous` (default) or `identified`. Decides what the instance **sends**: anonymous never sends `$user_id` or `$user_name`, and `identify()` is inert; with [consent](#consent-and-storage) it keeps a visitor id and sends it as `$install_id` (pseudonymous). identified sends the user and a declared install id and, with consent, persists the visitor id, user and group. |
| `data-auto="off"` | `autoPageviews` | Disable automatic pageviews; drive them with `twillingate.page()`. Default on. |
| `data-mask-url` | `maskUrl` | Rewrite the URL before it is sent. See [Masking](#masking-urls). |
| `data-routing` | `routing` | `history` (default) or `hash`. See [Routing](#routing). |
| `data-kind` | `kind` | What this client is: `web` (default), `app`, `cli`, or any short lower-case token. Anything but `web` switches automatic tracking from `$page_view` to `$screen_view` (the route path becomes the screen) and exempts the client from the server's crawler filter. |
| `data-consent` | `consent` | May this instance keep anything on the device. `false` (default): nothing is read from or written to storage. `true`, or the name of a global variable or function a consent manager maintains, unlocks it. See [Consent and storage](#consent-and-storage). |
| `data-vitals` | `vitals` | Sample rate for [Web Vitals](#web-vitals), in `[0.0001, 1]`. Absent (or anything outside the range) = off. |
| `data-instance` | `create(name)` | Register this tag's instance as `twillingate.get(name)` instead of as the default instance. See [Two projects on one page](#two-projects-on-one-page). |

`flushInterval`, `platform`, `appVersion`, `appLocale`, `autoAttributes`,
`storage`, `taggedEvents`, `optOut` and `debug` are code-only options, and
identity is set from code (`identify`, `group`, `installId`), never in markup.
Views are automatic, including on `history.pushState` and `popstate`. Include
each tag once: a duplicate with the same `data-key` or with none is ignored
with a warning, one with a different key replaces the default instance, also
with a warning, and a second project uses `data-instance`. The collector also
serves `/js/plausible-shim.js`, which fires events from Plausible's
`plausible-event-*` classes; see [docs/plausible/](plausible/).

### From code

Loaded without `data-key` the file stays dormant until `init()`; a script
injected from code behaves the same, and setting `s.dataset.key` before
appending it makes it auto-init as a pasted tag would.

```js
twillingate.init({
  key: "ak_9f3c…",             // required; the collector's origin is in the file
  identity: "anonymous",       // or "identified": decides what is sent
  consent: false,              // default; true, or a global's name, unlocks storage
  storage: "localStorage",     // default; sessionStorage, memory, cookie, or a driver
  autoPageviews: true,         // default; false for programmatic page() calls
  taggedEvents: true,          // default; false to ignore data-twillingate-event markup
  maskUrl: "uuid",             // built-ins, a RegExp, or a function
  routing: "history",          // or "hash"
  kind: "app",                 // → $kind ("app" for Electron/Tauri, "cli", …)
  platform: "electron",        // → $platform; defaults to "web" only for kind "web"
  appVersion: "2.4.1",         // → $app_version
  appLocale: "de",             // → $app_locale; never detected
  autoAttributes: true,        // default; false sends only what you set (see Precedence)
  flushInterval: 10000,        // milliseconds
  vitals: 0.2,                 // Web Vitals sample rate in [0.0001, 1]; absent = off
  optOut: () => location.hostname === "localhost",   // OR-ed with twillingate_ignore
  debug: false,                // OR-ed with the twillingate_debug flag
});
```

`init()` returns the instance; a second `init()` on a live one warns and is
ignored. **Every call is legal before `init()`**: `onPage`, `onEvent`, `attrs`,
`identify`, `group`, `installId`, `consent`, `optOut` and `debug` apply at once,
while `page`, `screen`, `track` and `flush` are held in order (capped at 500,
oldest dropped) and run right after `init()`, entry pageview first. Identity set
before `init()` stands; stored values load only for what was not set.

### Runtime API

| Call | Meaning |
| --- | --- |
| `init(opts)` | Start the instance with the options above. Returns the instance. |
| `page(arg?, attrs?)` | `$page_view`. No argument records the current page; a string records that path (campaign parameters are read from its query); an object is extra attributes for the current page. On a non-web kind it sends `$screen_view`. |
| `onPage(fn)` | A pageview listener, automatic pageviews included. See [Listeners](#listeners). |
| `onEvent(fn)` | Runs for every event, after `onPage` has finished with a pageview. Receives `{ name, attributes }`; return attributes to merge, `false` to drop the event, anything else to observe. A listener that throws drops the event with a warning. |
| `screen(name, attrs?)` | An explicit `$screen_view`, on any kind. |
| `track(name, attrs?)` | A product event. Don't `$`-prefix your own names. A view name (`$page_view`, `$screen_view`) sends nothing: views go through `page()` and `screen()`. |
| `measure(name, value, measure, attrs?)` | Records a [measure](#measures): `value` is a number from 0 to 1e15, `measure` is `"time"` (ms), `"size"` (bytes) or `"number"`; an invalid call is dropped (logged with `debug`). |
| `attrs(obj)` | Default attributes under every event. Successive calls merge; `attrs(null)` clears. |
| `identify(user, name?)` | Sets `$user_id` and the optional `$user_name`. Inert on an anonymous instance, with one warning; persisted on an identified instance with consent. Events already sent stay unattributed. |
| `group(id, name?)` | Sets `$group_id` and the optional `$group_name` in every mode; persisted with consent on an identified instance. |
| `installId(id?)` | The stable per-install id an app supplies as `$install_id`. With no argument returns what would be sent: the declared id (identified only), else the visitor id kept with consent, else `null`. Setting one is inert on an anonymous instance. |
| `reset()` | **Required on logout.** Clears user, group, names, the visitor id and the retry queue. |
| `flush()` | Force-send the queue. |
| `consent(granted?)` | `true` / `false` pins storage consent over whatever was declared, `null` hands control back, no argument reads it. |
| `optOut(flag?)` | `true` writes `twillingate_ignore`, `false` clears it, no argument reads. Returns the effective state, the `optOut` callback included. |
| `debug(flag?)` | `true` writes `twillingate_debug`, `false` clears it, no argument reads. Returns the effective state. |
| `submitForm(name, fields)` | Send a submission to the project's form `name`. `fields` is a flat object, a `FormData` or a `<form>`; in an object, `$`-prefixed keys and values that are not a string, number or boolean are skipped. Resolves to `{ id }`; rejects on a `4xx`, once the retries run out, or for a name outside `^[a-z0-9_-]{1,64}$`. It neither navigates nor sets the hash. See [Tagged forms](#tagged-forms). |
| `twillingate.create(name, opts?)` | A second instance; with options it also initialises it. See [Two projects on one page](#two-projects-on-one-page). |
| `twillingate.get(name?)` | Look an instance up from anywhere; no name is the default instance. |
| `util.maskIds(value, opts?)` | Mask ids in a path or URL: UUIDs and ULIDs by default, `{ numeric, hex }` opt-in. See [Masking](#masking-urls). |
| `util.withQuery(path, url, keys)` | Append allowlisted query parameters, sorted. See [Routing](#routing). |
| `detectOS()`, `detectBrowser()`, `detectDevice()` | Read the environment this client would report. See [Detection](#detection). |

**Precedence**: SDK-derived values (`$host`, `$path`, `$referrer` and campaign
parameters on views; the page's `$host` and `$path`, or `$screen` on a non-web
kind, on product events), then `attrs()` defaults, then the call's attributes,
then listener returns in registration order. Later layers win. A `null` drops
the key wherever it came from, and a `null` on a `$` prefix drops the family:
`twillingate.attrs({ $host: "selfhosted_ab12", $referrer: null, $utm: null })`
sends that host, no referrer and none of `$utm_source`, `$utm_medium`,
`$utm_campaign`. A later layer's explicit value still beats an earlier `null`.
`autoAttributes: false` sends none of the derived values except what a view
needs to exist (`$host` and `$path`, or `$screen`), plus `$kind`, `$platform`
for the web kind, `$consent` and identity. A product event carries the
location of the last view this instance sent, after `maskUrl` and any
listener's rewrite, so a recipe that redacts a pageview's path redacts product
events the same way. Before the first view is sent it carries the masked
current URL, or no location at all when an `onPage` listener is registered; a
dropped view supplies none.

### Two projects on one page

`window.twillingate` is the default instance and a factory. `create(name,
opts?)` builds a second instance, prefixes its storage keys with the name
(`et_visitor`, `et_user`, `et_queue`, …), registers it and, with options,
initialises it. A name already registered returns the existing instance,
warning if options are passed; names must match `^[a-z][a-z0-9_]{0,15}$` and no
`window.<name>` is created. `twillingate_ignore` and `twillingate_debug` stay
global and unprefixed.

```js
const et = twillingate.create("et");        // dormant until init()
et.identify(userHash); et.group(workspaceId);
et.init({ key: "ak_app…", identity: "identified", autoPageviews: false });
twillingate.get("et").track("export");
```

A tag can do the same:

```html
<script defer src="https://twillingate.example.com/js/twillingate.js"
        data-key="ak_web…"></script>
<script defer src="https://twillingate.example.com/js/twillingate.js"
        data-key="ak_app…" data-instance="et" data-auto="off"></script>
```

### Consent and storage

`consent` answers one question: may this instance keep anything on the device.
Default `false`: records live in memory, nothing is read or written except the
`twillingate_ignore` and `twillingate_debug` flags, and anything an earlier
session stored under this instance's keys is deleted. With consent any
instance persists a visitor id in `twillingate_visitor` (or
`<instance>_visitor`) and sends it as `$install_id`, so a returning visitor's
visits connect (and a form submission finds its source across days), and
keeps its [retry queue](#transport); an `identified` instance also persists
the user and group. An `anonymous` instance with consent is pseudonymous: it
never sends a user, and its visitor id names no one.

| `data-consent` / `consent` | Meaning |
| --- | --- |
| absent, `""`, `false`, `"false"` | no consent, the default |
| `true`, `"true"` | consent given |
| a function, or a string naming one on `window` | called whenever consent is consulted; the return value is coerced to a boolean |
| a string naming a non-function global | read whenever consent is consulted, so a variable the consent manager flips is picked up live |

A name resolving to nothing, or a function that throws, fails closed with a
console warning. Consent is consulted at every storage decision, never cached:
flipping to true writes the waiting memory queue to storage and starts
persisting identity, flipping to false deletes every key the instance owns.

Every batch carries `$consent` (`1` or `0`, the answer in force when it was
sent) in both identity modes, so the `consent` breakdown (`given`, `none`,
`unknown`) shows how many visitors consented; `none` also catches a view sent
before the visitor answered, so read it as a trend, not an acceptance rate.

**Where keys live** is the `storage` option:

| `storage` | Meaning |
| --- | --- |
| `"localStorage"` (default) | the browser's localStorage |
| `"sessionStorage"` | identity and queue live for the tab |
| `"memory"` | nothing on the device; equivalent to no consent |
| `"cookie"` | one host-only cookie per identity key, `SameSite=Lax`, one year, `Secure` on https; the retry queue stays in memory |
| `{ get(key), set(key, value), remove(key) }` | a custom driver; a driver that throws counts as unavailable |

```js
const cookies = {   // a cookie on a shared parent domain is a custom driver
  get: (k) => document.cookie.match(new RegExp("(?:^|; )" + k + "=([^;]*)"))?.[1] ?? null,
  set: (k, v) => { document.cookie = `${k}=${v}; domain=.example.com; path=/; max-age=31536000; SameSite=Lax; Secure`; },
  remove: (k) => { document.cookie = `${k}=; domain=.example.com; path=/; max-age=0`; },
};
twillingate.init({ key: "ak_…", identity: "identified", consent: true, storage: cookies });
```

The SDK does not decide where analytics runs: `localhost`, `file://` and
automated browsers are tracked like anything else. Keep development traffic
out with the `optOut` option, and opt a device out with
`twillingate.optOut(true)` or `localStorage.twillingate_ignore = "true"`.

### Detection

```js
twillingate.detectOS();       // { os: "ipados", osVersion: "17.2", osName: "iPadOS 17.2" }
twillingate.detectBrowser();  // { browser: "brave", browserVersion: "126" }
twillingate.detectDevice();   // { device: "tablet" }
```

The SDK detects these on the client and sends them on every batch: `$os`,
`$browser` and `$device` always, `$os_version`, `$os_name` and
`$browser_version` when determinable. Detection is the only source, with no
override. Each function takes an optional `ClientSignals` object and then
consults only what it contains. `other` means a User-Agent naming nothing on
the [list](#declaring-the-environment), `unknown` means no User-Agent at all.
`$platform` is never detected: it is the option, or `web` while `kind` is
`web`, or absent.

### Masking URLs

A pageview carries its location **already split** into `$host` and `$path`,
stored verbatim. `data-mask-url` receives `location.href`, returns a URL string,
and the SDK splits that; it resolves inside `init()` **before the first
pageview**, so the entry page is covered. Three value forms:

| Form | Detection | Behaviour |
| --- | --- | --- |
| Built-ins | every comma-separated token is `uuid`, `numeric` or `hex` | `util.maskIds(href, opts)` |
| Regexp | value starts with `/` | parsed as `/pattern/flags`; matches replaced with `[id]` |
| Function | anything else | `window[value]`, called with the href |

```html
<script>
  function maskPath(href) { return href.replace(/\/orders\/[A-Z]{2}\d+/, "/orders/[ref]"); }
</script>
<script defer … data-mask-url="maskPath"></script>
```

`init({ maskUrl })` also accepts a `RegExp` or a function directly. **Campaign
parameters are read from the original href before the mask runs.** **Masking
fails closed, loudly:** a missing named function, an unparseable regexp, or a
mask that throws or returns a non-string drops pageviews with one
`console.warn`. `maskIds` works segment by segment on the path and hash, never
the host; `numeric` is opt-in because `/2024/annual-report` is a real path,
and `hex` covers blobs of 24 or more characters.

#### Listeners

```js
twillingate.onPage(({ path }) => ({ $path: path.replace(/^\/account\/[^/]+/, "/account/[id]") }));
twillingate.onPage(({ path }) => ({ $path: path.replace(/\/orders\/\d+/, "/orders/[id]") }));
// /account/88/orders/12 → /account/[id]/orders/[id]
```

- A listener receives `{url, host, path, referrer, attributes}` and returns
  attributes to merge or `false` to cancel. **Values thread through the chain**:
  each listener receives the previous one's `host` and `path`.
- `url` is the **post-mask** URL, not `location.href`.
- `false` cancels and later listeners do not run; a listener that throws, or
  produces no `$path`, drops the pageview with a warning.
- The entry pageview is emitted **synchronously** during `init()`, so a listener
  registered before `init()` covers it and one registered after cannot, with a
  warning. In snippet mode with a key `init()` runs when the tag executes: use
  `data-mask-url` to cover the entry page.

### Tagged elements

```html
<button data-twillingate-event="signup">Start free trial</button>
<form data-twillingate-event="newsletter">…</form>
```

The event fires on click (main or middle button) or, for a `<form>`, on submit.
The nearest tagged ancestor of the click target wins; `path` is added as an
attribute and nothing else is read off the element. The listeners run in the
capture phase, so a handler that stops propagation cannot eat the event. Every
instance with `taggedEvents` on (the default) tracks it.

### Tagged forms

```html
<form data-twillingate-form="contact">
  <input name="email"> <textarea name="message"></textarea>
</form>
<p id="twillingate-form-success-contact">Thanks, we'll be in touch.</p>
<p id="twillingate-form-error-contact">That did not go through; please try again.</p>
<style>[id^="twillingate-form-"]:not(:target){display:none}</style>
```

A `<form>` carrying `data-twillingate-form="{name}"` is sent to the project's
form `{name}` (`^[a-z0-9_-]{1,64}$`; see [Form submissions](#form-submissions))
instead of being submitted. The first ready instance posts the form's fields
as JSON; with no ready instance the browser submits the form itself, to its
`action` if it has one. With several instances on a page only the first one
registered sends it. A form carrying both attributes is a form submission
only, and a tagged form tracks no event of its own (the server's
`$form_submit` is the conversion once the form is approved).
`taggedEvents: false` does not turn it off.

The SDK reads the form as the browser would: a `File` entry and every name
starting with `$` are left out, and a repeated name is joined with `", "`. The
body carries a fresh `id`, the page's `$host` and `$path` (as `maskUrl` and
routing have them for events), `$user_id` on an identified instance, and
`$install_id` whenever the instance sends one. An opted-out visitor still
sends the submission, which they asked for, without those two ids.

While the request is in flight the form has `aria-busy="true"` and a second
submit is ignored. A network error or a `5xx` is retried at 1, 5 and 25
seconds with the same `id`, which the collector stores once; a `4xx` (a closed
or archived form, a draft past its window, a refused origin or key, ingest
disabled) is an error at once. **A submission is never written to the storage
driver**, whatever the consent: a visitor who closes the page before delivery
loses it.

On the outcome:

- A `$redirect` field (a hidden input with an `http(s)` URL; it is read for
  this and never sent) sends the visitor there, with the fragment
  `#twillingate-form-success-{name}` or `#twillingate-form-error-{name}`
  replacing the URL's own. A `$redirect` that is not `http(s)` is ignored.
- Without one the visitor stays: on success the form is reset, and in both
  cases `location.hash` is set to the same fragment. One `:target` element per
  outcome, as above, is the thank-you note, shared with the no-JavaScript path
  of [Form submissions](#form-submissions).
- Either way a `twillingate:form` `CustomEvent` is dispatched on the form
  (it bubbles), with `detail: { name, status, id }`: `status` is `"success"` or
  `"error"`, `id` the submission's id (empty when the name was invalid and
  nothing was sent).

```js
document.addEventListener("twillingate:form", (e) => {
  if (e.detail.status === "success") console.log("sent", e.detail.name, e.detail.id);
});
```

### Routing

```
https://shop.example.com/app/?utm_source=news#/account/3f8a…/edit?tab=billing
  → { $host: "shop.example.com", $path: "/app/#/account/[id]/edit", $utm_source: "news" }
```

`data-routing="hash"` is for routes living in `location.hash`: `$path` becomes
`pathname + hash` with the query stripped from both, `hashchange` emits a
pageview (hash mode only), dedup keys on `pathname + search + hash`, and
`util.maskIds` masks hash segments too. In history mode `pushState` is hooked
and the dedup key includes `location.search`, so query-only navigations fire
distinct pageviews. `$path` carries no query string by default; appending one is
an explicit opt-in, and only for low-cardinality parameters:

```js
twillingate.onPage(({ url, path }) => ({
  $path: twillingate.util.withQuery(path, url, ["tab", "view"]),
}));   // → /settings?tab=billing
```

### Web Vitals

Off unless asked for: `data-vitals="0.2"` on the tag, or `vitals: 0.2` in
`init()`, turns them on for that instance (web kind only). A page load that
has them on sends each Core Web Vital as a [measure](#measures): `$lcp`,
`$inp`, `$fcp` and `$ttfb` in milliseconds (`time`), `$cls` as a `number`.
Every one carries `$sample_rate` (the configured rate, `1` included) and,
unless `autoAttributes` is false, the `$host` and `$path` of the page load it
measures, masking applied; a single-page app's later route changes do not
move them. The `attrs()` defaults apply; identity, consent, `optOut` and
`debug` work as for any other event.

Sampling is decided once per page load: one random draw against the rate,
after which the page sends every vital it produces, or none. Each vital is
sent once per page load, with the first value reported for it (FCP and TTFB
as soon as they are known, the others when the page is first hidden);
a page restored from the back/forward cache reports its vitals again.
`data-vitals="1"` adds up to five rows to every page view, so a busy site
should sample (`0.1` to `0.2` is plenty for stable percentiles). Vitals from a
crawler User-Agent (Lighthouse, headless Chrome) are dropped, as its views
are.

### Transport

Events queue for up to 10 s and flush as one batch: on the timer, once 20
events accumulate, on `flush()`, and on page unload (`sendBeacon`). Every
event carries a UUID, a client timestamp and its `family`: `views` for
`page()`/`screen()`, `product` for `track()` and tagged elements, `measures`
for `measure()`. The environment (`$os`, `$browser`, display size, …) goes
once per batch. A batch that fails (network down, `5xx`) is kept for retry, in
memory or, with [consent](#consent-and-storage), in a stored queue of at most
50 batches (`twillingate_queue` or `<instance>_queue`), and replays on
`online`, once more on unload, and from storage on the next load. Replays
dedupe server-side by event id; a `4xx` drops the batch. A batch `sendBeacon`
accepted stays stored, since an accepted beacon can still be lost, and
replays only while its oldest event is under 20 hours old, inside the
server's [late window](#timestamps-and-idempotency).

### Debugging

```
[twillingate] $page_view { $host: "shop.example.com", $path: "/account/[id]" }
[twillingate] sent 1 event(s) → 202
[twillingate:et] budget_created { currency: "EUR" }
```

`localStorage.twillingate_debug = "true"` in the console, `debug(true)`, or the
`debug` option logs every event and every send of every instance, prefixed with
the instance name, without changing what is sent.

## Collect form submissions

A form on a site posts its fields to the collector, which keeps them as a
submission and, once the form is approved, counts each one as a conversion.
The endpoint, its body styles, checks and redirect are in
[Form submissions](#form-submissions); this section is what happens to a form
afterwards. **Submissions hold personal data** (what visitors typed): SQL,
`query` and widgets never read them, only the tools below do.

1. **Point the form at the collector.** A plain HTML form posts to
   `https://t.example.com/ingest/forms/{name}?key=ak_…`, the SDK sends a
   [tagged form](#tagged-forms), a backend posts JSON. The page picks the
   name (`^[a-z0-9_-]{1,64}$`); the first submission creates the form.
2. **It starts as a draft.** A draft keeps every field it is sent and accepts
   submissions for `RETENTION_FORMS_DRAFT_DAYS` (default 7), after which the
   daily pass archives it. Its submissions **never count as conversions**,
   not even once the form is approved. Or skip the draft: `create_form` makes
   the form before anything is sent to it, already approved.
3. **Approve it** with the fields to keep (`approve_form`). From then on a
   field outside `expected_fields` is dropped on arrival, and every
   submission writes a `$form_submit` product event about a minute after it
   arrives, with the attribute `form` (the form's name) and what is known of
   the visitor (page, referrer and UTMs, session, environment): count
   conversions with `product_events`, and break them down by `form`,
   `$utm_source`, `$path` and the rest with `product_attributes`.
4. **Settle it** with `update_form`: `purpose`, `return_url`, `closes_at`
   (approving never reopens a closed form), `expected_fields`,
   `notify_submissions`. A field the page starts sending later joins `fields`
   but is dropped until it is in `expected_fields`.
5. **Read the submissions** with `list_submissions`, one in full with
   `get_submission`, or as CSV from the export route.
6. **Set submissions aside** with `archive_submissions`; nothing deletes a
   submission at once (see Archiving below).
7. **Erase a person** on request: `find_submissions` with their email (or any
   text a field holds) lists what every form has of them, archived ones
   included, and `archive_submissions` with the same `search` archives
   exactly that; the daily pass purges it `RETENTION_ARCHIVED_DAYS` later.

A person works with forms in the console at
`/app/projects/{project_id}/forms`.

| Operation | CLI | MCP tool | Notes |
| --- | --- | --- | --- |
| List forms | `twillingate form list` | `list_forms` | In the project's order. `action_base` is `INGEST_URL` + `/ingest/forms` (empty without `INGEST_URL`): a plain form's action is `<action_base>/{name}?key=…`. `seen_at` is how far the console has read; reading over MCP never moves it |
| Create one up front | — | `create_form` | Created approved, with `notify_submissions` on, last in the order; a name the project already has, archived forms included, is a `conflict` |
| Approve a draft | `twillingate form approve` | `approve_form` | Turns `notify_submissions` on; an approved form is a `conflict` |
| Change one | `twillingate form update` | `update_form` | Omitted fields are kept; `closes_at: null` reopens; `expected_fields` only on an approved form, never empty; `add_fields` records a field before anything sends it |
| Archive / restore | `twillingate form archive` / `restore` | `archive_form` / `restore_form` | Archiving refuses submissions and hides the form and its submissions from every list, table and export (a search still finds them); a restored draft gets another `RETENTION_FORMS_DRAFT_DAYS` |
| Reorder | — | `move_form` | Puts a live form right after the live form `after` (`""` first); an archived form keeps its place, and a restore brings it back there |
| Read a form's table | `twillingate form export` (CSV) | `list_submissions` | See The table |
| Read one submission | — | `get_submission` | Archived or not; `attribution` is `{}` until the lookup has run (about a minute) and when the visit was direct |
| Find a person | — | `find_submissions` | Every form, every view, archived forms included; `archived` is true when the submission or its form is archived |
| Archive submissions | `twillingate form erase` | `archive_submissions` | Exactly one selector (see Archiving) |
| Restore submissions | — | `restore_submissions` | The same selectors |
| Mark as spam | — | `mark_spam` | The same selectors (see Views and spam) |
| Mark as not spam | — | `mark_not_spam` | The same selectors |

The CLI works on the database directly; every subcommand names a project by
`-project-id <id>`, and all but `list` and `erase` a form by `-name`:

- `form list [-archived]`: one tab-separated line per form (name, status,
  submissions, `closes_at` or `-`, fields).
- `form approve -fields a,b`.
- `form update`: `-purpose`, `-return-url` (empty clears it), `-closes-at`
  (an RFC 3339 time, `now`, or `never` to reopen), `-notify true|false`, and
  on an approved form `-fields`; a flag left out keeps the value.
- `form export [-archived]`: the form's whole table as CSV on standard output.
- `form erase`: `-id` (repeatable) or `-search` (across the project's
  forms), never both; archives as `archive_submissions` does and prints only
  a count.

**The table.** `list_submissions` answers one form's submissions with the
columns `Received`, then one per field (an approved form's expected fields in
their order, a draft's every field); the archived view adds an `Archived`
column after `Received`. A field named `Received`, `Archived` (in the
archived view) or `id`, ignoring case, is shown as `<name> (field)`, and
filters and sorts under that name. `ids` holds each row's submission id, in
row order; it is not a column. The table takes `widget_data`'s arguments for
a remote table ([Filtering and paging a table](reporting.md#filtering-and-paging-a-table)):
`filters` (`[{"column":"Received","op":">","value":"2026-10-01"}]`), `sort`
(`email:asc`; newest first without one), `distinct` (then `columns` is
`value` and `rows`, and there are no `ids`), `offset` and `limit`. It lists every
submission whatever the date; filter `Received` to narrow it. The CSV export
(`GET /api/projects/{project_id}/forms/{name}/submissions.csv`) takes the
same `view`, `filters` and `sort` and writes every matching row. A CSV cell
that starts with `=`, `+`, `-`, `@`, a tab or a carriage return is prefixed
with `'`, so a spreadsheet shows what a visitor typed as text.

**Archiving.** `archive_submissions` sets submissions aside, and the daily
pass purges them `RETENTION_ARCHIVED_DAYS` (default 30; 0 never purges) after
archiving (a submission whose `$form_submit` event has not reached the event
files yet waits for a later pass); `restore_submissions` brings them back
until then. An archived
submission leaves its form's table, counts and export, and still reads with
`get_submission`, the archived view and `find_submissions`. The selectors,
exactly one per call:

- `ids`: those submissions (ids that match nothing or are already archived
  are skipped).
- `form` with `filters` (at least one): every row that form's table shows
  with those filters, in the view `view` names. To set a whole form aside,
  archive the form.
- `search`: what `find_submissions` finds, at least 2 characters after
  trimming. It matches a field's value anywhere in it, case-insensitively for ASCII letters only (`É` and `é`
  differ), and reaches archived submissions and archived forms, so an
  erasure leaves no copy once the purge has run.

An archived or purged submission's `$form_submit` event stays in the event
files: it holds the form's name, the actor and the attribution, never a
field. The audit log records the selector's kind and the count, never the
search text, the filter values or the submissions' contents. An archived
form's submissions are purged with it; deleting the project deletes its forms
and submissions.

**Views and spam.** A submission is in exactly one view, and the latest
action wins: `inbox` (not spam, not archived), `archived` or `spam`.
`list_submissions` and the CSV export read one with `view`; `archived: true`
is an alias of `view: "archived"`, and the two disagreeing is a 400.
`mark_spam` moves submissions to the spam view from the inbox or the archive;
`mark_not_spam` brings them back to the inbox, releasing the notification and
the `$form_submit` event a held submission still owed. For `form` with
`filters`, `view` names the table the filters apply to:

| Tool | Default `view` |
| --- | --- |
| `archive_submissions`, `mark_spam` | `inbox` |
| `restore_submissions` | `archived` |
| `mark_not_spam` | `spam` |

`ids` ignore `view`, and `search` matches every view. Spam is purged
`RETENTION_SPAM_DAYS` (default 30; 0 keeps it forever) after it was marked
(an archived one at the earlier of its two deadlines), with the
`$form_submit` event it held. A submission's `spam` object is `{at, by,
score, check}`: `at` when it was marked (absent while it is not spam), `by`
`ai` or `user` (who made the latest call), `score` the model's probability
(0 to 1), and `check` `pending`, `done` or `failed`; a submission with no
spam state has none.

**The spam check.** The instance decides for every project at once: there is
no per-project switch. With `AI_DSN` set, `SPAM_FILTER=on` and the AI usable
(`ai_status` reports all three), every new submission is held: its `check` is
`pending`, it shows in the inbox, it notifies nothing and its `$form_submit`
event waits. The check runs a few seconds after arrival. Spam moves the
submission to the spam view (`by` `ai`, with its `score`) silently; anything
else (not spam, or no usable answer) settles it as `done` and delivers what
it held, stamped at release. A submission still unjudged 2 minutes after it
arrived is released as genuine with `check` `failed`, so a slow or failing
model never loses one. A person's call made while a check is pending is
final, and a verdict that arrives after the 2 minutes is dropped. A spent
quota, a rate limit or a server error at the model pauses the checks for 30
seconds; `ai_status` shows the error.

What is sent to the model, per held submission: the site's host, the form's
name, description and expected field names, the page path, the referrer's
host, the country and the submitted fields, each value cut to 1,000
characters and the whole to 4 KB; never the submission's id, IP address,
visitor hash, user id or install id. Prompts and replies are never logged.

**AI through twillingate cloud.** With `AI_DSN=twillingate://…`, the
instance gets its AI grant from its owner's console sign-in; there is nothing
to click, and nothing is checked until the owner's first sign-in. When the
cloud refuses the grant for good, one `ai_disconnected` notification is
raised and submissions go unchecked until the owner signs in to the console
again. A cloud that is unreachable, or an instance paused there, only pauses
the checks (`ai_status` says `paused`, still `connected`): new submissions go
straight to the inbox, and checking resumes on its own. Operator detail is in
[deployment.md](deployment.md#ai-through-twillingate-cloud).

---

## Notifications

twillingate raises a notification when something needs a look
([Notification types](#notification-types)). Each is one item in the inbox (`list_notifications`;
the console's Inbox) and, with `NOTIFY_URL` set, the same title, body and
console link sent to one channel
([deployment.md](deployment.md#notifications)). Form field values are never
in a notification.

- **Failing states page once.** A site is down after 2 failed checks in a
  row and up after 1 good one. An outage over within
  `NOTIFY_BRIEF_OUTAGE_SECONDS` (default 60) of its first failed check is one
  `uptime_blip` instead: the down waits that long before it is sent. A
  certificate fails when one was read and does not verify, or none could be
  read for 24 hours; a domain lookup fails after 24 hours of failed RDAP
  lookups. While a state fails, a reminder goes every `NOTIFY_REMIND_HOURS`
  (default 4), and the recovery says how long it lasted. While a site is
  down, its certificate neither fails nor reminds. Switching a monitor off or
  archiving the project ends the state without a recovery.
- **Expiry warnings** go at 14, 7 and 1 days before a certificate expires and
  30, 7 and 1 days before a domain does, once per step; a renewal starts the
  steps again.
- **Forms.** The first submission to an unknown form announces the new draft;
  a draft archived by `RETENTION_FORMS_DRAFT_DAYS` without approval is
  announced too (one you archive yourself is not). An approved, active form
  with `notify_submissions` on notifies on each submission: the first at
  once, and the ones within 15 minutes after it in one follow-up at the end
  of that window.
- **Every send is its own item.** A reminder, a recovery and a follow-up each
  add one; nothing is merged or rewritten.
- **Archiving** an item takes it out of the inbox and stops no reminder; the
  daily pass purges archived items `RETENTION_ARCHIVED_DAYS` after archiving,
  and active ones stay until archived. It is not audited.

| Operation | CLI | MCP tool | Notes |
| --- | --- | --- | --- |
| Read the inbox | — | `list_notifications` | Newest first, in pages of `limit` (default 50, at most 200): pass `next_cursor` back as `cursor`; `active` counts the active items across every project; `delivery` is below |
| Archive | — | `archive_notifications` | Exactly one of `ids` or `all: true` (every active item) |
| Restore | — | `restore_notifications` | By `ids` |

### Notification types

Every item has one type, from this closed list. The examples are titles.

| Type | Raised when |
| --- | --- |
| `uptime_down` | a site fails 2 checks in a row, and is still down `NOTIFY_BRIEF_OUTAGE_SECONDS` after the first: `https://example.com is down` |
| `uptime_still_down` | a reminder, every `NOTIFY_REMIND_HOURS`, while it stays down |
| `uptime_up` | it answers again: `https://example.com is up`, with how long it was down |
| `uptime_blip` | it answered again within `NOTIFY_BRIEF_OUTAGE_SECONDS` of its first failed check, so no `uptime_down` went: `https://example.com was down for 45s` |
| `cert_failing` | its certificate does not verify, or none could be read for 24 hours |
| `cert_still_failing` | a reminder while the certificate keeps failing |
| `cert_recovered` | a certificate reads without error again |
| `domain_failing` | RDAP lookups of a domain have failed for 24 hours |
| `domain_still_failing` | a reminder while the lookups keep failing |
| `domain_recovered` | a lookup succeeds again |
| `cert_expiring` | a certificate is 14, 7 or 1 days from expiry, once per step; first seen closer than a step, one item for the tightest step it falls in |
| `domain_expiring` | a domain is 30, 7 or 1 days from expiry, as `cert_expiring` |
| `form_draft_created` | the first submission to an unknown form created a draft waiting for approval |
| `form_draft_discarded` | a draft passed `RETENTION_FORMS_DRAFT_DAYS` without approval and was archived |
| `form_submission` | a submission to an approved form with `notify_submissions` on; a burst follow-up has `fields.count` |
| `alert_breached` | an alert's evaluation breaches its condition: `Signup conversion: 2.1%`; `subject` is the alert's name, `fields.alert_id` its id, `fields.since` when it breached |
| `alert_still_breached` | a reminder while it stays breached: a metric alert once for each later day its window ends on, a silence alert every `NOTIFY_REMIND_HOURS` |
| `alert_recovered` | an evaluation no longer breaches: `Signup conversion: back to 3.4%`, with how long it was breached (`fields.since`, `fields.until`) |
| `alert_broken` | the alert cannot be evaluated: `Signup conversion is broken`, once; `fields.reason` says why. See [Alerts](#alerts), No data and broken |
| `ai_disconnected` | twillingate cloud refused the instance's AI connection for good: `AI disconnected from twillingate cloud`, once per break; `fields.reason` says why. It has no project. Form submissions are not checked for spam until the owner signs in to the console again |

### Delivery

`delivery` is what happened on the `NOTIFY_URL` channel:

| Value | Meaning |
| --- | --- |
| `pending` | not tried yet, or waiting for a retry after a temporary failure |
| `sent` | the channel accepted it |
| `failed` | a final failure, or still failing 6 hours after creation; `delivery_error` says why |
| `none` | no channel was configured: the inbox holds it alone |
| `skipped` | not tried within an hour of its creation (the process was down), so not sent late |

## Alerts

An alert watches one number of a project and notifies (the inbox and
`NOTIFY_URL`, as [Notifications](#notifications) says) when it crosses a
line: signups below 5 a day, a conversion dropping 30% against the week
before, no heartbeat event for 6 hours. A person reads a project's alerts in
the console at `/app/projects/{project_id}/alerts`.

**What it watches.** A `stat` or a `funnel` of the [structured
query](#structured-queries) language, and a `read` naming its one number. A
stat's `read` is `{metric}`, the metric's name (`count`, `actors`,
`avg_value`; required when the stat has several). A rate or an average
(`ratio`, `bounce_rate`, `avg`, `mean`, `percentile`) also needs `volume`, a
second metric of the same stat counting the same rows (`count`, `actors`,
`users`, `groups` or `weight`, over the same `where`), so a day of three
sessions cannot page about its bounce rate. A funnel's `read` is `{step,
from}`: that step (not the first) divided by the first (`from: "start"`, the
default) or by the step just before it (`previous`), a conversion from 0 to
1. The query's own `from`, `to`, `compare` and `shape` are not kept: the
alert decides the days. Instead of `query` and `read`, an alert can come from
a [template](#templates), or, for a silence alert, from `where`.

**Conditions.**

- `{"type": "threshold", "op": "below" | "above", "value": 0.03}`: breached
  beyond the value, in the read's own unit (a conversion or a bounce rate is
  0 to 1).
- `{"type": "change", "direction": "drop" | "rise" | "either", "percent": 30,
  "against": "previous" | "week_ago"}`: breached when the window moved by
  `percent` (above 0, at most 1000, relative: 4.0% to 2.8% is a 30% drop)
  against the as many days just before it (`previous`) or the same days a
  week earlier (`week_ago`, which keeps weekdays apart; with `window_days`
  over 7 it overlaps the window itself, and is still allowed).
- `{"type": "silence", "hours": 6}` (1 to 720): breached when no matching
  event was received for that many hours. It takes `where`, the filters on
  the events it watches (`[]` for every event), or the `no_events` template,
  and reads `received_at`, the server's clock, so a late batch arriving now
  counts as now.

`window_days` (1 to 30, default 1, and 7 for `conversion`) is how many
complete days a threshold or change reads, ending yesterday (UTC). A funnel
counts only the steps taken inside the window, so a conversion slower than
the window reads low. `min_volume` (1 or more, 0 for none) makes a window
under it `no_data` instead of a breach; it measures a funnel's denominator
step, a rate's volume metric, or a change's comparison value (so 1 → 4 is
not "+300%"). A threshold on a count takes none, and a silence alert takes
neither `window_days` nor `min_volume`.

**When it runs.** A threshold or change alert is evaluated once a day, after
the 03:00 UTC daily pass, over the complete days through yesterday; after
downtime it catches up once, for yesterday only. An app's offline batch can
still land for yesterday up to `INGEST_LATE_DAYS` later, so on an app-heavy
project yesterday may read a little short. A silence alert is evaluated
hourly. Creating an alert, changing its definition, resuming or waking it
and `check_alert` request a check, served within a minute; a check is an
evaluation like any other and can notify. Evaluations are kept 400 days
(`alert_history`).

**No data and broken.** A value of nothing (a rate over no rows, a funnel
whose denominator step is 0), a window under `min_volume` or a change against
0 is `no_data`, never a breach; a count's 0 is a real value. An event or
attribute the query names that the project has never sent is `no_data` too,
with `reason` `never sent: <name>`: saving one is allowed, with a `warnings`
entry, so an alert can be set up before a launch. What only a `never` filter
names need not have been sent, so it neither warns nor reads `no_data`. A
name that an [event or attribute rule](#event-and-attribute-rules) renames,
merges or blocks is refused at save, naming its new name, and turns a saved
alert `broken`, as does a query that no longer validates. A runtime failure
(a timeout, a busy engine) is tried again an hour later and is `broken`
after 3 failed tries in a row. `alert_broken` is raised once; a later
evaluation that is ok or has no data clears it silently, and a breach under
it carries on (no new `alert_breached`; an ok recovers it as usual). An
alert of an archived project is not evaluated, and restoring the project
resumes it from `pending`.

**Pause, snooze, edit.** `paused: true` stops an alert until `paused:
false`; `snoozed_until`, a time ahead, stops it until then (`null` wakes it
at once). Neither evaluates nor notifies, and both end a breach without a
recovery, as archiving does. Changing the query, read, condition, window or
minimum volume ends the state without a notification, sets it `pending` and
requests a check; a rename does not.

**Backtest.** `preview_alert` runs a definition (or a saved alert) over the
past, reading only: a stat's 90 days ending yesterday and a funnel's 30, each
day's window judged as an evaluation would judge it, and `fired`, the runs of
breached days. A silence alert's backtest lists the gaps longer than its
hours over the last 30 days; it is an estimate, since it reads the events'
own timestamps while the live check reads `received_at`.

**Limits.** A project holds at most 100 live alerts (`limits`, group
`alerts`); `create_alert` and `restore_alert` refuse past it with `conflict`.
Names are unique among a project's live alerts (`conflict`), and archiving
frees the name. Archived alerts are purged with their evaluations
`RETENTION_ARCHIVED_DAYS` after archiving.

| Operation | CLI | MCP tool | Notes |
| --- | --- | --- | --- |
| List | — | `list_alerts` | `kind` is `stat`, `funnel` or `silence`; `unit` is how `last_value` and a threshold read: `count`, `fraction` (0 to 1), `number` or `hours` (a silence alert's event age); `last_value_text` words it (`3.4%`, `last event 7h ago`); `recent` is the newest 14 evaluations |
| Create | — | `create_alert` | Exactly one source: `{query, read}`, `{where}` (silence) or `{template, fields}`; returned `pending` with a check requested, and `warnings` naming what the project never sent |
| Backtest | — | `preview_alert` | A definition as `create_alert` takes it, or `id`; returns `days`, `gaps` (silence) and `fired` |
| Change | — | `update_alert` | Omitted fields are kept; a new source replaces the old one whole (`read` alone keeps the query, `fields` alone the template); a `condition` switching into or out of `silence` resets `window_days` and `min_volume` unless given. A concurrent edit is refused with `conflict`: read the alert again and repeat |
| Archive | — | `archive_alert` | Ends the state without a notification |
| Restore | — | `restore_alert` | Returned `pending` |
| Check now | — | `check_alert` | Returns at once with `check_pending: true`; poll `list_alerts` until it is false. A paused, snoozed or archived alert is refused (`invalid`) |
| History | — | `alert_history` | Newest first, in pages of `limit` (default 50, at most 400) |

### Templates

A template builds the query and read from a few fields and is kept with the
alert, so every field stays editable. An empty field is an absent one; a
field the template does not take is refused.

| Template | Fields | Builds | Conditions |
| --- | --- | --- | --- |
| `event_count` | `event` (required), `path` (only with `$page_view`: one page) | a stat counting the event | threshold, change |
| `unique_people` | `event` (optional: every event without), `who`: `actors` (visitors, the default) or `users` (signed-in users) | a stat of distinct `actors` or `users` | threshold, change |
| `conversion` | `from_event` and `to_event` (required), `from_path`, `to_path`, `people`: `actor` (the default) or `user` | a two-step funnel reading the second step over the first; its window defaults to 7 days | threshold (0 to 1), change |
| `no_events` | `event` (required), `path` (only with `$page_view`) | a silence alert on the event | silence |

### Alert states

`state` is one of these. Notifications follow only breached, recovered and
broken (the `alert_*` [types](#notification-types)).

| State | Meaning |
| --- | --- |
| `pending` | not evaluated since it was created, restored, its definition changed, it was resumed or woken, or its project restored; a check is usually on its way |
| `ok` | the last evaluation was inside the line |
| `breached` | the last evaluation crossed the line |
| `no_data` | the last evaluation had nothing to judge (`reason` says why: under `min_volume`, no value, a change against 0, or `never sent: <name>`); the ok or breached state before it is kept for notifications |
| `broken` | the alert cannot be evaluated: its query no longer validates, a rule renamed or blocked an event or attribute it names, or 3 tries in a row failed; `reason` says why |
| `paused` | `paused` is on: not evaluated |
| `snoozed` | `snoozed_until` is ahead: not evaluated until then |

### Evaluation outcomes

Each evaluation in `alert_history` (and `recent`) has one `outcome`:

| Outcome | Meaning |
| --- | --- |
| `ok` | inside the line |
| `breached` | across the line |
| `no_data` | nothing to judge; `error` holds the reason |
| `broken` | could not be evaluated: its query no longer validates, or a rule renamed or blocked a name in it; `error` says why |
| `error` | a runtime failure, tried again an hour later (a silence alert at its next hourly run); the third in a row turns the alert `broken` |

---

## The event model

Everything goes to one endpoint, `POST /ingest/events`. `family` decides
which family an event lands in; when it is omitted, the event's **name**
decides:

| name | family | default `$kind` | feeds |
| --- | --- | --- | --- |
| `$page_view` | views | `web` | the views dashboard, `views_overview`, `views_breakdown`, retention |
| `$screen_view` | views | `app` | same |
| anything else | product | — | `product_events`, `product_attributes` |
| `$form_submit` | product | — | written by the collector for an approved form's submission ([Form submissions](#form-submissions)); a client sending it is rejected |
| any name, with `family: "measures"` | measures | — | `measures`, the Web Vitals and Measures dashboards |
| `uptime`, `cert`, `domain`, with `family: "checks"` | checks | — | the availability checks the server runs; a client sending the family is rejected |

Each family's table (`views`, `product`, `measures`, `checks`) and tools read
only its own rows; the `events` table holds every family but `checks`.

The `$` prefix is reserved for the system. An unrecognized `$` **name** is
stored as an ordinary custom event with a warning; an unrecognized `$`
**attribute key** is dropped with a warning.

### Views (`$page_view`, `$screen_view`)

A view is one page or screen shown to someone, and both names store the same
row. `$kind` overrides the default kind with any token matching
`^[a-z][a-z0-9_]{0,15}$`, usually as a batch attribute; an invalid value
warns and the default is used. Every view gets a country derived from the
connection's IP. Only `web` has further server-side meaning: a web view (and
a web measure) is dropped when the User-Agent is a crawler's. `$path` (or its
alias `$screen`) is **required** (a view without one is rejected: `view
requires $path or $screen`) and `$host` optional, both stored verbatim;
`$path` may contain a `#` (hash routing) or a `?` (query routing). Campaign
parameters are `$utm_source`, `$utm_medium` and `$utm_campaign`; `$referrer`
is reduced to a source name, and dropped on web views as a self-referral when
its host matches `$host`. A client `$session_id` is authoritative; without
one, a gap over 30 minutes per actor starts a session. A bounce is a
single-view session, so expect high bounce rates on app kinds.

**A backend must not relay web views for other people**: they would all
carry the backend's IP (one country for everyone) and its User-Agent, which
the crawler filter drops for curl or an HTTP library.

### Declaring the environment

| Key | Values | Absent | Unrecognised |
| --- | --- | --- | --- |
| `$platform` | Open. Trimmed, lower-cased, then `^[a-z][a-z0-9_]{0,15}$`. Conventionally `web`, `ios`, `android`, `macos`, `windows`, `linux`, `electron`, … | `unknown` | `unknown`, with a warning |
| `$os` | `windows` `macos` `linux` `bsd` `chromeos` `ios` `ipados` `android` `fireos` `harmonyos` `kaios` `tvos` `watchos` `visionos` `tizen` `webos` `playstation` `xbox` `nintendo` `other` `unknown` | `unknown` | `other`, with a warning; the raw value is kept in `os_name` |
| `$browser` | `chrome` `safari` `firefox` `edge` `opera` `samsung_internet` `brave` `vivaldi` `duckduckgo` `yandex` `other` `unknown` | `unknown` | `other`, with a warning |
| `$device` | `desktop` `mobile` `tablet` `wearable` `xr` `other` `unknown` | `unknown` | `other`, with a warning |

**The client declares its environment; the server validates and never
parses.** Those four keys plus `$os_version`, `$os_name`, `$browser_version`,
`$device_model`, `$app_version`, `$app_locale`, `$browser_locale`,
`$display_width` and `$display_height` are stored on views and product events
as declared: the JS SDK sends what it can determine on every batch
([Detection](#detection)), and any other client sends them itself or records
`unknown`.

- `$platform` is the surface the product is used through and `$os` the
  operating system under it: Safari on an iPhone is `platform=web, os=ios`,
  an Electron build on a Mac is `platform=electron, os=macos`.
- `$os`, `$browser` and `$device` are trimmed, lower-cased and folded
  (`Chrome OS` → `chromeos`, `Samsung Internet` → `samsung_internet`), never
  rejected. **`other` and `unknown` are different answers**: `other` is a
  value outside the list, `unknown` no information; a client may send either
  literally without a warning.
- `$device` is the form factor; consoles and TVs are `other`, since `$os`
  names them.
- `$os_name` is the OS's full self-reported name with version (`macOS 14.2`),
  stored verbatim and empty when absent, so an `$os` of `other` stays
  investigable. `$os_version`, `$browser_version` and `$device_model` are
  free text.
- `$app_version` is the version of the client that sent the event, a web
  build or a native app. `$app_locale` is the language the product is shown
  in, as the product names it (`de`, `pt-BR`); the SDK sends it only when
  `appLocale` is set. `$browser_locale` is the language the browser or OS
  asks for (`navigator.language`).

### Product (everything else)

Any other name is a custom product event; don't `$`-prefix your own names.
Attributes are free-form, and every key reads as its own column
([Event and attribute rules](#event-and-attribute-rules)).

```js
twillingate.track("signup", { plan: "pro" });
```

### Measures

A measure is a name, a numeric value and a time: `measure("checkout_api",
340, "time")`. Send `family: "measures"` explicitly: it is never inferred, so
a product event carrying a number stays a product event. `value` is a JSON
number from `0` to `1e15`; `measure` sets the kind and its fixed unit:

| `measure` | Unit | Examples |
| --- | --- | --- |
| `time` | milliseconds | request duration, LCP |
| `size` | bytes | payload, file, memory |
| `number` | none | queue depth, retries, CLS |

Money is not a kind: send it as a `number` and put the currency in the name
(`cart_value_eur`).

Web Vitals are reserved metric names, each with the one kind it may be sent
as; the wrong kind is rejected:

| Name | Metric | `measure` |
| --- | --- | --- |
| `$lcp` | Largest Contentful Paint | `time` |
| `$inp` | Interaction to Next Paint | `time` |
| `$cls` | Cumulative Layout Shift | `number` |
| `$fcp` | First Contentful Paint | `time` |
| `$ttfb` | Time to First Byte | `time` |

`$sample_rate` (a number in `[0.0001, 1]`) is read on measures only, and
lets a page or backend send a fraction of its measures and still have counts
and means come out right: each stored row counts as `1/rate`. An invalid
rate is stored as `1` with a warning.

A measure that declares `$kind: "web"` (every Web Vital does) is accepted
but dropped when the User-Agent is a crawler's, as a web view is; a backend's
measures declare no kind and are never filtered.

### Identity

| The tag says | `$user_id`, `$install_id`, `$user_name` | `$group_id`, `$group_name` |
| --- | --- | --- |
| `anonymous` (default) | `$user_id`, `$user_name` never sent; `$install_id` sent only with [consent](#consent-and-storage): a visitor id the SDK keeps on the device, pseudonymous | sent, stored raw |
| `identified` | sent, stored as given | sent, stored raw |
| a client posting by hand | stored as given, whatever it sends | stored raw |

The actor resolves as `$user_id` → `$install_id` → a server-side hash of the
connection; how it was identified is recorded with it (`user`, `install` or
`connection`), and retention cohorts only user- and install-identified
actors. The connection hash's key rotates every 24 hours and the previous
key is overwritten, so a connection-identified actor is one device for one
day and days cannot be linked. Send `$install_id` only if it survives a page
load or app restart: an id minted per load makes every load a new actor that
never returns, inflating active counts and dragging retention toward zero.
Without a stable id, leave it out and read retention from the `user` cohort.

**What is stored.** The IP address and the User-Agent are never stored: the
IP becomes the country and the User-Agent is checked for a crawler; the only
User-Agent text kept is the `$os_name` a client declares. Everything else is
stored as sent, so a project's privacy posture is the posture of its clients:

- Every event keeps the `$install_id`, `$user_name` and `$group_name` it was
  sent with (each name only beside its id), for as long as `RETENTION_DAYS`
  keeps the event. Names are personal data; so is a single-person group's
  `$group_id`. The `identities` tool shows the latest name each id was sent
  with.
- Paths are stored verbatim: strip personal data from them with `maskUrl`
  ([Masking URLs](#masking-urls)) before they are sent.
- Every stored id is readable by every holder of the console token. Complete
  erasure of a project is the CLI-only `twillingate project delete -id <id>
  -force`.
- The collector logs `project receives ids` the first time a project stores
  a `$user_id` or `$install_id` (once per kind per process): its absence
  confirms a marketing site's tag sends none. An anonymous tag with consent
  sends its visitor id, so the line appears for it too.

---

## The wire format

Normative: a client written from this section alone behaves correctly.

### Endpoint and authentication

`POST /ingest/events` is the only events endpoint; a single event is a batch
of one. Form submissions have their own,
[`POST /ingest/forms/{name}`](#form-submissions).

| Client | How the key travels |
| --- | --- |
| Apps, server-side | `X-Analytics-Key: ak_…` header (preferred) |
| Browsers | `"key"` field in the JSON body (`navigator.sendBeacon` cannot set headers) |

The key identifies the project, so **no payload carries a project field**.
The header wins when both are present. An unknown key gets a plain `401`.

### Envelope

```jsonc
{
  "key": "ak_9f3c…",             // omit when using the header
  "attributes": {                // batch-level defaults, all optional
    "$install_id": "018f1e5a-…", "$user_id": "u_123", "$user_name": "Ada Lovelace",
    "$group_id": "org_9", "$group_name": "Acme Corp", "$session_id": "018f1e5b-…",
    "$consent": 1,
    "$kind": "app", "$platform": "ios", "$os": "ios", "$os_version": "17.2",
    "$os_name": "iOS 17.2", "$browser": "safari", "$browser_version": "17",
    "$device": "mobile", "$device_model": "iPhone15,2", "$app_version": "2.4.1",
    "$browser_locale": "en-US", "$app_locale": "de", "$display_width": 1179, "$display_height": 2556
  },
  "events": [
    { "id": "018f1e5c-…", "ts": "2026-08-30T10:00:00Z", "name": "$page_view",
      "attributes": { "$host": "shop.example.com", "$path": "/account/[id]/edit",
                      "$utm_source": "newsletter",
                      "$referrer": "https://news.ycombinator.com/" } },
    { "id": "018f1e5d-…", "ts": "2026-08-30T10:00:05Z",
      "name": "$screen_view", "attributes": { "$screen": "/settings" } },
    { "id": "018f1e5e-…", "ts": "2026-08-30T10:00:09Z", "name": "subscribed",
      "attributes": { "plan": "pro", "$app_version": "2.5.0" } },
    { "id": "018f1e5f-…", "ts": "2026-08-30T10:00:10Z", "family": "measures",
      "name": "checkout_api", "value": 340, "measure": "time",
      "attributes": { "$sample_rate": 0.1 } }
  ]
}
```

An event is `{id, ts, family, name, value, measure, attributes}`; `family` is
optional for views and product events, and `value` and `measure` belong to
measures only.

### Attribute merge

Batch-level `attributes` are defaults and per-event `attributes` override them
**key by key**. That is the only merge rule, and it applies to system (`$`) and
ordinary keys alike.

A `null` means "not sent": a `null` batch value is ignored, and a `null`
per-event value removes the batch value for that event, so a reserved key
reads as undeclared and a custom key is absent.

### Families and reserved names

| `family` | `name` | Requires | When `family` is omitted |
| --- | --- | --- | --- |
| `views` | `$page_view` or `$screen_view` | `$path` (or `$screen`) | inferred from `name`: these two names are views |
| `product` | anything else | `name` | inferred from `name`: the default for every other name |
| `measures` | any name, or a reserved `$` metric | a `value` from `0` to `1e15` and a `measure` of `time`, `size` or `number` | never inferred |
| `checks` | `uptime`, `cert` or `domain` | — | written by the server only |

Rejected, per event (the batch's other events are still stored):

- **`$form_submit`**, in any family: only the
  [form endpoint](#form-submissions) writes it.
- **An unknown `family`**: anything but `views`, `product` or `measures`
  (`checks` included); it is not stored as `product`.
- **A contradiction:** `family: "views"` with a name that is not a view name;
  `family: "product"` with a view name; `family: "measures"` without a valid
  `value` or `measure`; a reserved metric (`$lcp`, `$inp`, `$cls`, `$fcp`,
  `$ttfb`) sent with the wrong `measure`.

Any other unrecognized `$` name is stored as an ordinary custom event or
measure with a warning, never rejected.

### Reserved attribute keys

| Group | Keys | Sent automatically by the JS SDK |
| --- | --- | --- |
| Identity | `$install_id` `$user_id` `$user_name` `$group_id` `$group_name` `$session_id` `$consent` | `$install_id` (instance with consent), `$consent` |
| Environment | `$kind` `$platform` `$os` `$os_version` `$os_name` `$browser` `$browser_version` `$device` `$device_model` `$app_version` `$app_locale` `$browser_locale` `$display_width` `$display_height` | `$kind`, `$platform` (`web` for the web kind), `$os` `$os_version` `$os_name` `$browser` `$browser_version` `$browser_locale` `$device` `$display_width` `$display_height` |
| Location | `$host` `$path` `$screen` `$utm_source` `$utm_medium` `$utm_campaign` `$referrer` | `$host` `$path` (web kind) or `$screen` (app kind) on views and, from the last view, on product events; `$referrer` `$utm_source` `$utm_medium` `$utm_campaign` on web views only |
| Sampling | `$sample_rate` | on every Web Vital: the `vitals` rate, `1` included |

Every key but `$sample_rate` is stored on views and product events alike;
`$sample_rate` is stored on measures only and dropped with a warning on the
other families. The SDK sends the keys not listed as automatic only when the
page sets them (`identify()`, `group()`, `attrs()`, the `platform`,
`appVersion` and `appLocale` options); `autoAttributes: false` turns the
derived environment and location off, except what a view needs.

`$consent` is whether the client had consent to keep anything on the device
when it sent the event: `1` (or `true`) given, `0` (or `false`) not given, as
a number, boolean or string in any case. Absent, `null` or `""` mean unknown.
Any other value is stored as unknown with a warning, never rejected.

An **unrecognized `$` key is dropped** with a warning; it is not stored as an
ordinary attribute. Location attributes are stored **verbatim**: no URL
parsing, no normalization, no case folding; the client owns that.

### Timestamps and idempotency

**`ts`** is RFC 3339, UTC: the client's clock reading when the event
happened, not at flush time. The server clamps it to `[received −
max_event_age, received + 5 minutes]` and records its own clock separately;
out-of-range values are **clamped and counted, never dropped**.
`max_event_age` is `INGEST_LATE_DAYS` (1 day by default, at most
`RETENTION_DAYS`).

**`id`** is a client-generated UUID (the SDK makes v7; any version is
accepted) and is what makes at-least-once delivery safe: a duplicate id is
ignored, so a batch retried after a timeout that actually succeeded is a
no-op. **Omit `id` and a replayed batch double-counts.** The duplicate check
is per day of the stored (clamped) timestamp: an event older than
`INGEST_LATE_DAYS` replayed on a later day clamps to a later day and is
stored twice, so resend only within the window.

### Responses and retry

```jsonc
202 {
  "accepted": 2,
  "rejected": 1,
  "errors":   [ { "index": 3, "reason": "view requires $path or $screen" } ],
  "warnings": [ { "index": 1, "reason": "unknown reserved key $app_ver, ignored" } ]
}
```

| Code | Meaning | Client action |
| --- | --- | --- |
| 202 | Accepted for processing | Do not retry |
| 400 | Malformed envelope | Drop — poison batch |
| 401 | Unknown or disabled key | Drop |
| 403 | `Origin` present and not allowed | Drop |
| 413 | Body or event count over limit | Split and retry |
| 429 | The server's ingest is disabled (`INGEST_DISABLED`) | Drop |
| 5xx | Server fault | Retry with backoff |

**Retry only on 5xx and network failure; any other 4xx is a poison batch to
drop.** Rejection is **per event, not per batch**: one malformed event
increments `rejected` and the rest still lands. `errors` and `warnings` are
capped at 10 entries each. The `202` is returned **before** the write, so
`accepted` counts validation, not persistence.

A server run with `INGEST_DISABLED` refuses every request to
`POST /ingest/events` and `POST /ingest/forms/{name}` with `429`, the body
`ingest is disabled` and `Retry-After: 3600`, before it reads the body or
looks up the key: nothing is stored, and a bad key gets the `429` too. An
`Origin` any project allows gets the CORS headers, so a browser can read the
answer.

A project's [block and rename rules](#event-and-attribute-rules) apply at
ingest without rejecting anything: a blocked event still counts in
`accepted` and is named in `warnings`; a blocked attribute key is named
once per batch, on the first event that carried it; a rename has no warning.

### Limits

| Limit | Value |
| --- | --- |
| Body | 256 KB |
| Events per batch | 500 |
| Attributes per event | no limit beyond the body's |
| Attribute key length | 64 characters (a longer key dropped, with a warning) |
| Attribute value length | 512 characters (truncated, not rejected) |
| Timestamp ahead of the server | 5 minutes (clamped, see [Timestamps](#timestamps-and-idempotency)) |
| Measure value | `0` to `1e15` (else the event is rejected) |
| `$sample_rate` | `0.0001` to `1` (else stored as `1`) |

The `limits` tool lists these, and the [form limits](#form-submissions),
beside the retention settings in force.

### Origin and CORS

A present `Origin` must match the project's `allowed_origins`; an absent one
is accepted, so native apps are unaffected, but Electron and Tauri renderers
**do** send one and need their scheme (`tauri://localhost`, `app://.`,
`file://`) listed. An entry may contain `*`: a bare `*` allows any origin,
elsewhere it stands for any run of characters within the origin, so
`https://*.example.com` matches every subdomain (not the apex, not `http://`)
and `https://app.example.com:*` any port. The matched origin is echoed back,
never `*`. Preflight is answered with `Access-Control-Allow-Headers:
Content-Type, X-Analytics-Key`. Send the key in the body with `Content-Type:
text/plain` to skip preflight entirely (the request is CORS-simple).

### Form submissions

`POST /ingest/forms/{name}` takes one submission to the project's form
`{name}`, which matches `^[a-z0-9_-]{1,64}$` (anything else is a plain
`400`). A name the project does not have creates a draft form. The
submission is written before the answer, never buffered; an approved form's
`$form_submit` event (the submission's `id`, its arrival as `ts`, the
attribute `form`) and the attribution follow about a minute later. The
form's lifecycle is in [Collect form submissions](#collect-form-submissions).

**Attribution.** A submission's `attribution` is a JSON object of the
referrer and UTM source, medium and campaign, each left out when empty. A
submission that sends `$referrer` or a `$utm_*` key gives the four itself.
Otherwise the collector looks them up in the event files: the last visit
with a referrer or a UTM (last non-direct) that started within
`ATTRIBUTION_DAYS` (default 7) before the submission, matched by the
submission's actor, its `$install_id`, the request's connection hash (the
same UTC day) and, for a `$user_id`, every install id seen on one event with
it. `attribution` is `{}` until the lookup has run and when the visit was
direct. The event also carries the page (`$host`, `$path`), the country, and
the `$kind`, group, session id, environment and consent of the actor's
newest view in the window.

Two body styles, chosen by `Content-Type`:

- **A plain HTML form** (`application/x-www-form-urlencoded` or
  `multipart/form-data`), which needs no JavaScript. The key travels in the
  action URL as `?key=` (or as the `X-Analytics-Key` header); every field not
  starting with `$` is a submission field. The answer is a redirect.

  ```html
  <form method="post" action="https://t.example.com/ingest/forms/contact?key=ak_…">
    <input name="email"> <textarea name="message"></textarea>
    <input type="hidden" name="$redirect" value="https://example.com/thanks">
  </form>
  ```

- **JSON**, any other content type (`text/plain` keeps a browser's request
  CORS-simple). The key travels as the header, `?key=` or `key` in the body.
  A `fields` value is a string, number or boolean, stored as a string; an
  array, object or `null` drops that field. The answer is `201 {"id": "…"}`.

  ```jsonc
  { "key": "ak_…",               // omit when using the header or ?key=
    "id": "018f1e5c-…",          // optional, or $id in attributes
    "fields": { "email": "a@b.c", "plan": "pro", "seats": 5 },
    "attributes": { "$install_id": "018f1e5a-…", "$host": "example.com", "$path": "/pricing" } }
  ```

A submission is flat text, one string per field name: a repeated name (a
checkbox group, a multi-select) is joined with `", "`. Files are never
stored: a multipart file part is discarded, but it counts toward the body
limit, so leave file inputs out of a twillingate form.

Context keys, as `$` fields on a plain form or in `attributes` on JSON, mean
what they mean on events:

| Key | Meaning |
| --- | --- |
| `$id` | The submission's UUID. A retry with the same id is stored once and answered as a success, even if the form closed in between; omitted, the collector makes one |
| `$user_id`, `$install_id` | The actor, resolved as on events. A post without either is matched to the visit's views through the connection hash, which misses views sent under an id; on a site with consent or identified users, use a tagged form or send `$install_id` (a hidden field filled from `twillingate.installId()`) |
| `$host`, `$path` | The page the form is on; on a plain form each defaults to the `Referer`'s, on JSON an absent one stays empty |
| `$referrer`, `$utm_source`, `$utm_medium`, `$utm_campaign` | The visit's source: a referrer URL (cleaned as on views, so one from the form's own `$host` is no source) and campaign. A site that copies UTMs into hidden fields names them `$utm_*` |
| `$redirect` | Plain form only: where to send the visitor back |

Any other `$` key is dropped, and a field named like a context key without
the `$` (`redirect`, `id`, `host`) is an ordinary field.

The checks run in this order, and a refusal writes nothing:

1. `INGEST_DISABLED`: the plain `429` of
   [Responses and retry](#responses-and-retry), never a redirect.
2. The key must resolve to an active project, else a plain `401`.
3. A present `Origin` must pass `allowed_origins`, else a plain `403`.
   `Origin: null` (a sandboxed frame) is an origin like any other: refused
   unless `allowed_origins` lists `null` or a bare `*`.
4. The body must be within the limits below, else `413`.
5. The form must be open, else `409`: an archived form, a draft past its
   window or a form past its closing time.

A JSON body that carries its key only as `key` inside it has its size and
syntax checked first (`413`, `400`), and those answers carry no CORS
headers; send `?key=` as well to avoid that. Preflight is answered as for
`/ingest/events`. A JSON client retries only on `5xx` and network failure,
reusing its `id`.

**The redirect.** twillingate renders no page. A plain form is answered with
a `303` to the first allowed of `$redirect`, the form's `return_url` and the
`Referer`. A target is allowed when it is an absolute `http(s)` URL whose
origin passes `allowed_origins`; one that passes only through a bare `*`
must also be the request's own `Origin`, so `*` never makes the collector an
open redirect. The target's fragment is replaced by
`#twillingate-form-success-{name}`, or by `#twillingate-form-error-{name}`
for a refusal after the key and `Origin` checks (a body too large goes back
to the `Referer` only). With no allowed target, a stored submission is
answered with a plain `400` saying the form has no return URL (the
submission is kept), and a refusal with its own plain status. An element
with that id, shown with `:target`, makes the thank-you note
([Tagged forms](#tagged-forms)). On a cross-origin post the `Referer`
usually carries only the origin, so a page without JavaScript sets
`$redirect` or the form's `return_url`.

| Limit | Value |
| --- | --- |
| Body | 64 KB, file parts included (else `413`, or the error redirect) |
| Fields | 100; past that, the rest in name order are dropped |
| Field name length | 64 characters (a longer name dropped) |
| Field name characters | no control character, U+0000 to U+001F or U+007F (such a name dropped, and refused in `expected_fields`) |
| Field value length | 8 KB (truncated, not rejected) |

---

## Answer questions with the data

A connected session gets eighty-five tools: the reading tools below, the
managing tools in [Set up a project](#set-up-a-project), the form tools in
[Collect form submissions](#collect-form-submissions), and those of
[Notifications](#notifications) and [Alerts](#alerts); the rest build the
dashboards served at `/app/` and are documented in `docs://reporting`
([reporting.md](reporting.md)). To build or change a dashboard, call
`reporting_guide` first.

Reach for a purpose-built tool before `query`: they are cheaper, they cannot
be malformed, and they already apply the caveats below. Where a reading
tool takes `project_id`, `from` and `to` (the table says which do not), the
days are `YYYY-MM-DD`; the tools read
the [event files](#writing-sql-against-the-event-files), as the dashboards
do. Each tool's description and input schema give its arguments and fields;
the table says what they leave out.

| Tool | Extra parameters | Returns |
| --- | --- | --- |
| `list_projects` | none | Every project, in `move_project` order. Call this first: every other tool needs a `project_id` |
| `limits` | none (no `project_id`) | The limits in force (retention, ingest, alerts), `events_30d` (every project's events of the last 30 days, a count at most 10 minutes old; absent when it could not be counted) and `ingest_disabled` |
| `ai_status` | none (no `project_id`) | The AI behind the form [spam check](#collect-form-submissions), for the whole instance: `configured`, `spam_filter`, `mode`, `connected`, `paused` (the cloud is unreachable for now: new submissions go to the inbox unchecked), `account`, `models`, `last_error` |
| `list_attributes` | `from`, `to` (optional: the last 30 days; at most 400 days) | The 500 busiest attribute keys plus every key a rule names, rules applied: `events`, `values`, `received`, `blocked`, `aliases`; and `keys_total`. A key renamed away is listed only in its target's `aliases` |
| `usage` | `project_id` (optional: every project), `from`, `to` (optional: the last 30 days) | Per project: `views`, product `events` and measure `samples` per day and in total, the availability `checks` apart from those, `last_received_at`, `first_day`, and the event files' `size` as the daily pass last measured it; plus the database's and the whole disk's bytes |
| `views_overview` | `kind` (optional) | Per day: visitors, views, sessions, bounces, `duration_sec`, `bounce_rate`, `avg_session_sec`; today included |
| `views_breakdown` | `dimension`, `limit` (default 20, at most 1,000) | Top rows of one dimension (the table below), by visitors, then views. A value not sent reads as empty |
| `product_events` | `event` (optional filter) | Count and unique users per event name and day, plus daily totals |
| `product_attributes` | `event` (optional filter) | Count, unique users and unique groups per event, day and value of every key the events carried: each custom key and the reserved keys listed under [Structured queries](#structured-queries) |
| `measures` | `name`, `attr_key` | Per metric: samples, estimated count, mean, p50/p75/p95 (time in ms, size in bytes). `attr_key` breaks each down by a custom or reserved key (`$browser`, `$path`, …) |
| `retention` | `actor` (`user` or `install`) | Cohort curves for the cohorts that began in the range, up to 90 days back, and `aggregated_through`: cohorts and offsets after it are **absent, not zero**. Empty when clients send neither `$user_id` nor `$install_id` |
| `identities` | `kind` (`user` or `group`), `limit` (default 50) | Per user or group, busiest first: `actors`, `users`, `views`, `events` and the latest display `name`. **Surfaces personal data on projects whose clients send ids** |
| `query` | `sql`, or `project_id`, `from`, `to` and `query` | One of the two, never both: a [structured query](#structured-queries) over one project, or [SQL](#writing-sql-against-the-event-files) over every project's rows |

In these tools' answers and a structured query's (not SQL's), a distinct
count past 1,024 ids in one row is estimated (about ±2%) and the table's
`note` names the columns holding an estimate. A table says `truncated` when
it was cut at 1,000 rows (or at `CONSOLE_QUERY_ROWS_MAX`, when lower): a
table ordered by day keeps its earliest days, `views_breakdown` its
highest-ranked values, SQL the first rows in its own order. A table of
exactly 1,000 rows says so even when nothing was left out, and so does a
range with more than 100,000 groups; a range the engine cannot hold in
memory is refused: narrow it or add a filter.

`views_breakdown`'s dimensions, the columns each returns and what it reads
from the `views` table:

| Dimension | Columns | Reads |
| --- | --- | --- |
| `kinds` | `kind` | `web`, `app`, `cli`, … |
| `paths` | `path` | |
| `hosts` | `host` | |
| `referrers` | `source` | `referrer_source` |
| `utm` | `utm_source`, `utm_medium`, `utm_campaign` | views that sent any of the three |
| `countries` | `country` | |
| `platforms` | `platform` | `web`, `ios`, `electron`, …, never empty |
| `os` | `os`, `os_version` | `os` is a lower-case closed vocabulary with `other` (outside the list) and `unknown` (not declared) |
| `browsers` | `browser`, `browser_version` | `browser` as `os` |
| `app_versions` | `platform`, `app_version` | views that sent `$app_version`, keyed by platform |
| `devices` | `device`, `device_model` | `device` as `os` |
| `displays` | `display` | `display_width` × `display_height` as `1920x1080`, where both were sent |
| `consent` | `consent` | `given`, `none` (also views sent before the visitor answered a prompt) or `unknown` (sent without `$consent`) |
| `locales` | `browser_locale`, `app_locale` | the browser's language and the product's; views that sent neither are left out |

**Resources:** `docs://twillingate` (this document), `docs://deployment`
(installing and configuring the collector), `docs://reporting` (building
dashboards), `schema://views` (the column list of the event files' tables:
read it before writing SQL), `schema://projects` (the live registry) and
the reporting snapshots `schema://components`, `schema://dashboards` and
`schema://widgets`. Enabling the console and pointing a client at it are in
[deployment.md](deployment.md#the-console).

### HTTP API

Every tool except `integration_guide` and `reporting_guide` is also a REST
route under `/api/`, guarded by the same bearer token as MCP, sending and
receiving JSON; the `docs://` resources are MCP-only. The dashboard routes
are listed in [reporting.md](reporting.md#http-api). `/api/openapi.json`
describes every route (OpenAPI 3.1, each `operationId` naming the tool it
mirrors) and `/api/docs` renders it; neither needs a token. Shared widgets
(`/share/<id>`) need none either: see
[reporting.md](reporting.md#sharing-a-widget).

```bash
curl -H "Authorization: Bearer $TOKEN" \
  "https://t.example.com/api/projects/1/views/overview?from=2026-09-01&to=2026-09-13"
```

A route takes its tool's arguments, in the query string of a `GET` and in
the body otherwise, and answers the tool's output. `PATCH` bodies merge:
send the fields to change.

| Method | Path | Mirrors | Input |
|---|---|---|---|
| `GET` | `/api/projects` | `list_projects` | — |
| `GET` | `/api/project-activity` | `project_activity`, REST only | — → per live project: `last_event_day`, `new_submissions`, `forms`, `draft_forms`; the days are read at most every 5 minutes |
| `GET` | `/api/limits` | `limits` | — |
| `GET` | `/api/ai` | `ai_status` | — |
| `POST` | `/api/ai/handoff` | `ai_handoff`, REST only | posted by the console after the owner signs in; not for agents |
| `GET` | `/api/usage` | `usage` | query: `project_id`, `from`, `to` |
| `GET` | `/api/projects/{project_id}/attributes` | `list_attributes` | query: `from`, `to` |
| `POST` | `/api/projects` | `create_project` | body: `name`, `allowed_origins`, `skip_key` → 201 |
| `PATCH` | `/api/projects/{project_id}` | `update_project` | body; `allowed_origins: []` clears |
| `GET` | `/api/projects/{project_id}/monitors` | `list_monitors` | — |
| `PATCH` | `/api/projects/{project_id}/monitors` | `update_monitor` | body: `origin` and the settings to change → as `list_monitors` |
| `POST` | `/api/projects/{project_id}/monitors/check` | `check_monitor` | body: `origin` → as `list_monitors`, before the check ran; `429` while one is pending or within 60 s of the last request |
| `POST` | `/api/projects/{project_id}/move` | `move_project` | body: `after` |
| `POST` | `/api/projects/{project_id}/archive` | `archive_project` | — |
| `POST` | `/api/projects/{project_id}/restore` | `restore_project` | — |
| `GET` | `/api/keys` | `list_ingest_keys` | query: `project_id` |
| `POST` | `/api/projects/{project_id}/keys` | `issue_ingest_key` | body: `label` → 201 |
| `POST` | `/api/projects/{project_id}/keys/{label}/disable` | `disable_ingest_key` | — |
| `POST` | `/api/projects/{project_id}/keys/{label}/enable` | `enable_ingest_key` | — |
| `GET` | `/api/projects/{project_id}/event-rules` | `list_event_rules` | — |
| `POST` | `/api/projects/{project_id}/event-rules/rename` | `rename_event` | body: `family`, `from`, `to` |
| `POST` | `/api/projects/{project_id}/event-rules/merge` | `merge_event` | body: `family`, `from`, `to` |
| `POST` | `/api/projects/{project_id}/event-rules/block` | `block_event` | body: `family`, `name` |
| `POST` | `/api/projects/{project_id}/event-rules/remove` | `remove_event_rule` | body: `family`, `name` (a body because names may contain `/`) |
| `POST` | `/api/projects/{project_id}/attribute-rules/rename` | `rename_attribute` | body: `from`, `to` |
| `POST` | `/api/projects/{project_id}/attribute-rules/merge` | `merge_attribute` | body: `from`, `to` |
| `POST` | `/api/projects/{project_id}/attribute-rules/block` | `block_attribute` | body: `key` |
| `POST` | `/api/projects/{project_id}/attribute-rules/remove` | `remove_attribute_rule` | body: `key` |
| `GET` | `/api/projects/{project_id}/event-names` | `event_names`, REST only | query: `from`, `to` → `{"events":[{"family","name","events"}]}`: the 200 busiest product events and measures, `$` names left out |
| `GET` | `/api/projects/{project_id}/forms` | `list_forms` | query: `archived` |
| `POST` | `/api/projects/{project_id}/forms` | `create_form` | body: `name`, `purpose`, `expected_fields`, `return_url` → 201 |
| `POST` | `/api/projects/{project_id}/forms/{name}/approve` | `approve_form` | body: `expected_fields` |
| `PATCH` | `/api/projects/{project_id}/forms/{name}` | `update_form` | body; `closes_at: null` reopens |
| `POST` | `/api/projects/{project_id}/forms/{name}/archive` | `archive_form` | — |
| `POST` | `/api/projects/{project_id}/forms/{name}/restore` | `restore_form` | — |
| `POST` | `/api/projects/{project_id}/forms/{name}/move` | `move_form` | body: `after` (a live form's name, `""` first) |
| `POST` | `/api/projects/{project_id}/forms/{name}/seen` | `mark_form_seen`, REST only | body: `until` (RFC 3339); moves the form's `seen_at` forward only |
| `GET` | `/api/projects/{project_id}/forms/{name}/submissions` | `list_submissions` | query: `view`, `archived`, `filters`, `sort`, `distinct`, `offset`, `limit` |
| `GET` | `/api/projects/{project_id}/forms/{name}/submissions/{id}` | `get_submission` | — |
| `GET` | `/api/projects/{project_id}/forms/{name}/submissions.csv` | `export_submissions`, REST only | query: `view`, `archived`, `filters`, `sort` → text/csv, every matching row |
| `GET` | `/api/projects/{project_id}/submissions` | `find_submissions` | query: `search`, `limit`, `cursor` |
| `POST` | `/api/projects/{project_id}/submissions/archive` | `archive_submissions` | body: one of `ids`, `form` with `filters` (and `view`), `search` |
| `POST` | `/api/projects/{project_id}/submissions/restore` | `restore_submissions` | body: as `archive_submissions` |
| `POST` | `/api/projects/{project_id}/submissions/spam` | `mark_spam` | body: as `archive_submissions` |
| `POST` | `/api/projects/{project_id}/submissions/not-spam` | `mark_not_spam` | body: as `archive_submissions` |
| `GET` | `/api/notifications` | `list_notifications` | query: `archived`, `project_id`, `limit`, `cursor` |
| `POST` | `/api/notifications/archive` | `archive_notifications` | body: one of `ids`, `all: true` |
| `POST` | `/api/notifications/restore` | `restore_notifications` | body: `ids` |
| `GET` | `/api/projects/{project_id}/alerts` | `list_alerts` | query: `archived` |
| `POST` | `/api/projects/{project_id}/alerts` | `create_alert` | body: the definition → 201 |
| `POST` | `/api/projects/{project_id}/alerts/preview` | `preview_alert` | body: a definition as `create_alert`'s, or `id` |
| `PATCH` | `/api/projects/{project_id}/alerts/{id}` | `update_alert` | body; `snoozed_until: null` wakes it; `409` when another edit changed it meanwhile |
| `POST` | `/api/projects/{project_id}/alerts/{id}/archive` | `archive_alert` | — |
| `POST` | `/api/projects/{project_id}/alerts/{id}/restore` | `restore_alert` | —; a taken name or a full project is `409` |
| `POST` | `/api/projects/{project_id}/alerts/{id}/check` | `check_alert` | — → the alert, before the check ran |
| `GET` | `/api/projects/{project_id}/alerts/{id}/history` | `alert_history` | query: `limit`, `cursor` |
| `GET` | `/api/projects/{project_id}/views/overview` | `views_overview` | query: `from`, `to`, `kind` |
| `GET` | `/api/projects/{project_id}/views/breakdown` | `views_breakdown` | query: `from`, `to`, `dimension`, `limit` |
| `GET` | `/api/projects/{project_id}/product/events` | `product_events` | query: `from`, `to`, `event` |
| `GET` | `/api/projects/{project_id}/product/attributes` | `product_attributes` | query: `from`, `to`, `event` |
| `GET` | `/api/projects/{project_id}/measures` | `measures` | query: `from`, `to`, `name`, `attr_key` |
| `GET` | `/api/projects/{project_id}/retention` | `retention` | query: `from`, `to`, `actor` |
| `GET` | `/api/projects/{project_id}/identities` | `identities` | query: `from`, `to`, `kind`, `limit` |
| `POST` | `/api/query` | `query` | body: `sql`, or `project_id`, `from`, `to` and `query` → `{"columns","rows","truncated","note","approximate"}`, the last three absent when empty |
| `GET` | `/api/schema/views` | `schema://views` | — (text/plain) |

Success is the tool's output as JSON, at 200 (201 where noted). Errors are
`{"error":{"code":"…","message":"…"}}`: `invalid` is 400, `not_found` is 404,
`conflict` is 409, `busy` is 429 with `Retry-After` (the SQL engine is at
capacity: try the same request again later), `timeout` is 504 (the query
ran past `CONSOLE_QUERY_TIMEOUT`: narrow it, or try again), anything else
is `internal` at 500, and a missing or bad token is 401. Over MCP the same
refusals are tool errors with the same message. An unknown query parameter,
an unknown field in a JSON body, a query string that does not parse and a
parameter given twice are all 400: a filter is never dropped silently.

### Writing SQL against the event files

`query`'s `sql` is one read-only `SELECT` or `WITH` in DuckDB's dialect
([duckdb.org/docs/sql](https://duckdb.org/docs/stable/sql/introduction)),
run by an external SQL engine (`SQL_ENGINE_SOCKET`,
[deployment.md](deployment.md#external-sql-engine)). Without one, `sql` is
refused as `invalid`, "SQL needs an external SQL engine
(SQL_ENGINE_SOCKET)"; structured queries, the reading tools and the
built-in dashboards need no engine and read the same tables.

- It reads every project's rows, today's included (each
  `BUFFER_FLUSH_INTERVAL`): filter `project_id`. It takes none of
  `project_id`, `from` and `to`.
- It is row-capped (`CONSOLE_QUERY_ROWS_MAX`, default 1000) and
  time-limited (`CONSOLE_QUERY_TIMEOUT`, default `30s`).
- It reads the eight tables below and nothing else. Refused as `invalid`
  before it runs: a table function that reads files or the catalog
  (`read_parquet`, `read_csv`, `glob`, `query`, `duckdb_*`), a file in
  `FROM`, a schema-qualified name (`main.events`,
  `information_schema.tables`), any other table (the reader's own `_tw_*`
  among them) and `SHOW TABLES`. `range`, `generate_series` and `unnest`
  are the table functions it may call; `DESCRIBE events` lists the columns,
  as `schema://views` does.

`events` holds every event of the `views`, `product` and `measures`
families, and those three tables hold its rows of one family each. `checks`
holds the server's own availability checks (see [Monitoring](#monitoring)):
`events` leaves them out. `sessions`, `identities` and `aliases` are
derived from the events (below). `events`, `views`, `product`, `measures`
and `checks` have:

| Column | Type | |
| --- | --- | --- |
| `id`, `project_id`, `family`, `event_name` | VARCHAR, BIGINT, VARCHAR, VARCHAR | filter `project_id` (ids from `list_projects`) |
| `ts`, `received_at` | TIMESTAMP (UTC) | |
| `day` | DATE | `ts`'s UTC day |
| `kind`, `actor_id`, `actor_kind`, `user_id`, `group_id`, `session_id` | VARCHAR | |
| `install_id` | VARCHAR | the client's `$install_id`, also when a `$user_id` is the actor |
| `user_name`, `group_name` | VARCHAR | the names sent beside `user_id` and `group_id` (see [Identity](#identity)) |
| `host`, `path`, `referrer_source`, `utm_source`, `utm_medium`, `utm_campaign` | VARCHAR | |
| `platform`, `os`, `os_version`, `os_name`, `browser`, `browser_version`, `browser_locale`, `app_version`, `app_locale`, `device`, `device_model`, `country` | VARCHAR | see [The event model](#the-event-model) |
| `display_width`, `display_height` | BIGINT | |
| `consent` | BIGINT | 1, 0 or NULL |
| `value`, `measure`, `sample_rate` | DOUBLE, VARCHAR, DOUBLE | `value` and `measure` are set on measures only; `sample_rate` is on every row, 1 unless the event was sampled |
| `bucket` | INTEGER | `measures` only: the log-scale bucket of `value`, `ceil(ln(value) / ln(1.04))`, or `-1000` for a `value` of `1e-17` or less. Group by it to build a histogram; a bucket's width is about 4% of its value |
| `attr_<key>` | VARCHAR | one per attribute key any event carried, the key as sent; in a widget scoped to one project (its SQL reads `:project`), one per key that project's events carried, so another project's key is an error ("Referenced column … not found"), not NULL |

- **A field the event did not send is NULL,** not `''`, and an `attr_*`
  column is NULL on every event without that key. `query` shows NULL as an
  empty string: test `IS NULL`, not `= ''`.
- **Every key is a column.** A key with characters other than letters,
  digits and `_` needs double quotes: `"attr_plan type"`. Column names are
  not case-sensitive: `attr_Plan` and `attr_plan` are one column, and two
  such keys sent on the same day may read as `attr_plan` and `attr_plan_1`
  for that day.
- **Rules apply as you read.** An event renamed or merged reads under its
  new name and a blocked one is absent; an attribute renamed or merged
  reads in its target's column (the target's own value first) and a blocked
  key reads NULL. A rule on a key also covers the keys that differ from it
  only in case. Removing a rule brings the stored names and values back.
- **An event sent twice can show twice** when the copies landed in
  different files (a resend after its day's log was closed), until its
  month's files merge.
- **Filter on `project_id` and `day` or `ts`:** DuckDB skips the files a
  filter excludes.

The derived tables are rebuilt by the daily pass, and the days it has not
caught up with (today among them) are computed as you query. They describe
the events as stored: rules do not apply to them.

`sessions`, one row per session of views:

| Column | Type | |
| --- | --- | --- |
| `project_id`, `day` | BIGINT, DATE | sessions are cut at midnight UTC |
| `kind`, `actor_id`, `actor_kind` | VARCHAR | as on the views |
| `session_id` | VARCHAR | the id the client declared, else NULL |
| `started_at`, `ended_at` | TIMESTAMP | the first and last view |
| `duration_sec`, `views` | BIGINT | seconds between them; 1 view is a bounce |
| `entry_host`, `entry_path`, `exit_path` | VARCHAR | the first view's host and path, the last view's path |
| `referrer_source`, `utm_source`, `utm_medium`, `utm_campaign` | VARCHAR | the first view's |

A view with a `session_id` belongs to that session; any other starts a new
one after 30 minutes without a view by the same actor.

`identities`, one row per user (`kind` `user`, from `user_id`) and per
group (`kind` `group`, from `group_id`): `project_id`, `kind`, `id`,
`name` (sent with the latest event that carried one, NULL if never),
`first_seen`, `last_seen` (TIMESTAMP), `views` and `events` (its views and
product events).

`aliases`, one row per `user_id` and `install_id` sent on the same event:
`project_id`, `user_id`, `install_id`, `first_seen`, `last_seen`, `events`.
A person's events across devices, before and after signing in:
`WHERE user_id = 'u1' OR install_id IN (SELECT install_id FROM aliases WHERE user_id = 'u1')`.

A query that runs past the SQL engine's memory limit is refused with that
cause: usually a `COUNT(DISTINCT …)` over a large group, rewritten as a
`GROUP BY` in a subquery whose rows are then counted.

### Structured queries

`query`'s `query` field asks one project's event files a question without
SQL or an engine, with the rules applied (except on `sessions` and
`identities`), over `project_id`'s days `from` through `to` (`YYYY-MM-DD`;
`to` defaults to today, UTC, and `from` to 29 days before `to`; at most
1,100 days a call). A malformed query is refused as `invalid`, with a
message naming the field (`metrics[0].column`, `where[1].values`); an
unknown project is `not_found`.

| Field | Kinds | Meaning |
| --- | --- | --- |
| `kind` | all | `stat`, `trend`, `breakdown`, `retention`, `attributes`, `funnel` or `paths` |
| `table` | all | `events` (every family but `checks`), `views`, `product`, `measures` or `checks`; or `sessions` or `identities` (below). A retention reads `events`; an attributes `product`, `measures` or `checks`, its `keys` also `events` (the default); a funnel `events` (the default), `views` or `product`; paths `views` (the default) or `product` |
| `metrics` | stat, trend, breakdown, attributes | the aggregates, each an output column; a trend takes one to five, exactly one with `series`; an attributes' `keys` none |
| `where` | all | filters, `{column, op, values}`, every one of which a row must satisfy |
| `dimensions` | breakdown, attributes, paths | a breakdown's 1 to 3 columns to group by; an attributes' `day`, `event_name` or both, in that order; paths' one column a step reads (`path`, or `event_name` on `product`, by default) |
| `limit` | breakdown, attributes, paths | groups returned, 1 to 1000 (default 20; an attributes' `values` all of them, its `keys` 50; paths 50) |
| `order` | breakdown, attributes | a metric name to rank the groups by, descending; or one of the dimensions to sort by, ascending (`"order": "day"`). Default the first metric; `limit` keeps the first groups in that order |
| `other` | breakdown | `true` adds an `Other` row summing the groups past `limit`, when there are two or more; a single one past it is listed under its own name, so `"limit": 4` gives at most five rows |
| `series` | trend | a column to split each day by |
| `series_limit` | trend | how many series, 1 to 50, those ranking first by the metric over the range (default 5); only with `series` |
| `define` | stat, trend, breakdown | up to 5 text columns the query defines: `{name, cases, else}`, `name` `def_` and a lower-case name, `cases` 1 to 20 `{label, where}` in order. A row reads the `label` of the first case whose `where` it passes (filters as the query's, none naming a `def_` column), else `else`, or NULL without one. Dimensions, series and filters name it as any text column |
| `shape` | stat, breakdown | `wide` (the default): a column per metric; `long`: a row per metric, the dimensions, then `metric` (its name) and `value` (and `previous_value` with `compare`); every metric must be a number |
| `steps` | funnel | 2 to 10 steps in order, each `{label, where}`; `where` is 1 or more filters (no `ever`, `never` or `def_` column) an event passes to take the step. The query's `where` narrows every step's events, and may hold an `ever` or `never` |
| `by` | funnel | `actor` (the default), `user` or `group`: whose steps are counted; a row without the id takes none |
| `sequence` | funnel | `true`: the steps taken one after another by `ts` (one event may take several in a row); `false`, the default: each taken any time in the range, in any order |
| `depth` | paths | 2 to 6 (default 3): the steps of each session read |
| `interval` | trend | `day` (the default), `week` (from Monday) or `month`; `day` then reads the bucket's first day, which may precede `from`. A distinct count counts over the bucket; `daily_sum`, `daily_max`, `daily_avg` and `days` are refused |
| `fill` | trend | `zero` gives every day (or bucket) of the range its row, for every kept series or metric: a counted metric reads `0`, the others stay empty |
| `compare` | stat | `previous` adds a `previous_<name>` column per metric, over as many days ending the day before `from` |
| `output` | retention, attributes | a retention's `grid`, `curve` or `milestones`; an attributes' `values` or `keys` (required) |
| `identified_by` | retention | `install` or `user`: the cohorts a `curve` or `milestones` pools (required there); on a `grid`, optional: that kind's rows alone |
| `offsets` | retention | the days back counted, 1 to 90 (default 45) |
| `milestones` | retention | `milestones` only: 1 to 6 distinct days back, each 0 to `offsets` (default 7, 30 and 45, which need `offsets` of 45 or more) |
| `reserved` | attributes | `values` only: `true` adds the reserved keys (below) |
| `keep` | attributes | `keys` only: up to 1,000 attributes listed past `limit` too |

**Columns.** A dimension, series or filter column is one of `project_id`,
`family`, `event_name`, `day`, `kind`, `actor_id`, `actor_kind`, `user_id`,
`group_id`, `session_id`, `install_id`, `user_name`, `group_name`, `host`,
`path`, `referrer_source`, `utm_source`, `utm_medium`, `utm_campaign`,
`platform`, `os`, `os_version`, `os_name`, `browser`, `browser_version`,
`browser_locale`, `app_version`, `app_locale`, `device`, `device_model`,
`display_width`, `display_height`, `country`, `consent` and `measure`,
`bucket` on `measures`, or `attr_<key>` for an attribute (the key as sent,
`attr_plan`). The others (`id`, `ts`, `received_at`, `value`,
`sample_rate`) are read by metrics only. NULL reads as an empty string and
sorts last; numbers sort by value.

These are computed from them. They are text, so `gt`, `gte`, `lt` and `lte`
do not take them, except `user_first_seen` and `group_first_seen`, which
are days:

| Column | Tables | Value |
| --- | --- | --- |
| `resolution` | `events`, `views` | `display_width` and `display_height` as `1920x1080`, where both are above 0; else NULL |
| `device_label` | `events`, `views`, `product` | `device_model` when not empty, else `device`; else NULL |
| `platform_version` | `events`, `views`, `product` | `platform`, a space, then `app_version` (`ios 2.4.1`), where `app_version` is not empty; else NULL |
| `consent_state` | `events`, `views`, `product` | `given` (`consent` 1), `none` (0) or `unknown` (NULL) |
| `hour` | `events`, `views`, `product`, `measures`, `checks` | the UTC hour of `ts`, `00` to `23` |
| `weekday` | `events`, `views`, `product`, `measures`, `checks` | the UTC weekday of `ts`, `1 Mon` to `7 Sun`, so the days sort as text |
| `user_status` | `events`, `views`, `product` | `new` on the day the row's `user_id` was first seen (its `first_seen` in `identities`, whatever the range), `returning` on a later day; NULL when `user_id` is empty or not in `identities` |
| `group_status` | `events`, `views`, `product` | the same of `group_id` |
| `user_label` | `events`, `views`, `product` | the latest `name` of the row's `user_id` in `identities`, else the `user_id` itself; NULL when `user_id` is empty. Not unique: group by the id beside it |
| `group_label` | `events`, `views`, `product` | the same of `group_id` |
| `user_first_seen` | `events`, `views`, `product` | the day the row's `user_id` was first seen; NULL when `user_id` is empty or not in `identities` |
| `group_first_seen` | `events`, `views`, `product` | the same of `group_id` |
| `vital` | `measures` | `LCP`, `INP`, `CLS`, `FCP` or `TTFB` for the web vitals' `event_name` (`$lcp`, `$inp`, `$cls`, `$fcp`, `$ttfb`); else NULL |
| `vital_rating` | `measures` | a vital's sample as `good`, `needs improvement` or `poor` against its two thresholds: LCP 2500 and 4000, INP 200 and 500, CLS 0.1 and 0.25, FCP 1800 and 3000, TTFB 800 and 1800; NULL for the other measures |

`sessions` is the table of that name above. Its dimension, series and
filter columns are `project_id`, `day`, `kind`, `actor_id`, `actor_kind`,
`session_id`, `entry_host`, `entry_path`, `exit_path`, `referrer_source`,
`utm_source`, `utm_medium` and `utm_campaign`; `duration_sec` and `views`
are numbers a filter may name (`{"column": "views", "op": "gt", "values":
["1"]}`) but not a dimension or series. It takes the metrics `count`
(sessions), `actors`, `share`, `ratio`, `sum`, `avg`, `min` and `max` of
`duration_sec` or `views`, and its own `bounces` and `bounce_rate`.

`identities` is the table of that name above. A query reads the identities
first seen in its range, and `day` is that day. Its dimension, series and
filter columns are `kind` (`user` or `group`), `id`, `name` and `day`;
`views` and `events` are numbers a filter may name but not a dimension or
series. It takes the metrics `count` (identities), `share`, `ratio` and
`sum`, `avg`, `min` and `max` of `views` or `events`.

**Metrics.**

| Metric `op` | Takes | Counts |
| --- | --- | --- |
| `count` | | rows |
| `actors`, `users`, `groups` | | distinct `actor_id`, `user_id`, `group_id` over the range (NULL left out) |
| `sum`, `avg`, `min`, `max` | `column`: `value`, `sample_rate`, `display_width` or `display_height`; on `sessions` `duration_sec` or `views`; on `identities` `views` or `events`. `min` and `max` also take `day`, `ts` and `received_at`, on `sessions` `day`, `started_at` and `ended_at` | the column's aggregate; empty over no value. Of a day, `2026-09-01`; of a time, `2026-09-01T08:00:05Z` (text) |
| `latest` | `column`: `value`, or any column a filter names (`attr_<key>` and `def_` ones included; not `bucket` or the identity ones such as `user_label`) | the column's value on the group's latest row by `ts` that has one (in a trend, on the day); `value` alone reads the latest row whether it has one or not. Not on `sessions` or `identities`, in a ratio's side or in a trend of several metrics |
| `daily_sum`, `daily_max`, `daily_avg` | `of`: `actors`, `users` or `groups` | the distinct count per day, summed, maxed or averaged over the days with rows |
| `days` | | the distinct days with rows; not on `sessions` or `identities` |
| `bounces` | | `sessions` only: the sessions of one view |
| `bounce_rate` | | `sessions` only: `bounces` divided by the sessions (`0.25`); empty over no session |
| `percentile` | `q`: above 0 and below 1 (`0.75`) | `measures` only: the `q` quantile of `value`, each sample weighing `1 / sample_rate`; empty over no sample |
| `mean` | | `measures` only: `SUM(value / sample_rate) / SUM(1 / sample_rate)`; empty over no sample |
| `weight` | | `measures` only: the samples' `1 / sample_rate` summed, the samples a sampled metric stands for |
| `actors_or_null` | | `attributes` only: distinct `actor_id`, a NULL one counting as one more |
| `share` | `of`: `count`, or on `measures` `weight` | breakdown, or trend with `series`: the group's `count` (or `weight`) divided by its partition's (`0.25`); empty when that is 0 |
| `ratio` | `num` and `den`: each a metric of the table | `num` divided by `den` (`2.5`); empty when `den` is 0 or empty |

- **Percentile.** It comes from `bucket`: the weights are summed per bucket
  in ascending order, and the answer is the value of the first bucket whose
  running weight reaches `q` of the total. That value is
  `2 × 1.04^bucket / 2.04` (`0` for bucket `-1000`), within about 2% of the
  samples' own, and never `approximate`.
- **Share.** In a breakdown the partition is the groups with the same value
  of the first dimension (every group, with one dimension), groups past
  `limit` included; the `Other` row's partition is every group. In a trend
  it is the day's groups, every series. A stat and an unsplit trend refuse
  `share`.
- **Ratio.** `num` and `den` each take their own `where`, but no `as`,
  `round`, `share` or `ratio`; the ratio itself takes no `where`. Both
  sides are over the same rows, in an `Other` row and a `previous_` column
  too. Actions per user: `{"op": "ratio", "as": "per_user", "round": 1,
  "num": {"op": "count"}, "den": {"op": "users"}}`.
- **Empty or zero.** Over no rows the counted metrics (`count`, `actors`,
  `users`, `groups`, `bounces`, `days`) read `0` and the others empty; a
  ratio whose counted `num` has no rows reads `0` when `den` is above 0.
- **Names.** A metric's column is named by `as`, else `op`, `op_column`
  (`sum_value`), `op_of` (`daily_sum_actors`, `share_weight`) or, for a
  percentile, `p` and `100 × q` (`p75`, `p99.9`). Two metrics may not share
  a name, nor, with `compare`, may one be named `previous_<another's name>`.
- **`where`.** A metric may have filters of its own, as the query's: a row
  counts toward that metric only when it passes them too. A group exists
  when any row passes the query's `where`. A `daily_*` metric and `days`
  with a `where` are over the days with rows that pass it.
- **`round`.** 0 to 6 decimal places, half away from zero, applied last,
  before groups are ranked by the metric; with `0` the value reads as an
  integer.

**Filters.** A NULL value fails every operator, `ne` and `not_in` included:
`country` `ne` `DE` leaves out the rows without a country too.

| Filter `op` | Values |
| --- | --- |
| `eq`, `ne`, `contains`, `prefix`, `not_prefix` | exactly one (`contains`, `prefix` and `not_prefix` on text columns only; `event_name` `not_prefix` `$` leaves out the system names) |
| `in`, `not_in` | one or more |
| `gt`, `gte`, `lt`, `lte` | exactly one: an integer, or `YYYY-MM-DD` on the days; on `day`, `user_first_seen`, `group_first_seen`, `project_id`, `display_width`, `display_height`, `consent`, `bucket`, `duration_sec` and `views` on `sessions`, `views` and `events` on `identities` |
| `is_set` | none: the column is not NULL, and on a text column not empty either |
| `any_set` | none, and `columns` (2 to 5) in place of `column`: at least one of them is set; `{"op": "any_set", "columns": ["utm_source", "utm_medium", "utm_campaign"]}` |
| `any_of` | none, and `any` (2 to 10 filters, none an `any_of`) in place of `column`: at least one passes, an OR. A metric's `where` takes one too |
| `ever`, `never` | none, and `where` in place of `column`, with `by` and `over`: `ever` keeps the rows of the actors (`by` `actor`, the default; `user` or `group`) with at least one event passing `where` (1 to 10 filters over the project's events; no `ever`, `never` or `def_` column), `never` the rows of the others; a row without the id passes neither. `over` `all` (the default) reads every day up to the query's `to`, `range` only its days. On `sessions` only `by` `actor`; not on `identities`. A metric's and a retention's `where` take one too |

**Attributes.** An `attributes` query answers every attribute key and value
the rows of `product`, `measures` or `checks` carry. Each row stands for one
row per attribute it carries (an `attr_<key>` not NULL, after the rules; an
empty value is a value) and, with `reserved`, per reserved key it has, read
from its column (empty as NULL) under its own name:
`$platform`, `$os`, `$os_version`, `$app_version`, `$app_locale`,
`$kind`, `$browser`, `$browser_version`, `$browser_locale`, `$device`,
`$device_model`, `$country`, `$host`, `$path`, `$referrer`
(`referrer_source`), `$utm_source`, `$utm_medium` and `$utm_campaign`.
Those are grouped by `dimensions` (`day`, `event_name`, both or neither),
then `attribute` (the key) and `value`. Output `values` has a row per
group: the dimensions, `attribute`, `value`, then a column per metric. It
takes the metrics `count`, `actors`, `users`, `groups` and
`actors_or_null`, none with a `where` of its own; the query's `where`
filters the rows before they are unpivoted. Keys equal but for case
(`plan`, `Plan`) are one attribute, named as its first spelling. Without
`order` the rows are by `day`, the first metric descending, then
`event_name`, `attribute` and `value` when `day` is a dimension, else by
`event_name`, `attribute`, the first metric descending and `value`.

Output `keys` summarises the keys instead: `attribute`, `events` (the rows
carrying it), `values` (its distinct values) and `keys_total` (the number
of attributes), a row per attribute, by `events` descending, then
`attribute`. It takes `where`, `limit` and `keep` (attributes spelled
exactly as the answer spells them; one with no event in the range is not
listed), and refuses `metrics`, `dimensions`, `reserved` and `order`.

**Funnel.** A row per step, `step` (its label) and `value`: those (`by`)
who took it and every step before it. The `funnel` component draws it as
it is.

**Paths.** Each session's views (or product events) in time order, sessions
cut as the `sessions` table cuts them, a run of one value one step. A row
per flow from a step to the next: `source` and `target` (the step's number
and value, `1 /pricing`, `2 /signup`) and `value`, the sessions that took
it; the `limit` busiest, `truncated` past it. It feeds the `sankey`
component as it is. `where` narrows the steps, not the sessions: a view it
leaves out, or one with an empty value, still cuts and joins sessions but
takes no step. An event without an actor is in no path.

**Retention.** It reads the views and product events of actors identified
by a `$user_id` or a stable `$install_id` (`actor_kind` `user` or
`install`); measures do not count, nor does today (UTC), which is partial.
An actor's cohort is its first day with such an event over the whole
history, so an actor first seen before `from` is in no cohort of the
range; the cohorts are those from `from` to `to`. An actor is back on day
`o` (0 to `offsets`) when it sent one `o` days after its cohort day; it
counts as an `install` until the first day it is a `user`. A cohort's
size, per kind, is its count on day 0. `where` filters the events read,
and so decides the cohorts too.

- **grid**: `cohort` (a day), `identified_by`, `offset`, `size`, `returned`
  and `retention` (`returned / size`); a row per cohort, kind and offset
  with anyone back, by cohort descending, then kind, then offset. Past
  `CONSOLE_QUERY_ROWS_MAX` it keeps the newest cohorts and is `truncated`:
  narrow the range or lower `offsets`;
- **curve**: `offset` and `retention`, one kind's cohorts pooled: at each
  offset, the cohorts that have reached it, their actors back over their
  sizes; a row per offset some cohort has reached;
- **milestones**: one row, a `d<n>` column per milestone (`d7`, `d30`,
  `d45`): the curve's retention that day, empty when it has no row there.

**The answer** is `{columns, rows, truncated, note, approximate}`, every
value as text:

- **stat**: one row, a column per metric (then the `previous_<name>` ones);
- **trend**: `day`, `series` when split, then the metric; a row per day
  (and series) that has rows, by day then series. Days without rows are
  absent, not zero, unless `fill` is `zero`. A trend of several metrics is
  long: `day`, `series` (each metric's name, so its `as` is the label) and
  `value`, a number, so none of its metrics is a `min` or `max` of a day or
  time; without `fill` each metric has a row only on the days its own
  `where` matched (either side's, for a ratio), in the metrics' order
  within a day;
- **breakdown**: a column per dimension, then per metric; the `limit`
  groups first in `order`, then the `Other` row;
- **retention**, **attributes**, **funnel**, **paths**: as above.

Limits: a distinct count over the range (`actors`, `users`, `groups`, an
attributes' `keys`' `values`) is exact up to 1,024 ids per group; past
that it is estimated, within about ±2%, and its column is named in
`approximate`. The `daily_*` metrics and a trend's per-day counts are
always exact. A query tracks at most 100,000 groups in at most 128 MiB of
memory: past either, or past `CONSOLE_QUERY_ROWS_MAX` rows (1,000 by
default), the answer is `truncated`, its untracked groups left out (of
`Other` and of a `share`'s partition too), and `note` says so: narrow the
range, add a filter or lower the limit. A stat, an unsplit trend or a
retention that needs more memory is refused as `invalid`, "the query needs
more memory than allowed; narrow the range or add filters". A query runs
under `CONSOLE_QUERY_TIMEOUT`.

A stat: visitors and views on the web last week, against the week before.

```json
{"project_id": 1, "from": "2026-09-07", "to": "2026-09-13", "query": {
  "kind": "stat", "table": "views", "compare": "previous",
  "where": [{"column": "kind", "op": "eq", "values": ["web"]}],
  "metrics": [{"op": "daily_sum", "of": "actors", "as": "visitors"}, {"op": "count", "as": "views"}]}}
```

A trend: signups per day, split by plan.

```json
{"project_id": 1, "query": {
  "kind": "trend", "table": "product", "series": "attr_plan",
  "where": [{"column": "event_name", "op": "eq", "values": ["signup"]}],
  "metrics": [{"op": "count"}]}}
```

A breakdown: the ten busiest paths by unique users, the rest as `Other`.

```json
{"project_id": 1, "from": "2026-09-01", "to": "2026-09-30", "query": {
  "kind": "breakdown", "table": "views", "dimensions": ["path"],
  "metrics": [{"op": "users"}, {"op": "count", "as": "views"}],
  "order": "users", "limit": 10, "other": true}}
```

An attributes: every value of every key the signups carried, per day, with
the reserved keys.

```json
{"project_id": 1, "from": "2026-09-01", "to": "2026-09-30", "query": {
  "kind": "attributes", "table": "product", "output": "values", "reserved": true,
  "dimensions": ["day", "event_name"],
  "where": [{"column": "event_name", "op": "eq", "values": ["signup"]}],
  "metrics": [{"op": "count"}, {"op": "actors"}, {"op": "groups"}]}}
```

An attributes' keys: the twenty busiest attributes of the web's product
events and measures, and `plan` however busy.

```json
{"project_id": 1, "query": {
  "kind": "attributes", "table": "events", "output": "keys", "limit": 20, "keep": ["plan"],
  "where": [{"column": "platform", "op": "eq", "values": ["web"]}]}}
```

A breakdown by columns the query defines: users per feature, cloud against
self-hosted, a feature being a group of events and a deployment the host.

```json
{"project_id": 1, "query": {
  "kind": "breakdown", "table": "product", "dimensions": ["def_feature", "def_deployment"],
  "define": [
    {"name": "def_feature", "cases": [
      {"label": "Apple Pay setup", "where": [{"op": "any_of", "any": [
        {"column": "event_name", "op": "prefix", "values": ["import_shortcut_"]},
        {"column": "event_name", "op": "prefix", "values": ["import_setup_"]}]}]},
      {"label": "Import rules", "where": [{"column": "event_name", "op": "prefix", "values": ["import_rule_"]}]}]},
    {"name": "def_deployment", "cases": [
      {"label": "Cloud", "where": [{"column": "host", "op": "eq", "values": ["app.example.com"]}]}],
     "else": "Self-hosted"}],
  "where": [{"column": "def_feature", "op": "is_set"}],
  "metrics": [{"op": "actors", "as": "users"}]}}
```

Paths: where the web's sessions went from the page they entered on, three
steps deep, the 30 busiest flows.

```json
{"project_id": 1, "query": {"kind": "paths", "depth": 3, "limit": 30,
  "where": [{"column": "kind", "op": "eq", "values": ["web"]}]}}
```

A funnel: of the users who started the setup in the range, how many
downloaded the shortcut and finished, each step after the one before it,
test builds left out.

```json
{"project_id": 1, "query": {
  "kind": "funnel", "table": "product", "by": "user", "sequence": true,
  "where": [{"op": "never", "by": "user", "where": [{"column": "app_version", "op": "eq", "values": ["dev"]}]}],
  "steps": [
    {"label": "Started setup", "where": [{"column": "event_name", "op": "prefix", "values": ["import_setup_"]}]},
    {"label": "Shortcut downloaded", "where": [{"column": "event_name", "op": "eq", "values": ["import_shortcut_download"]}]},
    {"label": "Setup complete", "where": [{"column": "event_name", "op": "eq", "values": ["import_setup_complete"]}]}]}}
```

A breakdown of measures: per page, the samples of LCP and the p75 of LCP
and CLS.

```json
{"project_id": 1, "query": {
  "kind": "breakdown", "table": "measures", "dimensions": ["path"], "limit": 50,
  "where": [{"column": "event_name", "op": "in", "values": ["$lcp", "$cls"]}],
  "metrics": [
    {"op": "count", "as": "samples", "where": [{"column": "event_name", "op": "eq", "values": ["$lcp"]}]},
    {"op": "percentile", "q": 0.75, "as": "lcp_p75", "round": 0, "where": [{"column": "event_name", "op": "eq", "values": ["$lcp"]}]},
    {"op": "percentile", "q": 0.75, "as": "cls_p75", "round": 3, "where": [{"column": "event_name", "op": "eq", "values": ["$cls"]}]}]}}
```

A retention curve: the signed-in users' cohorts of the last 30 days,
pooled, on the web only.

```json
{"project_id": 1, "query": {
  "kind": "retention", "output": "curve", "identified_by": "user",
  "where": [{"column": "kind", "op": "eq", "values": ["web"]}]}}
```
