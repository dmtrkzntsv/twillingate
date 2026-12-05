# twillingate

What an AI agent — or a person — needs to set up a project, get a site or app
sending data, and answer questions from what comes back. The MCP endpoint
serves this file verbatim as `docs://twillingate`.

Installing twillingate, configuring the collector, enabling the console
and backing up the database are the operator's job, in
[deployment.md](deployment.md).

- [What twillingate is](#what-twillingate-is)
- [Set up a project](#set-up-a-project)
- [Instrument a website](#instrument-a-website)
- [Collect form submissions](#collect-form-submissions)
- [Notifications](#notifications)
- [Alerts](#alerts)
- [The event model](#the-event-model)
- [The wire format](#the-wire-format)
- [Answer questions with the data](#answer-questions-with-the-data)

---

## What twillingate is

One Go binary, one SQLite file. It collects views (page views from websites,
screen views from apps and CLIs) and custom product events through one endpoint,
keeps them as files, and exposes them as dashboards at `/app/`, a
read-only SQL surface, and an API (MCP or HTTP). It is cookieless by default:
the served SDK's `anonymous` default writes nothing to a visitor's device
unless the tag declares consent, and then a visitor id (pseudonymous, never
a user) and its retry queue. The collector stores the identifiers it is sent;
a visitor who sends none is a hash of the connection under a key that rotates
at midnight.
IP addresses and User-Agent strings are never stored — the IP becomes a
country at ingest, the User-Agent is checked for crawlers, and both are then
discarded.

| Command | Does |
| --- | --- |
| `twillingate serve -ingest` | Ingestion: `POST /ingest/events`, `POST /ingest/forms/{name}`, the SDK at `/js/twillingate.js` (and its Web Vitals add-on at `/js/twillingate-vitals.js`), `/healthz` |
| `twillingate serve -console` | The console: MCP at `/mcp`, REST at `/api/`, the login, the dashboards at `/app/`, and shared widgets at `/share/` (public) |
| `twillingate serve` | Both, on one listener unless `CONSOLE_ADDR` says otherwise |
| `twillingate project`, `key`, `form`, `config` | Registry management |
| `twillingate migrate` | Applies schema migrations and exits |

Which of those run, and how, is the operator's choice — see [Configure the
collector](deployment.md#configure-the-collector).

---

## Set up a project

Projects live in a registry table, managed through the CLI or, over the API
(MCP or HTTP), through the management tools.

| Operation | CLI | MCP tool | Tool arguments |
| --- | --- | --- | --- |
| Create a project | `twillingate project create` | `create_project` | `{name, allowed_origins}`; `name` required; `skip_key: true` issues no first key; returns the new `project_id` |
| Change one | `twillingate project update` | `update_project` | `{project_id, …}`; merges, so an omitted field keeps its value and `allowed_origins: []` clears the list; `spam_filter` (`true` or `false`) turns the spam check of the project's new form submissions on or off (CLI: `-spam-filter` or `-spam-filter=false`; omitted keeps it) |
| List them | `twillingate project list` | `list_projects` | none; in the order you set, a new project last; each with `spam_filter` (`true` unless the project turned the spam check off) |
| Reorder them | `twillingate project move` | `move_project` | `{project_id, after}`; `after` is the project to follow, archived ones included, `0` puts it first. The console does the same by dragging a card on the Projects page or a project in the sidebar |
| Archive / restore | `twillingate project archive` / `restore` | `archive_project` / `restore_project` | `{project_id}` |
| Issue an ingest key | `twillingate key issue` | `issue_ingest_key` | `{project_id, label}`; returns the key **and** a paste-ready snippet |
| List keys | `twillingate key list` | `list_ingest_keys` | `{project_id}` |
| Disable / enable a key | `twillingate key disable` / `enable` | `disable_ingest_key` / `enable_ingest_key` | `{project_id, label}` |
| Read a project's monitors | `twillingate monitor list` | `list_monitors` | `{project_id}`; returns every eligible origin's monitor and the domains, see [Monitoring](#monitoring) |
| Change one | `twillingate monitor set` | `update_monitor` | `{project_id, origin, enabled, path, contains, redirect_to}`, `origin` required; merges, so an omitted field keeps its value, `path: ""` checks the root again, `contains: ""` clears the text and `redirect_to: ""` the redirect; returns the same as `list_monitors` |
| Check one now | `twillingate monitor check` | `check_monitor` | `{project_id, origin}`; asks for a check of all three and returns the same as `list_monitors` right away, see [Monitoring](#monitoring). `monitor check` waits for the result, up to twice `MONITOR_TIMEOUT` plus 20 s, and prints `last`; exit 1 if it did not finish or did not run |
| Rename an event | — | `rename_event` | `{project_id, family, from, to}`; `family` is `product` or `measures`; returns the rule. See [Event rules](#event-rules) |
| Merge an event into another | — | `merge_event` | `{project_id, family, from, to}`; returns what `rename_event` does |
| Block an event | — | `block_event` | `{project_id, family, name}` |
| List / remove event rules | — | `list_event_rules` / `remove_event_rule` | `{project_id}` / `{project_id, family, name}` |
| Rename an attribute | — | `rename_attribute` | `{project_id, from, to}`; custom keys only; returns the rule. See [Attribute rules](#attribute-rules) |
| Merge an attribute into another | — | `merge_attribute` | `{project_id, from, to}`; returns what `rename_attribute` does |
| Block an attribute | — | `block_attribute` | `{project_id, key}` |
| Remove an attribute rule | — | `remove_attribute_rule` | `{project_id, key}`; `list_attributes` shows each rule on the keys it touches |
| Get paste-ready setup | — | `integration_guide` | `{project_id, platform}` where platform is `web`, `spa`, `server` or `mobile`; returns the whole setup as markdown with the live key filled in. Reach for it before hand-assembling a snippet |

**Confirm the collector hostname before pasting.** Snippets use `INGEST_URL`,
but a collector can answer on several hostnames; ask which one this site uses
and change the snippet's `src`. The SDK posts to the origin it was loaded from.
There is no rename (`project update -name` is one) and no delete over the API —
deletion needs the CLI. Archiving is reversible with `restore_project`, but not
forever: the daily pass deletes an archived project, dashboard, widget, form,
form submission or alert (and, for a project, all its data; for an alert, its evaluations) once it has been archived longer than
`RETENTION_ARCHIVED_DAYS` (default 30; 0 keeps archived items forever).

```bash
twillingate project create -name "My App" \
  -origin https://myapp.com
twillingate project list                                 # id  name
twillingate project update -id 1 -origin https://myapp.com -origin https://www.myapp.com
twillingate project update -id 1 -clear-origins
twillingate project move -id 3 -after 1                  # 3 right after 1; -after 0: first
twillingate project archive -id 1                        # reversible: `project restore`
twillingate key issue -project-id 1 -label web
twillingate key list -project-id 1
twillingate key disable -project-id 1 -label ios-2025
```

`-origin` replaces the whole list rather than merging;
`-clear-origins` (or `allowed_origins: []`) empties the origins.

| Key | Meaning |
| --- | --- |
| `project_id` | Integer key assigned on create, never reissued after a delete. The `project_id` column on every stored row, the argument of every tool, route and CLI command, and the segment of every dashboard URL. Never transmitted by clients. |
| `name` | Display name. Required; free text, need not be unique; change it with `project update -name`. |
| `ingest_keys` | One or more `{key, label, disabled}` credentials. Required. |
| `allowed_origins` | Origins allowed to post for this project. `*` is a wildcard — `https://*.example.com` covers every subdomain, a bare `*` allows any origin. Add `tauri://localhost` or `app://.` for Electron/Tauri. |

### Attributes

A project declares no attributes. `product_attributes`, `measures` (by
`attr_key`) and the dashboards read the
[event files](#writing-sql-against-the-event-files), where every key the
events carried breaks down: each custom attribute key, and the reserved keys
`$platform`, `$os`, `$app_version`, `$app_locale`, `$kind`, `$browser`,
`$device`, `$browser_locale`, `$country` (the country ingest derives from the
connection's IP, never sent by a client), `$host`, `$path`, `$referrer`,
`$utm_source`, `$utm_medium`, `$utm_campaign`, `$os_version`,
`$browser_version` and `$device_model`, each read from its column. Nothing is
capped there and there is no `(other)` row. Sending a key is all it takes;
`create_project`, `update_project` and `project create`/`update` have no field
or flag for it, and `list_projects` answers none.

`list_attributes` lists the keys a project's events carried over a range,
with each key's events and distinct values; see [Attribute rules](#attribute-rules)
to rename, merge or block one.

### Ingest keys

A project needs at least one key, and the key identifies the project — no
payload carries a project field. Keys are **public by design**: they ship in
binaries and page source, so their job is revocation, not secrecy. To retire
one, add the replacement, ship clients, watch the old label fall to zero in the
per-minute `ingest summary` log line, then disable it. Disabling is reversible;
deleting the entry is the eventual cleanup.

`list_ingest_keys` answers one row per key: `project_id`, `label`, `key`,
`state` (`active` or `disabled`) and `snippet`, the key's install tag. When
the server has no collector address, the snippets carry a placeholder and the
answer adds a `note` saying so.

### Event rules

A project can rename an event, merge it into another, or block it. Rules cover
the `product` and `measures` families, per project: views and every `$` name
(`$page_view`, `$form_submit`, the Web Vitals) belong to the server and are
refused (`invalid`), as are an empty name and a rename or merge onto itself.
An unknown project or removing a rule that does not exist is `not_found`;
renaming onto a name that already has events, or renaming or merging onto a
blocked one, is `conflict`. A name has at most one rule: blocking a renamed
name replaces the rename, and renaming a blocked name replaces the block. Every
rule operation is audited.

A rule is applied on read: the event files keep every event as it was sent,
and every read of them (dashboards, `query`, the analytics tools) applies the
project's rules at once, history included. Ingest applies them too, so an
event sent after the rule is stored as the rule says. Nothing stored is
rewritten, and no rule operation waits on the size of the history.

`rename_event {project_id, family, from, to}` gives an event a name not in use
and returns the rule. Events sent later under `from`, by an app version still
in the field, are stored under `to`; they carry no warning. A name with no
stored events is accepted. Before writing the rule, the rename looks in the
event files for an event of `to` in the project's whole history, read through
the rules as they stand: if there is one, the rename is refused, merge
instead. So a name only a rule fills counts too: once `A` is renamed to `B`,
renaming `C` to `B` is refused and merging `C` into `B` is not. If the files
cannot be read (the engine is down or the look-up times out), the rename fails
with a server error and nothing is written.

`merge_event {project_id, family, from, to}` does the same onto an event that
may already have events, and answers the same, without looking in the files.
Every read counts both names' events under `to`, so unique users and groups
over merged days are exact.

- **Chains and renaming back.** Renaming or merging B into C retargets every
  rule `A → B` to `A → C`, so a rule's target is never another rule's source.
  Renaming `B` to `A` while `A → B` exists deletes that rule first, so `A` is
  no longer mapped away. Renaming or merging onto a name that is itself
  renamed to a third one (`B → X`, then `C` into `B`) is `conflict`: rename
  into `X`, or remove that rule first.
- **Never onto a blocked name.** Neither a rename nor a merge drops what it
  moves: to stop receiving an event, block it.
- **Widget SQL is not rewritten.** A widget or `query` that names the old event
  finds nothing from the rename on; edit it.

`block_event {project_id, family, name}` stops storing an event:

- Ingest accepts the event and drops it, so a client sees `2xx` and does not
  retry, and the response carries a [warning](#responses-and-retry). Blocking
  `B` also drops events renamed to `B`.
- Every read of the event files leaves the name's stored events out, history
  included, from the moment the block is written.
- Nothing is deleted: the stored events stay in the files until their month
  leaves `RETENTION_DAYS`.
- Events queued in the seconds before the block commits may still be stored.

`remove_event_rule {project_id, family, name}` deletes the rule for `name`, and
reads stop applying it. Events stored before a rename or merge read under
their own name again; those ingest stored under the target while the rule held
stay there. A removed block shows the name's stored events again, and new ones
are stored; those sent while it was blocked were dropped and stay gone.
`list_event_rules {project_id}` answers `rules`, each `{family, name, action,
to, created_at}` with `action` `rename` (left by a rename or a merge) or
`block`, and no `to` for a block.

The console lists a project's event names for these tools under Settings →
Events, from `GET /api/projects/{project_id}/event-names`, a route with no MCP tool
(`product_events` and `measures` answer agents). It lists the busiest 200 names
in the range and leaves out `$` names, which take no rule. Each rule shows on
its event there: a blocked event is marked, and listed even with nothing in the
range; the names renamed to an event show under it as its aliases. Adding an
alias is `merge_event` from the alias to the event.

### Attribute rules

A project can rename an attribute key, merge it into another, or block it.
Rules cover the custom keys of the `product` and `measures` families, per
project, on both sides of a rule: an empty key, a `$` key (a typed column, not
a key of `attributes`), a key containing `"` and one longer than ingest's key
limit ([Limits](#limits)) are refused (`invalid`), as is a rename or merge onto
itself. Views keep their attributes as sent. An unknown
project or removing a rule that does not exist is `not_found`; renaming onto a
key that already has data, or renaming or merging onto a blocked one, is
`conflict`. A key has at most one rule: blocking a renamed key replaces the
rename, and renaming a blocked key replaces the block. Every rule operation is
audited.

A rule is applied on read, as an event rule is: the event files keep every
event as it was sent, and every read of them applies the project's attribute
rules at once, history included. Ingest applies them too. Nothing stored is
rewritten.

`rename_attribute {project_id, from, to}` gives a key a name not in use and
returns the rule:

- **Reads** of the project's product and measures events show `from`'s
  values under `to`, history included, and `from` reads as absent. Where an
  event carries both, **the target wins**: `to`'s value is kept.
- **Later events** sent with `from`, by an app version still in the field, are
  stored with `to`, with no warning. The target wins there too: an event that
  sends both keeps `to`'s value, and of several keys renamed to one target
  that arrive without it, the first in key order wins.

A key with no stored values is accepted. Before writing the rule, the rename
looks in the event files for a value of `to` in the project's whole history,
read through the rules as they stand: if there is one, the rename is refused,
merge instead. A key only a rule fills counts too, as for events. If the
files cannot be read, the rename fails with a server error and nothing is
written.

`merge_attribute {project_id, from, to}` does the same onto a key that may
already have values, and answers the same, without looking in the files.
`from` needs no values: that is how an alias is added for an app version not
yet shipped.

- **Chains and renaming back.** Renaming or merging B into C retargets every
  rule `A → B` to `A → C`, so a rule's target is never another rule's source.
  Renaming `B` to `A` while `A → B` exists deletes that rule first, so `A` is
  no longer mapped away. Renaming or merging onto a key that is itself
  renamed to a third one is `conflict`: rename into that one, or remove its
  rule first.
- **Never onto a blocked key.** Neither a rename nor a merge drops what it
  moves: to stop receiving a key, block it.
- **Widget SQL is not rewritten.** A widget or `query` that names the old key
  (`attr_old`) finds nothing from the rename on; edit it.

`block_attribute {project_id, key}` strips a key from events, never the
events:

- Ingest stores the event without the key, and the response carries a
  [warning](#responses-and-retry), once per key per batch, on the first event
  that carried it. Blocking `B` also strips keys renamed to `B`.
- Every read of the event files hides the key's stored values, history
  included, so `list_attributes` lists it as not received. Nothing is
  deleted: the files keep the values until their month leaves
  `RETENTION_DAYS`.

`remove_attribute_rule {project_id, key}` deletes the rule for `key`, and
reads stop applying it. Events stored before a rename or merge show the key as
sent again; those ingest stored with the target while the rule held keep it. A
removed block shows the key's stored values again, and new ones are stored;
events stored while it was blocked stay without it.

`list_attributes` shows each rule on the keys it touches, so every rule can be
found there: a blocked key is marked `blocked`; the keys renamed or merged into
a key are its `aliases`, and a key renamed away is listed only there. Both a
blocked key and a key with aliases are listed even with nothing in the range.

### Monitoring

A project can have an availability monitor on each of its sites: the server
itself fetches the origin and records whether it answered. The results land in
the event files beside the site's own events, so a drop in conversions can be
lined up with an outage in the same [structured queries](#structured-queries)
and dashboards.

`MONITOR_INTERVAL` (a per-install setting, default 120 seconds;
[deployment.md](deployment.md#configure-the-collector)) is the time between a
project's availability checks: **one per interval, however many monitors it
has**. Its enabled monitors take turns in origin order, so five of them are each
checked every 10 minutes at the default. `list_monitors` answers the real
frequency of each as `check_every_seconds`. A site that hangs delays no other
project, and takes only its own turn. A monitor whose check is still running
skips its turn, and so does one that finds all 16 workers busy. "Check now" and
the daily certificate and domain reads stay outside the rotation.
`MONITOR_DISABLED=true` stops all of it: nothing runs and no row is written,
monitors can still be edited, and `check_monitor` is refused.

An origin has a monitor when it is one of the project's `allowed_origins`, an
exact `http://` or `https://` one: no wildcard, no bare `*`, no `tauri://` or
`app://`. A non-default port is allowed as listed. Anything but an origin
(`https://myapp.com/status`) is refused rather than cut down to one: a page
other than the root is the monitor's `path`. Each has four settings: `enabled`;
an optional `path`, the page the check requests on the origin instead of its
root, such as a service's health endpoint (`/healthz`, `/api/status?deep=1`):
it starts with a single `/`, may carry a query, has no `#`, backslash, space or
control character, and is at most 500 characters (`""` or `/` is the root); an
optional `contains`, a text of at most 200 characters
the page must contain (case-sensitive, in the first 1 MB of the body); and an
optional `redirect_to`, another of the project's monitor origins the check must
end up at, such as `https://example.com` on the monitor of
`https://www.example.com`. `""` clears any of the three. The certificate and
domain readings are the origin's, whatever the `path`. With `redirect_to`, the site is up
only when its redirects end at that origin and it answers there; one that
answers on its own origin, or ends elsewhere, is down with `reason` `redirect`.
`contains` then applies to the page at the end. An origin removed from
`allowed_origins` stays the `redirect_to` of the monitors naming it; their
checks fail with `redirect` unless another entry, a wildcard included, still
covers it, since the hop to it is then off the project's origins. `list_monitors` reads every eligible origin, one with no settings as off.
Removing an origin from `allowed_origins` removes its monitor (audited
`monitor.remove`), and the domain reading no other monitor uses.

```bash
twillingate monitor list -project-id 1
twillingate monitor set -project-id 1 -origin https://myapp.com -enable -contains "Sign in"
twillingate monitor set -project-id 1 -origin https://www.myapp.com -enable -redirect-to https://myapp.com
twillingate monitor set -project-id 1 -origin https://api.myapp.com -enable -path /healthz -contains '"status":"ok"'
twillingate monitor set -project-id 1 -origin https://myapp.com -disable
twillingate monitor check -project-id 1 -origin https://myapp.com
```

**What is checked.** One `GET` of the origin's root (`https://host/`), or of its
`path` when it has one (`https://host/healthz`), nothing else, with a limit of `MONITOR_TIMEOUT` seconds (default 5) and no
retries; each check is one row. The site is up when the final status is 2xx and,
with `contains`, the text is on the page; with `redirect_to`, that final answer
came from that origin. The request sends no cookies and
identifies itself as
`User-Agent: twillingate-monitor/<version> (+https://github.com/dmtrkzntsv/twillingate)`.

- **Redirects** are followed, but every hop must match the project's
  `allowed_origins` (wildcard patterns count, and an exact origin however it is
  spelled there; a bare `*` does not). A redirect
  anywhere else is not followed and fails with `reason` `redirect`, the target
  in `error`: a project listing only `https://example.com` whose site redirects
  to `https://www.example.com` reads as down until it adds the `www` origin.
  Up to 5 hops are followed; a 6th is not requested and fails with `redirect`
  (`too many redirects`). A chain of 3 or more is only a warning: the check
  stays up, and Settings → Domains, under Monitoring, says the site
  redirects that many times before answering, which slows every visit.
- **Private addresses** are refused on every install: an origin or redirect hop
  that resolves to a loopback, private, link-local, CGNAT, multicast, 6to4 or unspecified address
  fails with `blocked`, checked when the connection is made. A site reachable
  only on a LAN cannot be monitored.
- **An `http://` origin** is checked over plain HTTP and has no certificate
  check: its daily `cert` row has no value, so Certificates shows it blank. Its
  domain check still runs.

**The `checks` table.** Every check is a row of the `checks` family in the
project's event files, read through the `checks` table, in structured queries
(`table: "checks"`, see [Structured queries](#structured-queries)) and in SQL
alike, and left out of `limits`'
`events_30d`, `events` and everything that counts the site's own traffic: `usage`
reports them as `checks`, apart from the traffic counts, every row of the table.
They count toward no event total the console shows, and still take disk, about
21,600 small `uptime` rows a month per project at the default interval, however
many monitors it has.

| Row | Written | `value` | Attributes |
| --- | --- | --- | --- |
| `uptime` | every check | response time in milliseconds, to the end of the body or to the failure | `origin`; `up` (`1` or `0`); `status`, the final HTTP status, absent without a response; `reason` and `error` when down; `redirects`, the redirect hops followed (`"0"` when none; on a failed check, the count reached) |
| `cert` | once a day per origin and when the monitor is enabled, when a certificate was read (verified or not), and on an `http://` origin, which has none | whole days left, absent on an `http://` origin | `origin`; `expires` (`YYYY-MM-DD`), `issuer`, `valid` (`1` or `0`), `error`, why it did not verify; only `origin` on an `http://` origin |
| `domain` | once a day per main domain of the project (the registrable domain of the public suffix list: `shop.example.com` and `example.com` share one lookup and one date), and as soon as an enabled monitor's has no fresh reading | calendar days (UTC) until the registration expires, 0 on the day itself, absent when unknown | `domain`; `expires` (`YYYY-MM-DD`) |

The domain's expiry is read over RDAP; a top-level domain with no RDAP service,
or an answer without an expiration, reads as unknown, which is not a failure;
so does a host under a private suffix of the public suffix list, such as
`x.github.io`. A lookup that fails (the RDAP server down or slow) keeps the last
reading and is tried again an hour later. So does a certificate that could not
be read at all (the site unreachable, the handshake failed): the last date
stands, no row is written, it is tried again an hour later, and `cert.error`
says why meanwhile. A certificate that was read but does not verify is a
reading, with `valid` `0`. Enabling a disabled monitor reads its certificate
again at its next slot, the known date kept until then. These daily reads
run on a small pool of their own (4 at once across the server), so however many
there are they do not delay an availability check.

`list_monitors` returns `interval_seconds` (`MONITOR_INTERVAL`, the time
between the project's checks), `timeout_seconds` (`MONITOR_TIMEOUT`), `paused` (`MONITOR_DISABLED`:
monitoring is off on this install), `monitors`, one per eligible origin in the project's order,
and `domains`, the main domains of the enabled monitors, by name. A monitor has
`origin`, `enabled`, `check_every_seconds` (how often it is really checked:
`interval_seconds` times the project's enabled monitors, 0 when off, the project is archived or monitoring is paused), `path` (empty for the root), `contains`, `redirect_to`, its last certificate reading in `cert`
(`expires_at`, `issuer`, `valid`, `error`, `checked_at`), `redirects`, the hops the
last check that got an answer followed (a check that got no response, such as a
refused connection or a timeout before any answer, leaves it as it was), the
latest availability check, scheduled or manual, in `last` (`checked_at`, empty
before the first, `up`, `status`, `reason`, `error` and `ms`), and `check` below.
A domain has `domain`, `origins`, the enabled monitors' on it,
`expires_at` and `checked_at`. `twillingate monitor list` prints them, `redirects`
when above 0 and `last` once there is one.

**Checking now.** `check_monitor` (`twillingate monitor check`, or Check now
under Monitoring in Settings → Domains) asks for one check of an origin's three
readings outside the schedule: its availability, its certificate and its main domain, whatever the
daily readings' age, with the same `MONITOR_TIMEOUT`. The server starts it within
about a second and writes the rows as usual; a certificate or RDAP read that fails
keeps the last date as usual. It moves no slot, and the monitor's own slot
is skipped while it runs. The call returns before the check ran: poll
`list_monitors` until that monitor's `check.finished_at` (`check` is only
`requested_at` and `finished_at`) is not empty and at or past `check.requested_at`
(it is empty while the check runs, and `last` still holds the previous result
until then), then read the result in `last`. A monitor that is not on is refused, and so is a request while one
is pending on it or within 60 seconds of its last one, whatever the interval: this
protects the site and the registries. A request not served within 2 minutes
(the server was down) finishes with `last` untouched, so `last.checked_at` stays
before `check.requested_at`, which is how a check that did not run reads; so does
one cut short by the server stopping, and one still pending when its monitor is
turned off or its project archived. Only the server's runner
serves requests, so `monitor check` needs it up. It waits as long as the longest
check, twice `MONITOR_TIMEOUT` plus 20 seconds, then exits 1, saying the check is
still running, or, for a request over 2 minutes old, asking whether the server is
up. Each request is audited as `monitor.check`.

An `error` about the network is short fixed text, which names nothing of the
server's own (`no such host`, `DNS lookup failed`, `connection refused`,
`connection failed`, `TLS handshake failed`, `no complete answer in time`).

`reason` is a closed vocabulary, on every failed `uptime` row:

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

The collector serves its own SDK at `/js/twillingate.js`, compiled from the
TypeScript in `sdk/` and embedded in the binary. The served file carries the
collector's origin, so nothing but the key is configured. Load it as a tag or
inject the same tag from code; bundling the module is not supported.

### Snippet mode

```html
<script defer src="https://twillingate.example.com/js/twillingate.js"
        data-key="ak_9f3c…"></script>
```

`twillingate key issue -project-id <id> -label <label>` prints this snippet
ready to paste, with `src` on `INGEST_URL`; the served copy posts back to
whichever hostname loaded it.

| Attribute | `init()` option | Meaning |
| --- | --- | --- |
| `data-key` | `key` | The project's ingest key. Required to auto-init; without it the tag loads dormant for `init()` from code. Public by design. |
| `data-identity` | `identity` | `anonymous` (default) or `identified`. Decides what the instance **sends**: anonymous never sends `$user_id` or `$user_name`, and `identify()` is inert; with [consent](#consent-and-storage) it keeps a visitor id and sends it as `$install_id` (pseudonymous). identified sends the user and a declared install id and, with consent, persists the visitor id, user and group. |
| `data-auto="off"` | `autoPageviews` | Disable automatic pageviews; drive them with `twillingate.page()`. Both default on. |
| `data-mask-url` | `maskUrl` | Rewrite the URL before it is sent. See [Masking](#masking-urls). |
| `data-routing` | `routing` | `history` (default) or `hash`. See [Routing](#routing). |
| `data-kind` | `kind` | What this client is: `web` (default), `app`, `cli`, or any short lower-case token. Anything but `web` switches automatic tracking from `$page_view` to `$screen_view` (the route path becomes the screen) and exempts the client from the server's crawler filter. |
| `data-consent` | `consent` | May this instance keep anything on the device. `false` (default): nothing is read from or written to storage. `true`, or the name of a global variable or function a consent manager maintains, unlocks it. See [Consent and storage](#consent-and-storage). |
| `data-vitals` | `vitals` | Sample rate for [Web Vitals](#web-vitals), in `[0.0001, 1]`: `1` measures every page load, `0.2` one in five. Absent (or anything outside the range) = off. |
| `data-instance` | `create(name)` | Register this tag's instance as `twillingate.get(name)` instead of as the default instance. See [Two projects on one page](#two-projects-on-one-page). |

Every `data-*` has an `init()` equivalent except `data-instance`, which maps to
`create()`'s name; the reverse does not hold — `flushInterval`, `platform`,
`appVersion`, `appLocale`, `autoAttributes`, `storage`, `taggedEvents`, `optOut` and `debug` are code-only
options with no `data-*` form, and identity is set from code (`identify`,
`group`, `installId`), never in markup. Views are automatic, including on
`history.pushState` and `popstate`; elements carrying `data-twillingate-event`
are tracked on click or submit, and a `<form data-twillingate-form>` is sent as
a [form submission](#tagged-forms). Include each tag once: a duplicate with the
same `data-key` or with none is ignored with a warning, one with a different
key replaces the default instance, also with a warning, and a second project
uses `data-instance`. The collector also serves `/js/plausible-shim.js`, which fires
events from Plausible's `plausible-event-*` classes — see
[docs/plausible/](plausible/).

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

```js
const et = twillingate.create("econumo");   // dormant until init()
et.identify(userHash); et.group(workspaceId);
et.init({ key: "ak_econumo…", identity: "identified", autoPageviews: false });
```

```js
twillingate.measure("checkout_api", 340, "time", { endpoint: "/api/checkout" });
```

### Runtime API

| Call | Meaning |
| --- | --- |
| `init(opts)` | Start the instance with the options above. Returns the instance. |
| `page(arg?, attrs?)` | `$page_view`. No argument records the current page; a string records that path, with no campaign parameters; an object is extra attributes for the current page. `page(fn)` still registers a pageview listener, with a deprecation warning. |
| `onPage(fn)` | A pageview listener, automatic pageviews included. See [Listeners](#listeners). |
| `onEvent(fn)` | Runs for every event, after `onPage` has finished with a pageview. Receives `{ name, attributes }`; return attributes to merge, `false` to drop the event, anything else to observe. A listener that throws drops the event with a warning. |
| `screen(name, attrs?)` | An explicit `$screen_view`, on any kind. |
| `track(name, attrs?)` | An opt-in product event. Don't `$`-prefix your own names. A view name (`$page_view`, `$pageview`, `$screen_view`) sends nothing (logged with `debug`): views go through `page()` and `screen()`. |
| `measure(name, value, measure, attrs?)` | Records a measure: `value` is a number from 0 to 1e15, `measure` is `"time"` (ms), `"size"` (bytes) or `"number"`; invalid calls are dropped (logged with `debug`). |
| `attrs(obj)` | Default attributes under every event. Successive calls merge; `attrs(null)` clears. |
| `identify(user, name?)` | Sets `$user_id` and the optional `$user_name`. Inert on an anonymous instance, with one warning; persisted on an identified instance with consent. Events already sent stay unattributed. |
| `group(id, name?)` | Sets `$group_id` and the optional `$group_name` in every mode; persisted with consent on an identified instance. |
| `installId(id?)` | The stable per-install id an app supplies as `$install_id`. With no argument returns what would be sent: the declared id (identified only), else the visitor id kept with consent, else `null`. Setting one is inert on an anonymous instance. |
| `reset()` | **Required on logout.** Clears user, group, names, the visitor id and the retry queue. |
| `flush()` | Force-send the queue. |
| `consent(granted?)` | `true` / `false` pins storage consent over whatever was declared, `null` hands control back, no argument reads it. See [Consent and storage](#consent-and-storage). |
| `optOut(flag?)` | `true` writes `twillingate_ignore`, `false` clears it, no argument reads. Returns the effective state, the `optOut` callback included. |
| `debug(flag?)` | `true` writes `twillingate_debug`, `false` clears it, no argument reads. Returns the effective state. See [Debugging](#debugging). |
| `submitForm(name, fields)` | Send a submission to the project's form `name`. `fields` is a flat object, a `FormData` or a `<form>`; in an object, `$`-prefixed keys and values that are not a string, number or boolean are skipped, as `$` names and files are for a form; resolves to `{ id }`, rejects on a `4xx` or once the retries run out (also for a name outside `^[a-z0-9_-]{1,64}$`, without a request). It neither navigates nor sets the hash. See [Tagged forms](#tagged-forms). |
| `twillingate.create(name, opts?)` | A second instance; with options it also initialises it. See [Two projects on one page](#two-projects-on-one-page). |
| `twillingate.get(name?)` | Look an instance up from anywhere; no name is the default instance. |
| `util.maskIds(value, opts?)` | Mask ids in a path or URL. See [Masking](#masking-urls). |
| `util.withQuery(path, url, keys)` | Append allowlisted query parameters, sorted. See [Routing](#routing). |
| `detectOS()`, `detectBrowser()`, `detectDevice()` | Read the environment this client would report. See [Detection](#detection). |

**Precedence**: SDK-derived values (`$host`, `$path`, `$referrer` and campaign
parameters on views; the page's `$host` and `$path`, or `$screen` on a non-web
kind, on product events), then
`attrs()` defaults, then the call's attributes, then listener returns in
registration order. Later layers win, and a `null` drops the key wherever it
came from: `twillingate.attrs({ $host: "selfhosted_ab12", $referrer: null })`
sends that host and no referrer. A batch attribute (`$os`, `$browser`, display
size, …) set to `null` is sent as `null` on the event, which the collector reads as not
sent. A `null` on a `$` prefix drops the family: `$utm: null` drops
`$utm_source`, `$utm_medium` and `$utm_campaign`, and `$browser: null` drops
`$browser`, `$browser_version` and `$browser_locale`. A later layer's
explicit value still beats an earlier family `null`. `autoAttributes: false`
sends none of the derived values except what a view needs to exist (`$host`
and `$path`, or `$screen`), plus `$kind`, `$platform` for the web kind,
`$consent` and identity. A product event carries the location of the last
view this instance sent — after `maskUrl`, any `onPage` redaction and any
`onEvent` rewrite; a view an `onEvent` listener drops is not remembered — so
a recipe that redacts a pageview's path (`/account/12` → `/account/[id]`)
redacts product events the same way; before the first view,
it carries a `maskUrl`-derived location only when no `onPage` listener is
registered.

### Two projects on one page

`window.twillingate` is the default instance and a factory. `create(name,
opts?)` builds a second instance, prefixes its storage keys with the name
(`et_visitor`, `et_user`, `et_queue`, …), registers it and, with options,
initialises it. A name already registered returns the existing instance, warning
if options are passed; names must match `^[a-z][a-z0-9_]{0,15}$` and no
`window.<name>` is created.

```js
const et = twillingate.create("et", { key: "ak_app…", identity: "identified" });
twillingate.get("et").track("export");
```

A tag can do the same, with or without `data-key`.

```html
<script defer src="https://twillingate.example.com/js/twillingate.js"
        data-key="ak_web…"></script>
<script defer src="https://twillingate.example.com/js/twillingate.js"
        data-key="ak_app…" data-instance="et" data-auto="off"></script>
```

Browser hooks install once whatever the instance count: one `pushState` patch,
one set of `popstate`, `hashchange`, `online`, `pagehide`, `visibilitychange`
and tagged-element listeners. Each instance applies its own settings —
`autoPageviews` off ignores navigations, history routing ignores `hashchange`,
`taggedEvents` off ignores markup. `twillingate_ignore` and `twillingate_debug`
stay global and unprefixed.

### Consent and storage

`consent` answers one question: may this instance keep anything on the device.
Default `false`: records live in memory, nothing is read or written except the
`twillingate_ignore` and `twillingate_debug` flags, anything an earlier session
stored under this instance's keys is deleted, and a failed batch is retried from
memory (on `online`, once more via `sendBeacon` when the page hides or unloads)
and lost if the tab closes first. With consent any instance persists a visitor
id in `twillingate_visitor` (or `<instance>_visitor`) and sends it as
`$install_id`, so a returning visitor's visits connect (and a form submission
finds its source across days); an `identified` instance also persists the user
and group, and any instance the retry queue. An `anonymous` instance with
consent is pseudonymous: it never sends a user, and its visitor id names no
one.

| `data-consent` / `consent` | Meaning |
| --- | --- |
| absent, `""`, `false`, `"false"` | no consent — the default |
| `true`, `"true"` | consent given |
| a function, or a string naming one on `window` | called whenever consent is consulted; the return value is coerced to a boolean |
| a string naming a non-function global | read whenever consent is consulted, so a variable the consent manager flips is picked up live |

A name resolving to nothing, or a function that throws, fails closed with a
console warning. Consent is consulted at every storage decision, never cached:
flipping to true writes the waiting memory queue to storage and starts
persisting identity, flipping to false deletes every key the instance owns.

Every batch carries `$consent` — `1` or `0`, the answer in force when it was
sent — in both identity modes, so the `consent` breakdown (`given`, `none`,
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

The SDK does not decide where analytics runs — `localhost`, `file://` and
automated browsers are tracked like anything else; keep development traffic out
with `optOut`, and opt a device out with `twillingate.optOut(true)` or
`localStorage.twillingate_ignore = "true"`.

### Detection

```js
twillingate.detectOS();       // { os: "ipados", osVersion: "17.2", osName: "iPadOS 17.2" }
twillingate.detectBrowser();  // { browser: "brave", browserVersion: "126" }
twillingate.detectDevice();   // { device: "tablet" }
```

The SDK detects these on the client and sends them on every batch — `$os`,
`$browser` and `$device` always, `$os_version`, `$os_name` and
`$browser_version` when determinable — and detection is the only source, with no
override. iPadOS in desktop mode and Brave are the two cases a User-Agent cannot
tell apart; Windows 11 and true macOS versions come from
`navigator.userAgentData.getHighEntropyValues`, started at `init()` and read at
flush. Each function takes an optional `ClientSignals` (`userAgent`, `platform`,
`maxTouchPoints`, `brave`, `brands`, `uaPlatform`, `mobile`, `platformVersion`)
and then consults only what it contains. `other` means a User-Agent naming
nothing on the list, `unknown` means no User-Agent at all, and `watchos`,
`visionos` and `wearable` are never returned. `$platform` is never detected: it
is the option, or `web` while `kind` is `web`, or absent.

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
`console.warn`.

```js
twillingate.util.maskIds(value, opts?)      // uuid + ulid by default; { numeric, hex } opt-in
twillingate.util.withQuery(path, url, keys) // allowlisted query params, sorted
```

`maskIds` is segment-by-segment and URL-aware, masking path and hash segments
and never the host; numeric is opt-in because `/2024/annual-report` is a real
path, and `hex` covers 24+ character blobs.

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
  warning. In snippet mode with a key `init()` runs when the tag executes — use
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
instead of being submitted. The same capture-phase listener that serves
`data-twillingate-event` hands it to the first ready instance, which posts the
form's fields as JSON; only then is `preventDefault()` called, so with no
ready instance (none initialised yet, or retired) the browser submits the form
itself, to its `action` if it has one; a form carrying both attributes is a form submission only, and a
tagged form tracks no event of its own (the server's `$form_submit` is the
conversion once the form is approved). `taggedEvents: false` does not turn it
off. The SDK reads the form like the browser would: a `File` entry and every
name starting with `$` are left out, and a repeated name is joined with `", "`.
The body carries a fresh `id`, the page's `$host` and `$path` (as the
instance's `maskUrl` and routing have it for events), `$user_id` on an
identified instance, and `$install_id` whenever the instance sends one
(identified, or anonymous with consent), as events carry them. An opted-out visitor
(`optOut`, `twillingate_ignore`) still sends the submission, which they asked
for, without those two keys.

While the request is in flight the form has `aria-busy="true"` and a second
submit is ignored. Delivery is `fetch` to `/ingest/forms/{name}?key=…` (the
key in the URL as well as the body, so the collector checks it before reading
the body and a `413` or `400` reaches the page as that status) as
`text/plain` so it needs no preflight, with `keepalive` unless the body is 60 000 bytes or more (browsers
refuse a larger keepalive body), and retries a network error or a `5xx` at 1, 5 and
25 seconds with the same `id`, which the collector stores once. A `4xx`
(a closed or archived form, a draft past its window, a refused origin or key)
is an error at once. The retries live in memory only: **a submission is never
written to the storage driver**, whatever the consent, and a visitor who
closes the page before delivery loses it. The one thing an identified instance
with consent may still store is its visitor id, created the way any event
flush creates it: identity bookkeeping, never submission data.

On the outcome:

- A `$redirect` field (a hidden input with an `http(s)` URL; it is read for
  this and never sent) sends the visitor there, `location.assign`, with the
  fragment `#twillingate-form-success-{name}` or `#twillingate-form-error-{name}`
  replacing the URL's own. A `$redirect` that is not `http(s)` is ignored.
- Without one the visitor stays: on success the form is reset, and in both
  cases `location.hash` is set to the same fragment. One `:target` element per
  outcome, as above, is the thank-you note, shared with the no-JavaScript path
  of [Form submissions](#form-submissions), which gives the form an `action`
  for pages where the SDK did not load. A server with ingest disabled
  (`INGEST_DISABLED`) answers that no-JavaScript post with a plain `429`
  directly, never a redirect, so the visitor sees the collector's plain error
  instead of returning to the site; through the SDK the `429` is an error at
  once, like any other `4xx`.
- Either way a `twillingate:form` `CustomEvent` is dispatched on the form
  (it bubbles), with `detail: { name, status, id }`: `status` is `"success"` or
  `"error"`, `id` the submission's id (empty when the name was invalid and
  nothing was sent).

```js
document.addEventListener("twillingate:form", (e) => {
  if (e.detail.status === "success") console.log("sent", e.detail.name, e.detail.id);
});
```

With several instances on a page only the first one registered (normally the
script tag's own) sends a tagged form; every instance sending it would store
the submission once each. From code, `twillingate.submitForm("contact", { email,
message })` (or a `FormData` or a form element) sends the same submission and
resolves to `{ id }`.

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
after which the page sends every vital it produces, or none, so a sampled page
is complete. Two instances on one page each have their own rate and draw.

The numbers come from Google's [`web-vitals`](https://github.com/GoogleChrome/web-vitals)
package, in a second script the collector serves at `/js/twillingate-vitals.js`
(≈3.9 KB gzip, Apache-2.0). The SDK loads it from the same origin only when an
instance enables vitals, once per page however many do, so a site without
vitals downloads nothing more. FCP and TTFB are queued as soon as they are
known; LCP, CLS and INP arrive when the page is hidden (a tab switch, a
navigation, a close), and a vital reported then goes out at once through
`sendBeacon` rather than waiting for the timer. Each vital is sent once per
page load, with its value at the first time the page is hidden; INP and CLS
growth after that (a tab switch and return) is not sent. A page restored from
the back/forward cache reports its vitals again.

Storage: `data-vitals="1"` adds up to five raw rows to every page view, so a
busy site should sample (`0.1` to `0.2` is plenty for stable percentiles).
Vitals from a crawler User-Agent (Lighthouse, headless Chrome) are dropped,
as its views are.

### Transport

Events queue for up to 10s and flush as one batch: on the timer, once 20 events
accumulate, on `flush()`, and on page unload (`pagehide` / `visibilitychange`
via `sendBeacon`, the key in the JSON body because beacons cannot set headers).
Every event carries a UUID, a client timestamp and its `family` — `views` for
`page()`/`screen()`, `product` for `track()` and tagged elements, `measures`
for `measure()` — sent explicitly, never left for the collector to infer.
The environment (`$os`,
`$browser`, display size, …) goes once per batch, and any attribute every event
in a batch carries with the same value (usually the `attrs()` defaults and
`$host`) is moved up to the batch too; the collector lays batch attributes
under each event's, so what it stores is the same and only the body shrinks. A batch that fails (network
down, 5xx) is kept for retry — in memory, or with
[consent](#consent-and-storage) in a bounded stored queue (`twillingate_queue`
or `<instance>_queue`, 50 batches) — and replays on `online`, once more via
`sendBeacon` on unload, and from storage on the next load. Replays dedupe
server-side by event id; a 4xx drops the batch instead. A batch `sendBeacon`
accepted stays stored, since an accepted beacon can still be lost, and
replays only while its oldest event is under 20 hours old: past the server's
late window a copy would [clamp](#timestamps-and-idempotency) to another day
and count twice, so an older one is dropped.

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
The endpoint, its two body styles, the context keys, the checks and the
redirect back are in [Form submissions](#form-submissions); this is what
happens to a form afterwards. **Submissions hold personal data** (what
visitors typed): custom SQL, `query` and widgets never read them, only the
tools below do.

1. **Point the form at the collector.** A plain HTML form posts to
   `https://t.example.com/ingest/forms/{name}?key=ak_…`, the SDK sends a
   [tagged form](#tagged-forms), a backend posts JSON there. The page picks the name (`^[a-z0-9_-]{1,64}$`); the first
   submission creates the form, unless `create_form` made it up front.
2. **It starts as a draft.** A draft keeps every field it is sent and
   accepts submissions for `RETENTION_FORMS_DRAFT_DAYS` (default 7), after which the
   daily pass archives it. Its submissions **never count as conversions**,
   not even once the form is approved. `list_forms` shows its `fields`, every
   name submissions sent.

   Or skip the draft: `create_form {project_id, name, purpose,
   expected_fields, return_url}` creates the form before anything is sent
   to it, already approved, as if approved in step 3.
3. **Approve it** with the fields to keep: `approve_form {project_id, name,
   expected_fields}`. From then on a field outside the list is dropped on
   arrival, and every submission writes a `$form_submit` product event about
   a minute after it arrives, with the attribute `form` (the form's name):
   count conversions with `product_events`, and per form with
   `product_attributes`, which breaks `form` down like every key the events
   carried, without a declaration. The event carries what is known about
   the visitor (the page, the visit's referrer and UTMs, its session and
   environment), so `$utm_source`, `$path` and the rest break conversions
   down by campaign and page too.
4. **Settle it** with `update_form`: a `purpose`; a `return_url` (where a
   plain form sends the visitor back without `$redirect`, an allowed target
   as for the redirect); `closes_at`, after which submissions are refused
   (`null` reopens; approving never reopens); and the approved form's
   `expected_fields`. A field the page starts sending later joins `fields`
   but is dropped until it is in `expected_fields`; `add_fields` records a
   field before anything sends it, and an approved form keeps it.
   `notify_submissions` turns [notifications](#notifications) of its
   submissions off or on; approving a form, or creating one with
   `create_form`, turns them on. In the console it
   is the form's Settings switch, Notify on each submission.
5. **Read the submissions** as a table with `list_submissions`, one in full
   with `get_submission`, or as CSV from the export route.
6. **Set submissions aside** with `archive_submissions`: they leave the
   table and are purged `RETENTION_ARCHIVED_DAYS` later unless
   `restore_submissions` brings them back. Nothing deletes a submission
   at once.
7. **Order the list**: `list_forms` shows a project's forms in an order
   you set with `move_form`, the same in the console. A new form, created
   up front or by its first submission, comes last; an archived form keeps
   its place and a restore brings it back there.

   In the console, a project's Forms page (`/app/projects/{project_id}/forms`)
   has one tab per live form in that order, dragged to a new place like a
   dashboard tab (a select on a phone); a draft's tab carries a pencil mark,
   and a tab shows its form's count of new submissions. The page opens on
   the form last opened on that project in the browser, else the first; a
   form is at `/app/projects/{project_id}/forms/{name}`. **+** creates a form
   (`create_form`: a name, a purpose, the fields to keep, a return address),
   the search button finds a person across every form, and a form's
   **Setup** section gives the tagged form and the plain form's action URL
   for that form, open until its first submission. With no forms, the page
   offers **New form** and the same two snippets.
8. **Erase a person** on request: `find_submissions` with their email (or any
   text a field holds) lists what every form has of them, archived ones
   included, and `archive_submissions` with the same `search` archives
   exactly that; the daily pass purges it `RETENTION_ARCHIVED_DAYS` later.

| Operation | CLI | MCP tool | Tool arguments |
| --- | --- | --- | --- |
| List forms | `twillingate form list` | `list_forms` | `{project_id, archived}`; in the project's order (`move_form`; a new form comes last); each with `status` (`draft` or `approved`), `purpose`, `return_url`, `fields`, `expected_fields`, `draft_until`, `approved_at`, `closes_at`, `submissions` (count of active ones), `last_submitted_at`, `new_submissions` (active, received after `seen_at`), `archived_submissions` (count), `spam_submissions` (count in the spam view), `seen_at` (how far the console has read the form; reading over MCP never moves it), `notify_submissions` (whether each submission raises a `form_submission` notification), `archived`. `archived: true` lists the archived forms instead. Beside `forms`, `action_base` is `INGEST_URL` + `/ingest/forms` (empty without `INGEST_URL`), so a plain form's action is `<action_base>/{name}?key=…` |
| Create one up front | — | `create_form` | `{project_id, name, purpose, expected_fields, return_url}`; `name` as the ingest path takes it (`^[a-z0-9_-]{1,64}$`); one or more `expected_fields`, deduplicated; `return_url` optional, as `update_form`'s; created approved (`approved_at` now, no `draft_until`, `fields` = `expected_fields`, `notify_submissions` on), last in the order; a name the project already has, archived forms included, is a `conflict`; returns the form as `list_forms` shows it |
| Approve a draft | `twillingate form approve` | `approve_form` | `{project_id, name, expected_fields}`; one or more fields; an approved form is a `conflict` |
| Change one | `twillingate form update` | `update_form` | `{project_id, name, purpose, return_url, closes_at, expected_fields, add_fields, notify_submissions}`; merges; `closes_at: null` reopens; `expected_fields` only on an approved form, never empty; `add_fields` join `fields`, and an approved form keeps them, after `expected_fields`; `notify_submissions` `true` or `false` (approving a draft turns it on, whatever the draft's value) |
| Archive / restore | `twillingate form archive` / `restore` | `archive_form` / `restore_form` | `{project_id, name}`; archiving refuses submissions and hides the form and its submissions from every list, table and export (a search still finds them); a restored draft gets another `RETENTION_FORMS_DRAFT_DAYS`; a restored form goes back to its place in the order |
| Reorder | — | `move_form` | `{project_id, name, after}`; puts a live form right after the live form `after` (`""` first); an unknown form is `not_found`, an archived one (either) `invalid`; an archived form keeps its place, and a restore brings it back there |
| Read a form's table | `twillingate form export` (CSV) | `list_submissions` | `{project_id, name, view, archived, filters, sort, distinct, offset, limit}`; `view` is `inbox` (the default), `archived` or `spam`, and `archived: true` is an alias of `view: "archived"` (the two disagreeing is a 400); returns `columns`, `rows`, `ids`, `spam` (a map by submission id of `{at, by, score, check}`, for the rows that have a spam state; absent with `distinct`), `matched`, `total`, `offset`, `limit` |
| Read one submission | — | `get_submission` | `{project_id, name, id}`; archived or not; every stored field (ones no longer expected too), `received_at`, `archived_at` (absent while active), `spam` (`{at, by, score, check}`; absent when the submission has no spam state), `attribution` (`referrer`, `utm_source`, `utm_medium`, `utm_campaign`, each left out when empty; the last non-direct visit within `ATTRIBUTION_DAYS`, or what the submission sent; `{}` until the job has run, about a minute after arrival, and when the visit was direct) |
| Find a person | — | `find_submissions` | `{project_id, search, limit, cursor}`; `search` at least 2 characters; returns `submissions` (each as `get_submission` answers it, `spam` included, with its `form` and `archived`, true when it or its form is archived) and `next_cursor` |
| Archive submissions | `twillingate form erase` | `archive_submissions` | `{project_id}` with exactly one of `ids`, `form` with `filters` (and `view`, the table they apply to: `inbox` by default), or `search`; returns `archived` |
| Restore submissions | — | `restore_submissions` | `{project_id}` with exactly one of `ids`, `form` with `filters` (and `view`: `archived` by default), or `search`; returns `restored` |
| Mark as spam | — | `mark_spam` | `{project_id}` with exactly one of `ids`, `form` with `filters` (and `view`: `inbox` by default), or `search` (every form and view); returns `marked` |
| Mark as not spam | — | `mark_not_spam` | `{project_id}` with exactly one of `ids`, `form` with `filters` (and `view`: `spam` by default), or `search`; returns `unmarked` |

The CLI works on the database directly, with every flag naming a project by
`-project-id <id>` and a form by `-name`. `form list -project-id N [-archived]`
prints one tab-separated line per form (name, status, submissions, `closes_at`
or `-`, fields). `form approve -fields a,b` keeps those fields; `form update`
takes `-purpose`, `-return-url` (empty clears it), `-closes-at` (an RFC 3339
time, `now` to close it at once, or `never` to reopen it), `-notify true` or
`-notify false` and, on an approved form, `-fields`; a flag left out keeps the
value. `form export` writes the
form's whole table as CSV to standard output (see below), its archived
submissions with `-archived`. `form erase -project-id N`
takes `-id` (repeatable) or `-search`, never both, archives exactly as
`archive_submissions` does and prints only a count: it never echoes the search
text or the ids.

**The table.** `list_submissions` answers one form's active submissions with
the columns `Received`, then one per field (an approved form's expected fields
in their order, a draft's every field). With `archived: true` it answers the
archived ones instead, with an `Archived` column (when each was archived)
after `Received`. A field named `Received`, `Archived` (in the archived
table) or `id`, ignoring case, is shown as `<name> (field)`, and filters and sorts under
that name. `ids` holds each row's submission id, in row order; it is not
a column. The table takes the arguments `widget_data` takes for a remote
table ([Filtering and paging a table](reporting.md#filtering-and-paging-a-table)): `filters`
(`[{"column":"Received","op":">","value":"2026-10-01"}]`), `sort`
(`email:asc`), `distinct` (then `columns` are `value` and `rows`, and there
are no `ids`), `offset` and `limit`. Without a `sort` it is newest first. It
lists every submission whatever the date; filter `Received` to narrow it.
The CSV export (`GET /api/projects/{project_id}/forms/{name}/submissions.csv`
over REST, `twillingate form export` from the CLI) writes every matching row,
newest first unless sorted; over REST it takes the same `view` (or `archived`), `filters`
and `sort`, the CLI exports every row (`-archived` for the archived ones). The header is the columns. A cell (header included)
that starts with `=`, `+`, `-`, `@`, a tab or a carriage return is prefixed
with `'`, so a spreadsheet shows what a visitor typed as text instead of
running it as a formula.

**Archiving.** Nothing deletes a submission at once: `archive_submissions`
sets it aside and the daily pass purges it `RETENTION_ARCHIVED_DAYS`
(default 30; 0 never purges) after archiving, as it purges an archived form
(one whose `$form_submit` event the job has not written to the event files
yet waits for a later pass).
An archived submission leaves its form's table, counts and export, and still
reads with `get_submission`, `list_submissions` with `archived: true` and
`find_submissions`; `restore_submissions` brings it back until it is purged.
`ids` archives those submissions (ids that match nothing, and ones already
archived, are skipped); `form` with `filters` archives every row that form's
table shows with those filters (at least one; to set a whole form aside,
archive the form); and `search` archives what `find_submissions` finds.
`restore_submissions` takes the same selectors, `form` with `filters`
applying to the form's archived table. Search reaches archived submissions
and archived forms too, so an erasure request leaves no copy behind once the
purge has run; each submission it finds says `archived: true` when it or its
form is archived. Search matches a field's value anywhere in it,
case-insensitively for ASCII letters only (`É` and `é` differ). An archived
or purged submission's `$form_submit` event stays in the event files: it
holds the form's name, the actor and the attribution, never a field, so the
count of conversions is kept. The audit log records the selector's kind
(`ids`, `search`, or `filters` with the form's name) and the number of
submissions actually archived or restored (one that changes nothing is
recorded too, with 0), never the search text, the filter values or the
submissions' contents: those are usually the erased person's email. The
purge records one `submission.purge` row per project with the count.

**Views and spam.** A submission is in exactly one view, and the latest action
wins: the `inbox` (not spam, not archived), the `archived` ones, or the `spam`.
`list_submissions` and the CSV export read one with `view`; `archived: true`
means `view: "archived"`, and giving both with different values is a 400.
`mark_spam` moves submissions to the spam view from the inbox or the archive
(an archived row keeps its archived time), and `mark_not_spam` brings them back
to the inbox, releasing the notification and the `$form_submit` event a held
submission still owed. They choose submissions as `archive_submissions` does:
exactly one of `ids`, `form` with `filters`, or `search`. `view` names the table
`form` with `filters` applies to (`inbox` for `archive_submissions` and
`mark_spam`, `archived` for `restore_submissions`, `spam` for `mark_not_spam`);
`ids` ignore it and `search` matches every view. Spam is purged
`RETENTION_SPAM_DAYS` (default 30; 0 keeps it forever) after it was marked,
archived or not (an archived one at the earlier of its two deadlines), with the
`$form_submit` event it held; one whose event was already queued for the event
files waits until it is written. The audit log records `submission.spam` or
`submission.not_spam` with the selector's kind and the count, as for archiving.
The `spam` map and object are `{at, by, score, check}`: `at` is when it was
marked (RFC 3339; absent while it is not spam), `by` is `ai` or `user` (who made
the latest call), `score` is the AI's probability (0 to 1) when it answered, and
`check` is `pending` (waiting for the AI), `done` or `failed`; a row with no
state at all has none. A project's `spam_filter` (`update_project`; on by
default) turns the check of its new submissions off.

**The spam check.** With AI configured on the instance and the check turned
on for it (`AI_DSN` and `SPAM_FILTER=on`, see [deployment.md](deployment.md);
`ai_status` says both) and the project's `spam_filter` on, a new submission
is held: its `check` is
`pending`, it shows in the inbox, and it notifies nothing and its
`$form_submit` event waits. The check runs in the background, a few seconds
after the submission arrives. Spam moves it to the spam view (`by` `ai`, with
its `score`) silently; anything else (not spam, or no usable answer from the
model) settles it as `done` and delivers what it held: the submission
notification, and `form_draft_created` for a draft it created, both stamped at
release. A submission still unjudged 2 minutes after it arrived is released
as genuine with `check` `failed`, so a slow, failing or removed model never
loses one. The project's `spam_filter` is read again right before anything is
sent: turned off meanwhile, nothing is sent and the submission is released
with no `check` at all. A person's call made while a check is pending is
final, and a verdict that arrives after the 2 minutes is dropped. A spent
quota, a rate limit or a server error at the model pauses the checks for 30
seconds; `ai_status` shows the error.

**AI through twillingate cloud.** With `AI_DSN=twillingate://…`, someone
connects the instance once from the console (a project's Settings →
Overview, Spam filter: Connect): the cloud signs them in, asks them to
approve AI use billed to their account, and sends them back. The connection
applies to every project on the instance, and `ai_status` shows it
(`connected`, the cloud `account` that approved it, and `last_error`). Until
it is made, and after it is disconnected, nothing is held or checked. When
the cloud refuses the grant for good (revoked from the cloud's Connected
apps, expired, replayed, or the account is no longer a member of the
instance), the connection is marked broken, one `ai_disconnected`
notification is raised, and submissions are not checked until someone
connects again. A cloud that is down, or an instance that is paused there,
only pauses the checks, and `ai_status` says `paused` (still `connected`):
the submission whose check failed is released as genuine at its 2 minutes
(`check` `failed`), new ones go straight to the inbox unchecked, and checking
resumes on its own once the cloud answers again.

An archived form's submissions are left out of every list, table and
export (so of an archive or restore by filters too) until it is restored, and
are purged with it `RETENTION_ARCHIVED_DAYS` after archiving, with their
events still in the raw window. Deleting the project deletes its forms and
submissions.

---

## Notifications

twillingate tells you when something needs a look: a site that goes down
and comes back, a certificate or a domain lookup that fails and recovers, a
certificate or a domain about to expire, a new form waiting for approval or
a draft dropped unapproved, submissions to a form, and an alert that is
breached, recovered or broken. Each is one item in
the inbox (the console's, and `list_notifications`) and, with `NOTIFY_URL`
set, the same title, body and link (the console page, `<CONSOLE_URL>/app/…`)
sent to one channel, the title led there by an emoji (🔥 failing or
expired or breached, ✅ recovered, ⚠️ a brief outage already over or a broken
alert, ⏳ expiring, 🆕, 🗑️ and 📝 for forms) and the project:
`🔥 Blog · https://blog.example is down`, then `Down since 2026-11-07 08:00
UTC (HTTP 503).`; channels: Telegram, ntfy, Slack, Discord, a JSON webhook or
email, set up as in
[deployment.md](deployment.md#notifications) (`docs://deployment`). Form
field values are never in a notification.

- **Failing states page once.** A site is down after 2 failed checks in a
  row and up after 1 good one. An outage over within
  `NOTIFY_BRIEF_OUTAGE_SECONDS` (default 60) of its first failed check is
  one `uptime_blip` instead: the down waits that long before it is sent. A certificate fails when one was read and does
  not verify, or none could be read for 24 hours; a domain lookup fails after
  24 hours of failed RDAP lookups. While a state fails, a reminder goes every
  `NOTIFY_REMIND_HOURS` (default 4), and the recovery says how long it lasted.
  While a site is down, its certificate neither fails nor reminds. Switching
  a monitor off or archiving the project ends the state without a recovery.
- **Expiry warnings** go at 14, 7 and 1 days before a certificate expires
  and 30, 7 and 1 days before a domain does, once per step; a renewal starts
  the steps again.
- **Forms.** The first submission to an unknown form announces the new
  draft; a draft archived by `RETENTION_FORMS_DRAFT_DAYS` without approval is
  announced too (one you archive yourself is not). An approved, active form
  with `notify_submissions` on (approval and `create_form` turn it on; forms approved before
  notifications existed have it off) notifies on each submission: the first
  at once, and the ones within 15 minutes after it in one follow-up at the
  end of that window, so a spam run is a few messages, not hundreds.
- **Every send is its own item.** A reminder, a recovery and a follow-up
  each add one; the inbox never merges or rewrites what the channel got.
- **Archive** an item to take it out of the inbox, one by one or all
  active ones at once; `restore_notifications` brings it back. The daily
  pass purges archived items `RETENTION_ARCHIVED_DAYS` (default 30; 0 never
  purges) after archiving; active ones stay until archived. Archiving is
  console state: it is not audited and stops no reminder.
- **In the console** the inbox is the sidebar's Inbox, beside the count of
  active items: Active and Archived tabs, each item with its project, a link
  to the page it is about, and why a failed send failed.

| Operation | CLI | MCP tool | Tool arguments |
| --- | --- | --- | --- |
| Read the inbox | — | `list_notifications` | `{archived, project_id, limit, cursor}`, all optional; newest first, the active ones (`archived: true` the archived ones), of every project or of `project_id`; returns `notifications`, each with `id`, `type` (below), `project_id` and `project` (the name when it was created; both absent for none), `subject` (the origin, domain, form or alert name), `title`, `body`, `path` (the console page it leads to), `fields` (what it was rendered from), `created_at`, `archived_at` (absent while active), `delivery` (below) and `delivery_error` (after a failed send); `active`, the active items across every project; and `next_cursor`. Pages of `limit` (default 50, at most 200) |
| Archive | — | `archive_notifications` | exactly one of `{ids}` or `{all: true}` (every active item); returns `archived` |
| Restore | — | `restore_notifications` | `{ids}`; returns `restored` |

### Notification types

Every item has one type, from this closed list, so a client can show each
its own way. The examples are titles.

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
| `alert_breached` | an alert's evaluation breaches its condition: `Signup conversion: 2.1%`, with the detail as the body; `subject` is the alert's name, `fields.alert_id` its id, `fields.since` when it breached |
| `alert_still_breached` | a reminder while it stays breached: `Signup conversion: still 2.1%`; a metric alert reminds once for each later day its window ends on, a silence alert every `NOTIFY_REMIND_HOURS` |
| `alert_recovered` | an evaluation no longer breaches: `Signup conversion: back to 3.4%`, with how long it was breached (`fields.since`, `fields.until`) |
| `alert_broken` | the alert cannot be evaluated (for instance an event it names was renamed): `Signup conversion is broken`, once; `fields.reason` says why. An evaluation that is ok or has no data clears the break silently. A breach under it is kept, so a later breach does not announce again, and an ok then recovers it as usual (`alert_recovered`) |
| `ai_disconnected` | twillingate cloud refused the instance's AI connection for good (the grant was revoked, expired or replayed, the account that approved it is no longer a member, or the client or instance is gone at the cloud): `AI disconnected from twillingate cloud`, once per break; `fields.reason` says why, and the body opens with it when there is one. It has no project; the console's inbox shows it with an **Open spam filter settings** link. Form submissions are not checked for spam until someone connects again |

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
before, no heartbeat event for 6 hours. Alerts are made and read over MCP and
the REST routes below.

The console's Alerts tab (`/app/projects/{project_id}/alerts`, the bell in a
project's tab row) lists a project's alerts with their last value (a
silence alert's event age at its last check), recent evaluations and state. Alerts are created by an agent, or with the tab's
**New alert** wizard from the four [templates](#templates) (event count,
unique people, conversion, no events), on two screens. The first sets the
rule as one sentence with its fields inline (**Watch** picks the template,
then "Alert me when the count of signup is below 10 a day"), with the people,
page paths, window and minimum volume under **More options**; **Preview
alert** shows what the rule would have done over the past (the days it would
have breached, or a silence rule's gaps) and a suggested name, kept or changed
with **Edit name**, before **Create alert**. The button is disabled at the
live-alert limit and absent on an archived project.

An alert's page reads it: its state; its last value beside a line of its
recent checks (a threshold rule's threshold dashed across it), or a silence
alert's event age at its last check; the rule in one sentence, with what a
minimum volume does; the UTC days its last check read and when that was, with
**Check now**; its **Recent checks** (**Show all checks** for the whole
history, or **Show check details** for the days read, comparison and volume);
and a closed **Backtest**. **Edit alert** opens the wizard's two screens on the saved alert,
its name at the top (a new name alone saves without a preview), a changed rule
saving after its preview; **More actions** snoozes it for an hour, a day or a
week, pauses or archives it. A paused alert offers **Resume** first, a snoozed
one **Wake**, an archived one **Restore** alone.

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
1. The query's own `from`, `to`, `compare` and `shape` are not kept: the alert
decides the days. Instead of `query` and `read`, an alert can come from a
[template](#templates), or, for a silence alert, from `where`.

**Conditions.**

- `{"type": "threshold", "op": "below" | "above", "value": 0.03}`: breached
  beyond the value, in the read's own unit (a conversion or a bounce rate is
  0 to 1).
- `{"type": "change", "direction": "drop" | "rise" | "either", "percent": 30,
  "against": "previous" | "week_ago"}`: breached when the window moved by
  `percent` (above 0, at most 1000, relative: 4.0% to 2.8% is a 30% drop)
  against the as many days just before it (`previous`) or the same days a
  week earlier (`week_ago`, which keeps weekdays apart). With `window_days`
  over 7, `week_ago` overlaps the window itself; it is still allowed.
- `{"type": "silence", "hours": 6}` (1 to 720): breached when no matching
  event was received for that many hours. It takes `where`, the filters on the
  events it watches (`[]` for every event), or the `no_events` template, and
  builds its stat on `received_at`, the server's clock, so a late batch
  arriving now counts as now.

`window_days` (1 to 30, default 1, and 7 for `conversion`) is how many
complete days a threshold or change reads, ending yesterday (UTC). A funnel
counts only the steps taken inside the window, so a conversion slower than
the window reads low. `min_volume` (1 or more, 0 for none) makes a window
under it `no_data` instead of a breach; it measures a funnel's denominator
step (the first, or with `read.from` `previous` the step before the one
read), a rate's volume metric, or a change's comparison value (so 1 → 4 is
not "+300%"); a threshold on a count takes none (its value is what is watched),
and a silence alert takes neither.

**When it runs.** A threshold or change alert is evaluated once a day, after
the 03:00 UTC daily pass (or from 04:00 without it), over the complete days
through yesterday; after downtime it catches up once, for yesterday only. An
app's offline batch can still land for yesterday up to `INGEST_LATE_DAYS`
later, so on an app-heavy project yesterday may read a little short. A
silence alert is evaluated hourly, on the newest matching event in today's
file and the `ceil(hours / 24) + INGEST_LATE_DAYS` days before it (an event
received in the last `hours` can be filed by its timestamp up to
`INGEST_LATE_DAYS` earlier). Creating an alert, changing its
definition, resuming or waking it and `check_alert` request a check, which the server
serves within a minute; a check is an evaluation like any other and can
notify. Evaluations run in the process that writes the event files, and are
kept 400 days (`alert_history`).

**No data and broken.** A value of nothing (a rate over no rows, a funnel
whose denominator step is 0), a window under `min_volume` or a change against 0 is
`no_data`, never a breach; a count's 0 is a real value. An event or attribute
the query names that the project has never sent is `no_data` too, with
`reason` `never sent: <name>`: saving one is allowed, with a `warnings` entry,
so an alert can be set up before a launch. What only a `never` filter names
need not have been sent (no one having done it is what the filter asks), so
it neither warns nor reads `no_data`; event and attribute rules apply to it
as to the rest. An event an event rule renames, merges or blocks, or an
`attr_<key>` an attribute rule does (its key in any case, as columns
match; over `product`, `measures` or `events`, since the rules never cover
`views` or `checks`), is refused at save, naming its new name, and turns a
saved alert `broken`, as does a query the engine no longer accepts; a runtime failure (a timeout, a busy engine, a
file gone mid-read, a failed check of what the project has sent) is tried
again an hour later, and is `broken` after 3 failed tries in a row.
`alert_broken` is raised once; a later evaluation that is ok or has no data
clears it silently, and a breach under it carries on (no new
`alert_breached`; an ok recovers it as usual). An alert of an
archived project is not evaluated, and restoring the project resumes it from
`pending`.

**Pause, snooze, edit.** `paused: true` stops an alert until `paused: false`;
`snoozed_until`, a time ahead, stops it until then, and it resumes on its own
(`null` wakes it at once, and changes nothing once the snooze is over). Neither evaluates nor notifies, and both end a
breach without a recovery, as archiving does. Changing the query, read,
condition, window or minimum volume ends the state without a notification,
sets it `pending` and requests a check, so the next firing is about the new
line; a rename does not.

**Backtest.** `preview_alert` runs a definition (or a saved alert) over the
past, reading only: a stat's 90 days ending yesterday and a funnel's 30, each
day's window judged as an evaluation would judge it (without asking whether
its events were ever sent), and `fired`, the runs of breached days. A silence
alert's backtest lists the gaps longer than its hours from the start of the
day 30 days back to now (at least 720 hours, the most an alert may name), from the hours of the events' own timestamps (those of the
`INGEST_LATE_DAYS` days before the window too, where an event received in
it can be filed), counting a gap from the window's start, while the live check runs hourly on `received_at`: its
"would have fired N times" is an estimate. A backtest reads settled days, so
on an app-heavy project it may look calmer than live firings.

**Limits.** A project holds at most 100 live alerts (`limits`, group
`alerts`); `create_alert` and `restore_alert` refuse past it with
`conflict`. Names are unique among a project's live alerts (`conflict`).
Archiving frees the name; archived alerts are purged with their evaluations
`RETENTION_ARCHIVED_DAYS` (default 30; 0 never) after archiving.

| Operation | CLI | MCP tool | Tool arguments |
| --- | --- | --- | --- |
| List | — | `list_alerts` | `{project_id, archived}`; returns `alerts`, by name, and `max_live`. Each alert has `id`, `project_id`, `name`, `kind` (`stat`, `funnel` or `silence`; empty when its definition no longer holds), `unit` (how `last_value`, `value` and a threshold read: `count`, `fraction` (0 to 1, shown as a percent), `number`, or `hours` (a silence alert's age); empty when `kind` is), `query` (as it runs, defaults written out), `read`, `where` (silence only), `condition`, `window_days`, `min_volume` (0 for none), `template` and `fields` (when made from one), `paused`, `snoozed_until` (empty when not snoozed, and once the snooze is over), `state` and `reason` ([below](#alert-states)), `last_value` (`null` before the first evaluation or when it had none) and `last_value_text` (as the read words it: `3.4%`, `1,240`, `last event 7h ago`; a silence alert's `last_value` is that age in hours), `last_evaluated_at` (empty before the first evaluation, after a reset to `pending`, and from a check request until the check is served), `last_day` (the last day a metric window ended on), `check_requested_at`, `check_pending`, `recent` (the newest 14 evaluations, newest first: `at`, `value`, `outcome`), `created_at`, `updated_at` and `archived_at`. Empty strings are none |
| Create | — | `create_alert` | `{project_id, name, condition, window_days, min_volume}` and exactly one of `{query, read}`, `{where}` (silence) or `{template, fields}`; returns the alert, `pending` with a check requested, and `warnings` naming what the project never sent |
| Backtest | — | `preview_alert` | `{project_id}` and a definition as `create_alert` takes it (`name` ignored), or `{project_id, id}`; returns `days` (`day`, `value`, `compare`, `volume`, `outcome`), `gaps` (`from`, `to`, `hours`) and `fired` |
| Change | — | `update_alert` | `{project_id, id}` and any of `name`, `condition` (whole), `window_days`, `min_volume`, `paused`, `snoozed_until` (`null` wakes it), and a new source: `query` (with `read`, or none), `where`, or `template` (with `fields`, or none) replaces the old one whole; `read` alone keeps the query, `fields` alone the template. Omitted fields are kept, except that a `condition` switching into or out of `silence` resets `window_days` and `min_volume` to their defaults unless given. An edit that another lands under (the server merges over the alert as it read it) is refused with `conflict`: read the alert again and repeat the edit. Returns the alert; `warnings` only when the definition changed |
| Archive | — | `archive_alert` | `{project_id, id}`; returns the alert |
| Restore | — | `restore_alert` | `{project_id, id}`; returns the alert, `pending` |
| Check now | — | `check_alert` | `{project_id, id}`: a request, served within a minute. Returns the alert at once with `check_requested_at` and `check_pending: true`; poll `list_alerts` (or `alert_history`) until `check_pending` is false. A request while one is pending answers the alert unchanged; a paused, snoozed or archived alert, or one of an archived project, is refused (`invalid`): none is evaluated |
| History | — | `alert_history` | `{project_id, id, limit, cursor}`; returns `evaluations`, newest first (`id`, `at`, `from` and `to`, the days read, empty for silence, `value`, `compare`, `volume`, `outcome`, `error`), and `next_cursor`. Pages of `limit` (default 50, at most 400) |

### Templates

A template builds the query and read from a few fields and is kept with the
alert, so it reopens with every field editable. An empty field is an absent
one; a field the template does not take is refused.

| Template | Fields | Builds | Conditions |
| --- | --- | --- | --- |
| `event_count` | `event` (required), `path` (only with `$page_view`: one page) | a stat counting the event | threshold, change |
| `unique_people` | `event` (optional: every event without), `who`: `actors` (visitors, the default) or `users` (signed-in users) | a stat of distinct `actors` or `users` | threshold, change |
| `conversion` | `from_event` and `to_event` (required), `from_path`, `to_path`, `people`: `actor` (the default) or `user` | a two-step funnel reading the second step over the first; its window defaults to 7 days, since a conversion slower than the window reads low | threshold (0 to 1), change |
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
| `broken` | the alert cannot be evaluated: its query no longer holds, an event rule renamed or blocked an event it names (an attribute rule an attribute), or 3 tries in a row failed; `reason` says why |
| `paused` | `paused` is on: not evaluated |
| `snoozed` | `snoozed_until` is ahead: not evaluated until then |

### Evaluation outcomes

Each evaluation in `alert_history` (and `recent`) has one `outcome`:

| Outcome | Meaning |
| --- | --- |
| `ok` | inside the line |
| `breached` | across the line |
| `no_data` | nothing to judge; `error` holds the reason |
| `broken` | could not be evaluated: its query no longer holds, or an event rule renamed or blocked an event it names; `error` says why |
| `error` | a runtime failure, tried again an hour later (a silence alert at its next hourly run); the third in a row turns the alert `broken` |

---

## The event model

Everything goes to one endpoint, `POST /ingest/events`. `family` decides
which family an event lands in; when it is omitted, the event's **name**
decides instead:

| name | family | default `$kind` | feeds |
| --- | --- | --- | --- |
| `$page_view` | views | `web` | the views dashboard, `views_overview`, `views_breakdown`, retention |
| `$screen_view` | views | `app` | same |
| anything else | product | — | `product_events`, `product_attributes` |
| `$form_submit` | product | — | written by the collector beside an approved form's submission ([Form submissions](#form-submissions)); a client sending it is rejected |
| any name, with `family: "measures"` | measures | — | `measures`, the Web Vitals and Measures dashboards |
| `uptime`, `cert`, `domain`, with `family: "checks"` | checks | — | the availability checks the server itself runs; written by the server only, a client sending the family is rejected; read through the `checks` table, in [Structured queries](#structured-queries) and in SQL |

The families are stored in the event files, whose `family` column is
`views`, `product`, `measures` or `checks`; the `views`, `product`,
`measures` and `checks` tables and the tools of each family read only its own
rows. The `events` table leaves `checks` out, in SQL and in structured queries.

The `$` prefix is reserved for the system. An unrecognized `$` **name** is
stored as an ordinary custom event with a warning; an unrecognized `$`
**attribute key** is dropped, with a warning in the response body.
`$form_submit` is the one name a client may never send: it is a form's
conversion, and only the form endpoint writes it.

### Views (`$page_view`, `$screen_view`)

A view is one page or screen shown to someone, and both names store the same
row. `$kind` overrides the default kind with any token matching
`^[a-z][a-z0-9_]{0,15}$`, usually as a batch attribute; an invalid value warns
and the default is used. Every view, of any kind, is enriched with a country
derived from the connection's IP; only `web` has further server-side meaning —
a web view (and a web measure) is also filtered for a crawler User-Agent,
while no other kind is filtered. `$path` (or its alias `$screen`) is
**required** and `$host` optional, both stored verbatim, and `$path` may
contain a `#` (hash routing) or a `?` (query routing). Campaign parameters are
`$utm_source`, `$utm_medium` and `$utm_campaign`; `$referrer` is reduced to a
source name and dropped on web views as a self-referral when its host matches
`$host`. A client `$session_id` is authoritative, otherwise a gap over 30
minutes per actor starts a session, and a bounce is a single-view session —
expect high bounce rates on app kinds.

The IP and the User-Agent are never stored, on any kind: the IP becomes the
country, the User-Agent is checked for a crawler and discarded — the only
User-Agent text kept is the `$os_name` a client declares. **A backend must
not relay web views for other people**: they would all carry the backend's
IP (one country for everyone) and its User-Agent, which the crawler filter
drops for curl or an HTTP library.

### Declaring the environment

| Key | Values | Absent | Unrecognised |
| --- | --- | --- | --- |
| `$platform` | Open. Trimmed, lower-cased, then `^[a-z][a-z0-9_]{0,15}$`. Conventionally `web`, `ios`, `android`, `macos`, `windows`, `linux`, `electron`, … | `unknown` | `unknown`, with a warning |
| `$os` | `windows` `macos` `linux` `bsd` `chromeos` `ios` `ipados` `android` `fireos` `harmonyos` `kaios` `tvos` `watchos` `visionos` `tizen` `webos` `playstation` `xbox` `nintendo` `other` `unknown` | `unknown` | `other`, with a warning; the raw value is kept in `os_name` |
| `$browser` | `chrome` `safari` `firefox` `edge` `opera` `samsung_internet` `brave` `vivaldi` `duckduckgo` `yandex` `other` `unknown` | `unknown` | `other`, with a warning |
| `$device` | `desktop` `mobile` `tablet` `wearable` `xr` `other` `unknown` | `unknown` | `other`, with a warning |

**The client declares its environment; the server validates and never parses.**
Those four keys plus `$os_version`, `$os_name`, `$browser_version`,
`$device_model`, `$app_version`, `$app_locale`, `$browser_locale`, `$display_width` and
`$display_height` are stored on any kind exactly as declared: the JS SDK sends
them on every batch (see [Detection](#detection)), and any other client sends
them itself or records `unknown`. `$platform` is the surface the product is used
through and `$os` the operating system it runs on — Safari on an iPhone is
`platform=web, os=ios`, an Electron build on a Mac is `platform=electron,
os=macos` — while `$kind` is adjacent but coarser. Validation of `$os`,
`$browser` and `$device` trims, lower-cases and folds spaces and dashes
(`Chrome OS` → `chromeos`, `Samsung Internet` → `samsung_internet`) and never
rejects; **`other` and `unknown` are different answers**, `other` being a value
outside the list and `unknown` no information at all — both are in the closed
vocabulary themselves, so a client sending either literally is a recognised
value and draws no warning, unlike an unrecognised string, which folds to
`other` with one.

`$os_name` is the OS's full self-reported name with version (`macOS 14.2`,
`Windows 11`), stored verbatim on views, never aggregated and never a
breakdown dimension, so an `$os` of `other` stays investigable through
`query`; it is empty when absent rather than defaulted. `$os_version`,
`$browser_version` and `$device_model` are free text, and `$device` is the
form factor, with consoles and TVs as `other` because `$os` already names
them. The JS SDK sends the major browser version and the OS version it can
determine (see [Detection](#detection)); what it cannot determine stays absent.

`$app_version` is the version of whatever client sent the event, on any
kind — a web build as readily as a native app's. `$app_locale` is the
language that client shows the product in, as the product names it (`de`,
`pt-BR`); `$browser_locale` is the language the browser or OS asks for
(`navigator.language`, which the JS SDK sends on every batch). Both are free
text stored as sent; the SDK never guesses `$app_locale`, so it is sent only
when `appLocale` is set. `$locale` is not a key any more: it is dropped with
an unknown-key warning. Views and product events store every one of these
keys, validated the same way; the JS SDK sends them on every batch.

### Product (everything else)

Any other name is a custom product event; don't `$`-prefix your own names.
Attributes are free-form — see [Attributes](#attributes) for
how every key reads as its own column.

```js
twillingate.track("signup", { plan: "pro" });
```

### Measures

A measure is a name, a numeric value and a time: `measure("checkout_api", 340,
"time")`. Send `family: "measures"` explicitly — it is never inferred, so a
product event carrying a number stays a product event. `value` is a JSON
number from `0` to `1e15` (about 31,000 years in milliseconds, 1 PB in
bytes; a larger one is rejected as a client bug); `measure` sets the kind and
its fixed unit:

| `measure` | Unit | Examples |
| --- | --- | --- |
| `time` | milliseconds | request duration, LCP |
| `size` | bytes | payload, file, memory |
| `number` | none | queue depth, retries, CLS |

Money is not a kind: send it as a `number` and put the currency in the name
(`cart_value_eur`).

Web Vitals are reserved metric names, each with the one kind it may be sent
as:

| Name | Metric | `measure` |
| --- | --- | --- |
| `$lcp` | Largest Contentful Paint | `time` |
| `$inp` | Interaction to Next Paint | `time` |
| `$cls` | Cumulative Layout Shift | `number` |
| `$fcp` | First Contentful Paint | `time` |
| `$ttfb` | Time to First Byte | `time` |

A reserved metric sent with the wrong kind is rejected; an unrecognized `$`
metric name is stored with a warning, like any other unrecognized `$` name.
`$sample_rate` (a number in `[0.0001, 1]`) is read on measures only, and is
what lets a page or backend send a fraction of its measures and still have the
count and mean come out right: each stored row counts as `1/rate`. A rate
below `0.0001` would let one row outweigh 10,000 unsampled ones, so it is
stored as `1` with a warning, like any other invalid rate.

A measure only exists when the event says `family: "measures"`. One that
declares `$kind: "web"` (every Web Vital does) is dropped, still accepted,
when the User-Agent is a crawler, as a web view is; a backend's measures
declare no kind and are never filtered.

### Identity

| The tag says | `$user_id`, `$install_id`, `$user_name` | `$group_id`, `$group_name` |
| --- | --- | --- |
| `anonymous` (default) | `$user_id`, `$user_name` never sent; `$install_id` sent only with [consent](#consent-and-storage): a visitor id the SDK keeps on the device, pseudonymous | sent, stored raw |
| `identified` | sent, stored as given | sent, stored raw |
| a client posting by hand | stored as given, whatever it sends | stored raw |

The actor resolves as `$user_id` → `$install_id` → a server-side hash of the
connection; how it was identified is recorded alongside it (`user`, `install` or
`connection`) and is what retention cohorts on, so only user- and
install-identified actors are tracked. Send `$install_id` only if it survives a
page load or app restart: an id minted per load makes every load a new actor
that never returns, inflating active counts and dragging retention toward zero,
so leave it out — the connection hash then gives one actor per device per day —
and read retention from the `user` cohort. `$group_id` is stored raw because it
identifies an organization, not a natural person; single-person groups are
personal data. `$user_name` is kept only beside a `$user_id`.
In the event files every event also keeps the `$install_id`, `$user_name`
and `$group_name` it was sent with (each name only beside its id:
`$user_name` beside `$user_id`, `$group_name` beside `$group_id`), for as long as `RETENTION_DAYS` keeps the
event (`query`): the names are personal data there too. They are the only
copy: the display names the `identities` tool and the Users and Groups
dashboards show are the latest each id was sent with, read from the files'
`identities` table, and ingest no longer writes names to the database.
Events imported from the database on the upgrade to v0.21 (`twillingate events import`), which
kept no names per event, carry the latest name it held, and an
`$install_id` only where the install was the actor.
**The collector stores what it is sent.** What reaches it is decided by the tag's
`data-identity` (or `identity` in code), so a project's privacy posture is the
posture of its clients. The collector logs `project receives ids` the first
time a project stores a `$user_id` or `$install_id` (once per kind per process),
which is how to confirm a marketing site's tag sends nothing. An anonymous tag
with consent sends its visitor id, so that line appears for it too.

---

## The wire format

Normative. Three independently written clients (iOS, Android, desktop) must
behave identically from this section alone.

### Endpoint

`POST /ingest/events` is the only events endpoint. There is no separate
pageview, event or batch path — a single event is a batch of one. Form
submissions have an endpoint of their own,
[`POST /ingest/forms/{name}`](#form-submissions).

### Authentication

| Client | How the key travels |
| --- | --- |
| Apps, server-side | `X-Analytics-Key: ak_…` header (preferred) |
| Browsers | `"key"` field in the JSON body |

The key identifies the project, so **no payload carries a project field**. The
header wins when both are present, and browsers must use the body because
`navigator.sendBeacon` cannot set custom headers and beacons are the only
transport that survives page unload. An unknown key gets a plain `401`.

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
| `measures` | any name, or a reserved `$` metric | a `value` from `0` to `1e15` and a `measure` of `time`, `size` or `number` | never inferred — a measure only exists when the event declares `family: "measures"` |
| `checks` | `uptime`, `cert` or `domain` | — | written by the server only; a client sending it is rejected |

`family` absent keeps the pre-measures rule unchanged: `$page_view` and
`$screen_view` are views, everything else is product, so a client built
before this change keeps working unchanged.

A per-event rejection (the batch's other events are still stored):
- **`$form_submit`**, in any family: only the [form endpoint](#form-submissions)
  writes it.
- **`family: "checks"`**, with any name: the availability checks are the
  server's own.
- **An unknown `family`** (anything but `views`, `product` or `measures`;
  `checks` too, which is written by the server only) is rejected, not stored
  as `product`.
- **A contradiction is rejected:** `family: "views"` with a name that is not
  a view name; `family: "product"` with a view name; `family: "measures"`
  without a valid `value` or `measure`; a reserved metric (`$lcp`, `$inp`,
  `$cls`, `$fcp`, `$ttfb`) sent with the wrong `measure`.

An **unrecognized `$` name is stored as an ordinary custom event or measure**
with a warning, never rejected: a client shipping a future reserved name
(`$session_start`, a future `$tbt` metric) against an older server must not
get a `4xx`, which the retry rules classify as a poison batch to drop. The
same reasoning runs the other way: an **older server ignores `family`, `value`
and `measure`** (unknown top-level fields are dropped by the decoder) and
stores the event as a product event, so a backend or a self-hosted SDK copy
sending measures must upgrade the server first.

### Reserved attribute keys

| Group | Keys | Sent automatically by the JS SDK |
| --- | --- | --- |
| Identity | `$install_id` `$user_id` `$user_name` `$group_id` `$group_name` `$session_id` `$consent` | `$install_id` (instance with consent), `$consent` |
| Environment | `$kind` `$platform` `$os` `$os_version` `$os_name` `$browser` `$browser_version` `$device` `$device_model` `$app_version` `$app_locale` `$browser_locale` `$display_width` `$display_height` | `$kind`, `$platform` (`web` for the web kind), `$os` `$os_version` `$os_name` `$browser` `$browser_version` `$browser_locale` `$device` `$display_width` `$display_height` |
| Location | `$host` `$path` `$screen` `$utm_source` `$utm_medium` `$utm_campaign` `$referrer` | `$host` `$path` (web kind) or `$screen` (app kind) on views and, from the last view, on product events; `$referrer` `$utm_source` `$utm_medium` `$utm_campaign` on web views only |
| Sampling | `$sample_rate` | on every Web Vital: the `vitals` rate, `1` included |

`$sample_rate` is a number in `[0.0001, 1]`, read on measures only; each stored
row counts as `1/rate`. Outside that range it is stored as `1` with a warning;
on any other family it is dropped with a warning.

Every key but `$sample_rate` is stored on views and product events alike;
`$sample_rate` is dropped, with a warning, on both and stored on measures
only. The SDK sends the rest only when the page sets them (`identify()`,
`group()`, `attrs()`, the `platform`, `appVersion` and `appLocale` options).
`autoAttributes: false` turns the derived environment and location off,
except what a view needs.

`$consent` is whether the client had consent to keep anything on the device
when it sent the event: `1` (or `true`) given, `0` (or `false`) not given, as a
number, boolean or string in any case. Absent, `null` or `""` mean unknown
(and a per-event `null` overrides a batch value to unknown, as the merge rule
implies). Any other value is stored as unknown with a warning, never rejected.

An **unrecognized `$` key is dropped** with a warning; it is not stored as an
ordinary attribute. `$url` is no longer a reserved key — a client sending it
gets a warning that it was ignored *and* a rejection naming `$path`, so send
`$host` and `$path` instead, campaign parameters as `$utm_*`, and the referrer
as an explicit `$referrer`. Location attributes are stored **verbatim**: no URL
parsing, no normalization, no case folding — the client owns that. The client IP
and User-Agent are never stored; the IP is enriched into a country, the
User-Agent is read only to drop crawlers, and both are discarded.

### Timestamps and idempotency

**`ts`** is RFC 3339, UTC: the client's own clock reading when the event
happened, not at flush time. The server clamps it to `[received − max_event_age,
received + 5 minutes]`, records the server clock separately, and **clamps and
counts, never drops**, out-of-range values; `max_event_age` is
`INGEST_LATE_DAYS` (1 day by default, at most `RETENTION_DAYS`), so a
clamped event can never target a day whose file is already deleted. **`id`** is a client-generated UUID (the SDK
makes v7, so ids sort by time; any version is accepted) and is what makes at-least-once delivery safe:
the write ignores a duplicate primary key, so a batch retried after a timeout
that actually succeeded is a no-op. **Omit `id` and a replayed batch
double-counts.** The duplicate check is per day of the stored (clamped)
timestamp: a copy of an event older than `INGEST_LATE_DAYS` replayed on a
later day clamps to a later day and is stored twice. The SDK never sends
such a copy; a client of the wire format should resend only within the
window.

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

A server run with `INGEST_DISABLED` refuses every request to `POST /ingest/events`,
the legacy `POST /api/events` and `POST /ingest/forms/{name}` with `429`, the body
`ingest is disabled` and `Retry-After: 3600`, before it reads the body or looks
up the key: nothing is stored, and a bad key gets the `429` too. An `Origin` any
project allows gets the CORS headers, as a preflight does, so a browser can
read the answer. It is a `4xx` on purpose: it is dropped like any other, never
queued for retry (the SDK keeps only `5xx` and network failures).

A product or measures event named in a block rule of its project (see [event rules](#event-rules)) is accepted
(it counts in `accepted`, so the client does not retry) but not stored, and
`warnings` lists it as `event "<name>" is blocked in this project, dropped`; a
name renamed onto a blocked one reads `event "<name>" (renamed to "<target>")
is blocked in this project, dropped`. A name with a rename rule is stored under
its new name, with no warning.

An attribute key blocked in its project (see [attribute rules](#attribute-rules))
is stripped from a product or measures event, which is stored without it, and
`warnings` lists it once per key per batch, on the first event that carried
it, as `attribute "<key>" is blocked in this project, dropped`. A key with a
rename rule is stored under its target, with no warning.

`errors` and `warnings` are capped at 10 entries each, and rejection is **per
event, not per batch**: one malformed event increments `rejected` and the rest
still lands. **Normative: retry only on 5xx and network failure — any other 4xx
is a poison batch to drop**; the `202` is returned **before** the write, so
`accepted` counts validation, not persistence.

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

A present `Origin` must match the project's `allowed_origins`; an absent one is
accepted, so native apps are unaffected, but Electron and Tauri renderers **do**
send one and need their scheme (`tauri://localhost`, `app://.`, `file://`)
listed. An entry may contain `*`: a bare `*` allows any origin, elsewhere it
stands for any run of characters within the origin, so `https://*.example.com`
matches every subdomain (not the apex, not `http://`) and
`https://app.example.com:*` any port; the matched origin is echoed back, never
`*`. Preflight is answered with `Access-Control-Allow-Headers: Content-Type,
X-Analytics-Key` and echoes the matched origin. Send the key in the body with
`Content-Type: text/plain` to skip preflight entirely, which makes the request
CORS-simple.

### Form submissions

`POST /ingest/forms/{name}` takes one submission to the project's form
`{name}`, which matches `^[a-z0-9_-]{1,64}$` (anything else is a plain
`400`). The first submission to a form that does not exist yet (one
`create_form` did not make up front, approved) creates it as a draft, last
in the project's order: it accepts
submissions for `RETENTION_FORMS_DRAFT_DAYS` (default 7) and keeps every field they
send. An approved form keeps only its expected fields and writes, beside each
submission, a `$form_submit` product event with the submission's `id`, its
time as `ts` and the form's name as its one attribute, `form`; a draft's
submissions write none. The submission is written before the answer, never
buffered; its attribution and its event follow about a minute later (below), the event
into the event files alone.

**A submission and its event.** The submission keeps what the visitor
typed, when it arrived and where the visit came from: its `attribution`,
a JSON object of the referrer and UTM source, medium and campaign, each
left out when empty, `{}` when the visit was direct. About a minute after
the submission arrives the collector looks the source up in the event
files: the last visit with a referrer or a UTM (last non-direct) that
started within `ATTRIBUTION_DAYS` (default 7) before it, of the
submission's actor, of the `$install_id` it was sent with, of the
request's connection hash (so the views a visitor sent before consent
gave them an id count, the same UTC day), and, for a
`$user_id`, of every install id seen on one event with it (`aliases`), so
a visit made before signing in counts. Until then `attribution` is `{}`.
Around 03:00 UTC the daily pass can hold the lookup back by up to about
half an hour.
A submission that sends `$referrer` or a `$utm_*` key gives those four
itself and the lookup none. An anonymous visitor without consent is a
connection hash that changes at midnight UTC, so for them the lookup ends
there. Everything else is on the event, which has the submission's id and
its arrival as `ts`: the actor, the page (`$host`, `$path`), the country,
the same referrer and UTMs, and the `$kind`, group, session id,
environment and consent of the actor's newest view in the window. So the
submission's attribution outlives the event files' `RETENTION_DAYS`, and
the event's details are counted like any product event's.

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
stored. A multipart file part is discarded unread, but it counts toward the
body limit: a small file is dropped and the submission stored without it,
and a file that takes the body past 64 KB gets the whole submission refused as
too large. Leave file inputs out of a twillingate form.

Context keys, as `$` fields on a plain form or in `attributes` on JSON, mean
what they mean on events:

| Key | Meaning |
| --- | --- |
| `$id` | The submission's UUID. A retry with the same id is stored once and answered as a success, even if the form closed in between; omitted, the collector makes one |
| `$user_id`, `$install_id` | The event's actor, resolved as on events: `$user_id`, else `$install_id`, else the connection hash. A JS-free post is matched to the visit's views through the connection hash, which covers the views sent without an id (no consent) and, on a consented anonymous or identified site, the views sent before consent, the same UTC day; for full coverage on such a site use a tagged form (`data-twillingate-form`) or send `$install_id` (a hidden field filled from `twillingate.installId()`) |
| `$host`, `$path` | The page the form is on, the event's; on a plain form each defaults to the `Referer`'s, on JSON an absent one stays empty |
| `$referrer`, `$utm_source`, `$utm_medium`, `$utm_campaign` | The visit's source: a referrer URL (cleaned as on views, so one from the form's own `$host` is no source) and campaign. Any of them makes the four the submission's attribution instead of the lookup's; a site that copies UTMs into hidden fields names them `$utm_*` |
| `$redirect` | Plain form only: where to send the visitor back |

Any other `$` key is dropped, and a field named like a context key without
the `$` (`redirect`, `id`, `host`) is an ordinary field.

The checks run in order. A server run with `INGEST_DISABLED` refuses first,
with the plain `429` described under [Responses and retry](#responses-and-retry) (no
redirect: no key has been read). The key must resolve to an active project, else a
plain `401`; a present `Origin` must pass `allowed_origins`, else a plain
`403`; the body must be within the limits below, else `413`; the form must be
open, else `409`: an archived form, a draft past its window or a form past
its closing time refuses, and nothing is written. The exception is a JSON
body that carries its key only as `key` inside it. That body has to be read
before the key is known, so its size and syntax are checked first (`413`,
`400`), and those answers carry no CORS headers, as on `/ingest/events`; the
SDK sends `?key=` as well, so its posts never take this path.
`Origin: null` (a sandboxed frame, a page sent with
`Referrer-Policy: no-referrer`) is an origin like any other: refused unless
`allowed_origins` lists `null` or a bare `*`, as on events. Preflight
is answered as for `/ingest/events`. A JSON client retries only on `5xx` and
network failure, reusing its `id`.

**The redirect.** twillingate renders no page. A plain form is answered with
a `303` to the first allowed of `$redirect`, the form's return URL and the
`Referer`. A target is allowed when it is an absolute `http(s)` URL whose
origin passes `allowed_origins`; one that passes only through a bare `*`
must also be the request's own `Origin`, so `*` never makes the collector an
open redirect. The target's fragment is replaced by
`#twillingate-form-success-{name}`, or by `#twillingate-form-error-{name}`
for a refusal after the key and `Origin` checks (a body too large goes back
to the `Referer` only, since nothing of the form was read). With no allowed
target, a stored submission is answered with a plain `400` saying the form
has no return URL (the submission is kept), and a refusal is answered with
its own plain status (`409`, `413` or `400`). One
element per outcome, shown with `:target`, makes the thank-you note:

```html
<p id="twillingate-form-success-contact">Thanks, we'll be in touch.</p>
<style>#twillingate-form-success-contact:not(:target){display:none}</style>
```

The `Referer` usually carries only the origin on a cross-origin post (the
browsers' default `strict-origin-when-cross-origin` policy), so "back to the
page" lands on the site's root: a page without JavaScript sets `$redirect`
or the form's return URL.

| Limit | Value |
| --- | --- |
| Body | 64 KB, file parts included (else `413`, or the error redirect) |
| Fields | 100; past that, the rest in name order are dropped |
| Field name length | 64 characters (a longer name dropped) |
| Field name characters | no control character, U+0000 to U+001F or U+007F (such a name dropped, and refused in `expected_fields`) |
| Field value length | 8 KB (truncated, not rejected) |

Approving a form, reading its submissions and erasing them are in [Collect
form submissions](#collect-form-submissions).

---

## Answer questions with the data

A connected session gets eighty-five tools: the thirty-five below, the fourteen
in [Collect form submissions](#collect-form-submissions), the three in
[Notifications](#notifications), the eight in [Alerts](#alerts), and twenty-five
that build the dashboards served at `/app/`, which are documented in
`docs://reporting` ([reporting.md](reporting.md)). To build or change a
dashboard, call `reporting_guide` first.

Reach for a purpose-built tool before `query` — they are cheaper, they cannot
be malformed, and they already apply the caveats below. All the reading tools
take `project_id`, `from` and `to` as `YYYY-MM-DD` unless noted. The
analytics tools (`views_overview` through `identities`) read the [event
files](#writing-sql-against-the-event-files), as the dashboards do, so their
history starts where the files' does. `query`, the count of events in
`limits`, `list_attributes` and `usage` read them too.

| Tool | Extra parameters | Returns |
| --- | --- | --- |
| `list_projects` | none | Every project with its `project_id`, name, `archived` and `archived_at` (RFC 3339, only when archived), `allowed_origins` and `spam_filter`, in the order `move_project` sets. Call this first — every other tool needs a `project_id` |
| `limits` | none (no `project_id`) | The limits in force, each with a `group`, `name`, `value`, `unit` (`days`, `bytes`, `characters`, `seconds`; absent for a count) and `description`, in three groups: `retention` (`RETENTION_DAYS`, `RETENTION_ARCHIVED_DAYS`, `RETENTION_SPAM_DAYS`, `RETENTION_FORMS_DRAFT_DAYS`), `ingest`: `INGEST_LATE_DAYS`, then the wire format's fixed [limits](#limits) and [form limits](#form-submissions), and `alerts`: the live [alerts](#alerts) a project may have (100). A setting carries its `setting` and `default`; a fixed limit neither. `zero` says what 0 means where it is not the number (`kept forever`). Nothing in ingest is capped; `alerts` holds the live alerts a project may have. The output also carries `events_30d`, `{count, from, to}`: the events in the event files from `from` through `to` (the 30 days ending today, UTC), of every project and every family but the availability checks, rules applied (what the server's disk and its dashboards' scans of a month follow), counted at most every 5 minutes: a call past the 5 minutes answers the previous count and starts the next, one past 10 waits for it, so the count is never more than 10 minutes old. Absent when the last count failed, `CONSOLE_QUERY_TIMEOUT` included (a failure is logged once and kept for the same 5 minutes), and on a server that cannot read the files. And `ingest_disabled`, `true` when `INGEST_DISABLED` is set and every ingest route refuses with `429` |
| `ai_status` | none (no `project_id`) | The AI the form [spam check](#collect-form-submissions) uses, for the whole instance: `configured` (`AI_DSN` is set), `spam_filter` (`SPAM_FILTER=on`: the instance checks submissions at all; `false`, nothing is held or sent whatever the projects' `spam_filter` says), `mode` (`openrouter`: OpenRouter with the instance's own key; `cloud`: through twillingate cloud; `null` when not configured), `connected` (AI can be used: always `true` for `openrouter`; for `cloud`, a connection that is approved and not broken), `paused` (`connected` to the cloud, but it is unreachable for now with no access token still good, so new submissions go straight to the inbox unchecked until it answers again; always `false` for `openrouter` and on a console-only server, which runs no checks), `account` (the connected cloud account; empty otherwise), `models` (`{chat, decision}`, empty for a kind turned off) and `last_error` (the latest failed check's HTTP status and error type, or why the endpoint could not be reached; empty once a check succeeds again, and always on a console-only server, which runs no checks). Set in the server's environment; a project opts out with `update_project` `spam_filter` |
| `list_attributes` | `from`, `to` (optional: the last 30 days; at most 400 days) | The project's attributes from the event files, rules applied, busiest first: each key's `events` (the product events and measures of the range that carried it) and `values` (its distinct values over the range), `received`, `blocked` and `aliases` (the keys renamed or merged into it; absent when none) — for the 500 busiest keys plus every key a rule names (`received` false when none carried it: a blocked key always, its values hidden from every read); a key renamed away reads as its target and is listed only in its target's `aliases`. Also `keys_total`, the distinct keys received. A key's `values` past 1,024 are estimated (about ±2%). A range with more keys than the engine counts in one pass is refused: narrow it |
| `usage` | `project_id` (optional: every project), `from`, `to` (optional: the last 30 days) | Per project, from the event files: `views`, product `events` and measure `samples` per day and in total, and apart from those the availability `checks` (every row of the `checks` table, see [Monitoring](#monitoring)), `last_received_at` (when the newest event arrived, availability checks aside, whatever the range; `null` for an archived project unless `project_id` names it), `first_day` (the oldest day the files hold; a month's file counts from its first day), and `size` (`{total_bytes, measured_at}`: the project's event file bytes as the daily pass of the process that keeps the files last measured them, at 03:00 UTC and at start; `null` until the first measurement), with each day's measured `total_bytes` in the series (`null` on days not measured); plus the database's size on disk now and per day (`database_series`), and what the server keeps on disk, the database file and every project's event files (Parquet, logs and derived tables, as the daily pass last measured them), now (`disk_bytes`) and per day (`disk_series`, `null` on days the database was not measured) |
| `views_overview` | `kind` (optional) | Per day: visitors (distinct per day: an actor seen under two kinds on one day counts once), views, and the `sessions` table's sessions, bounces, `duration_sec`, `bounce_rate` and `avg_session_sec` (a day with views but no session reads `0` for each), over every kind unless `kind` filters one. Today included. At most 1,000 days, the earliest |
| `views_breakdown` | `dimension`, `limit` (default 20, at most 1,000) | Top rows of one dimension (the table below), busiest by visitors (distinct per day and value, added up over the range), then by views, then by the values. Two-key dimensions return both columns. A value not sent reads as empty |
| `product_events` | `event` (optional filter) | Count and unique users (distinct per day) per event name and day, by day, the most events first, then by name; plus daily totals. At most 1,000 rows each, the earliest days': a cut inside a day keeps that day's names alphabetically, not the busiest |
| `product_attributes` | `event` (optional filter) | Count, unique users and unique groups (`0` when no group was involved) per event, day and value of every key the events carried, with no declaration needed: each custom attribute key and the eighteen reserved keys listed in [Attributes](#attributes), `$path` and `$utm_source` among them; by day, the most events first, then by event, key and value. At most 1,000 rows, the earliest days'; a range the engine cannot hold in memory is refused (narrow it, or filter by `event`) |
| `measures` | `name`, `attr_key` | per metric: samples, estimated count, mean, p50/p75/p95 (time in ms, size in bytes). `attr_key` breaks each metric down by any key the measures carried, with no declaration needed: a custom attribute key or one of the reserved keys `product_attributes` breaks down (`$browser`, `$path`, …); a key none carried gives no rows. By metric, kind and value; at most 1,000 rows |
| `retention` | `actor` (`user` or `install`) | Cohort curves for the cohorts that began in the range, every offset up to 90 days after the cohort day (the [retention grid](#structured-queries)'s horizon; a later day back is not listed), by cohort, then offset, counted over the days before today (UTC), plus `aggregated_through`, the newest such day with views or product events — cohorts and offsets after it are **absent, not zero**. A project whose actors' retention state the engine cannot hold in memory is refused. Empty for a project whose clients send neither `$user_id` nor `$install_id` |
| `identities` | `kind` (`user` or `group`), `limit` (default 50) | Per user or group, busiest first (views plus product events in the range): its `actors` and `users` (itself for a user, its members for a group), each distinct per day and added up over the days, its `views`, `events` and the display `name` sent with its latest event (empty when none was sent, and when the name is the id itself). At most 1,000 rows. **Surfaces personal data on projects whose clients send ids** |
| `query` | `sql`, or `project_id`, `from`, `to` (optional: the 30 days ending today, UTC) and `query` | One of two, never both. `query` is a structured query over one project, answered natively: a stat, a trend, a breakdown, a retention or an attributes, see [Structured queries](#structured-queries). `sql` is a single read-only `SELECT`/`WITH` in DuckDB SQL over the raw events and the tables derived from them, answered by an external SQL engine (`SQL_ENGINE_SOCKET`; without one the tool's schema and description leave `sql` out, and a call that sends it anyway is refused as `invalid`, "SQL needs an external SQL engine (SQL_ENGINE_SOCKET)"): see [Writing SQL against the event files](#writing-sql-against-the-event-files); it reads those eight tables only (no table function but `range`, `generate_series` and `unnest`, no schema-qualified name such as `main.events`), every project's rows, and takes none of `project_id`, `from` and `to`. Row-capped and time-limited either way |

`views_overview`, `views_breakdown`, `product_events`, `product_attributes`,
`measures`, `identities`, `list_attributes`, `retention` and `usage` (and
the `event-names` route) are answered by the native engine, as [structured
queries](#structured-queries) are: a distinct count past 1,024 ids in one
row (one day, or one value's day) is estimated (about ±2%), and the
table's `note` names the columns holding an estimate. A table cut short
by `CONSOLE_QUERY_ROWS_MAX` (or by the engine's 1,000 rows) says
`truncated`, as it did before, and so does one past the groups the engine
tracks in one pass (100,000); at exactly 1,000 rows (`views_overview` over
a longer range, `product_events`, `product_attributes`, `measures`, and
`identities` with a `limit` past the cap) it says so even when nothing was
left out, the engine answering at most 1,000. `views_breakdown` says so
too when more than 1,000 values tie on visitors with its last row.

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

**Managing** — `create_project`, `update_project`, `list_monitors`, `update_monitor`, `check_monitor`, `move_project`,
`archive_project`, `restore_project`, `issue_ingest_key`, `list_ingest_keys`,
`enable_ingest_key`, `disable_ingest_key`, `rename_event`, `merge_event`, `block_event`,
`list_event_rules`, `remove_event_rule`, `rename_attribute`, `merge_attribute`,
`block_attribute`, `remove_attribute_rule` and `integration_guide`, all
described in [Set up a project](#set-up-a-project).

**Resources:** `docs://twillingate` (this document), `docs://deployment`
(installing and configuring the collector), `docs://reporting` (building
dashboards), `schema://views` (the authoritative column list of the event
files' tables — read it before writing SQL),
`schema://projects` (the live registry) and the reporting
snapshots `schema://components`, `schema://dashboards` and
`schema://widgets`. Enabling the console, choosing an auth mode and pointing
a client at it are in [deployment.md](deployment.md#the-console).

### HTTP API

Every tool above except `integration_guide` is also a REST route under `/api/`,
guarded by the same bearer token (`Authorization: Bearer …`) as MCP. Send and
receive JSON. `integration_guide`, `reporting_guide` and the `docs://`
resources are MCP-only. The dashboard routes, a project's tabs
(`/api/projects/{project_id}/tabs`) and the console's widget stream
(`POST /api/widgets/stream`, Server-Sent Events) among them, are listed in
[reporting.md](reporting.md#http-api).

Every route is also described by an OpenAPI 3.1 document at
`/api/openapi.json`, generated from the same definitions that register the
routes, with each operation's `operationId` naming the tool it mirrors.
`/api/docs` renders it in Swagger UI; signed in to the dashboards, Try it
out uses that login. Neither needs a
token: they describe routes and fields, never data.

Shared widgets need no token either: `/share/<id>` (a page with no script),
`/share/<id>.png` (1200×630) and `/share/<id>@2x.png` (2400×1260) serve the
frozen images of a widget someone shared, which are public by design. Each
page ends with the credit "Built with twillingate.dev", on every install. An
unknown or archived share answers 404 on all three; on the page, with a page
that says nothing is shared at the link, the same whatever the link was. A
browser opening any other address the console does not serve gets a 404
page leading to `/app/`; API clients keep the plain 404. See
[reporting.md](reporting.md#sharing-a-widget).

```bash
curl -H "Authorization: Bearer $TOKEN" \
  "https://t.example.com/api/projects/1/views/overview?from=2026-09-01&to=2026-09-13"
```

| Method | Path | Mirrors | Input |
|---|---|---|---|
| `GET` | `/api/projects` | `list_projects` | — |
| `GET` | `/api/project-activity` | `project_activity`, REST only: no MCP tool | — → `{"projects":[{"project_id","last_event_day","new_submissions","forms","draft_forms"}]}` for every live project: the day of the newest event in the event files (availability checks aside), looked for from the month of the newest file back to the oldest, so null only when there is none. The days are read in the background at most every 5 minutes, every 30 seconds after a read that failed, and a request answers the last days at once (a project with files but no day yet is looked at again, in its newest month, every 30 seconds), the submissions to live forms the console has not read, its live forms, and how many of them are drafts waiting to be approved |
| `GET` | `/api/limits` | `limits` | — |
| `GET` | `/api/ai` | `ai_status` | — → `{"configured","spam_filter","mode","connected","paused","account","models":{"chat","decision"},"last_error"}` |
| `POST` | `/api/ai/handoff` | `ai_handoff`, REST only: no MCP tool | body: `code` (the `ai_handoff` of the console sign-in's token response), `live_grant` (its `ai_grant`, the cloud's live AI grant for the instance; empty when none) → `{"connected":true,"account"}` once the grant is redeemed at the cloud, checked and installed; `204` with no body when there is nothing to do: `SPAM_FILTER` off, `AI_DSN` not `twillingate://`, or a usable connection already holding `live_grant`. The console posts it by itself after the owner signs in. `400` for a static or API token (it names no account), a code the cloud refused or an access token that fails its checks; `409` while another handoff is being redeemed or when the connection changed meanwhile; `504` when the cloud or its signing keys cannot be reached. A code already redeemed by the server answers as it did the first time |
| `POST` | `/api/ai/connect` | `ai_connect`, REST only: no MCP tool | body: `return_to` (the app path to come back to, such as `/projects/3/settings`) → `{"authorize_url"}`, the cloud's page to send the browser to; only with `AI_DSN=twillingate://`, `400` otherwise. Registers a public client at the cloud for each connect made while not connected and starts a single-use attempt for the signed-in user, valid for 10 minutes; a static or API token names no user and is refused (`400`) |
| `POST` | `/api/ai/connect/finish` | `ai_connect_finish`, REST only: no MCP tool | body: `code`, `state`, `iss` (optional), as the cloud sent them to `/app/ai/callback` → `{"return_to"}`; the user who started the attempt must finish it. `400` for an unknown, expired, used or someone else's attempt, a code the cloud refused or an access token that fails its checks; `409` when the connection was disconnected or replaced meanwhile (the new grant is revoked); `504` when the cloud or its signing keys cannot be reached (the new grant is revoked). A connection it replaces has its grant revoked |
| `POST` | `/api/ai/disconnect` | `ai_disconnect`, REST only: no MCP tool | `{}` → `{"disconnected":true}`; clears the stored grant and asks the cloud to revoke it (best effort: the local connection is cleared either way) |
| `GET` | `/api/usage` | `usage` | query: `project_id`, `from`, `to` |
| `GET` | `/api/projects/{project_id}/attributes` | `list_attributes` | query: `from`, `to` → `{"project_id","from","to","attributes":[{"key","events","values","received","blocked","aliases"}],"keys_total"}`; `aliases` is absent when empty |
| `POST` | `/api/projects` | `create_project` | body: `name`, `allowed_origins`, `attributes`, `skip_key` → 201 |
| `PATCH` | `/api/projects/{project_id}` | `update_project` | body: fields to change (merge); `allowed_origins: []` clears |
| `GET` | `/api/projects/{project_id}/monitors` | `list_monitors` | — → `{"interval_seconds","timeout_seconds","paused","monitors":[{"origin","enabled","check_every_seconds","path","contains","redirect_to","redirects","cert":{"expires_at","issuer","valid","error","checked_at"},"last":{"checked_at","up","status","reason","error","ms"},"check":{"requested_at","finished_at"}}],"domains":[{"domain","origins","expires_at","checked_at"}]}`; empty strings are unknown |
| `PATCH` | `/api/projects/{project_id}/monitors` | `update_monitor` | body: `origin`, required, and `enabled`, `path`, `contains`, `redirect_to`, each optional (merge); a foreign origin, a `path` that is not a path on the origin, or a `redirect_to` that is not another of the project's monitor origins, is `400` → as `list_monitors` |
| `POST` | `/api/projects/{project_id}/monitors/check` | `check_monitor` | body: `origin` → as `list_monitors`, right away, before the check ran; a monitor that is not on or a foreign origin is `400`, a check pending on it or within 60 s of its last request `429` |
| `POST` | `/api/projects/{project_id}/move` | `move_project` | body: `after` |
| `POST` | `/api/projects/{project_id}/archive` | `archive_project` | — |
| `POST` | `/api/projects/{project_id}/restore` | `restore_project` | — |
| `GET` | `/api/keys` | `list_ingest_keys` | query: `project_id` |
| `POST` | `/api/projects/{project_id}/keys` | `issue_ingest_key` | body: `label` → 201 |
| `POST` | `/api/projects/{project_id}/keys/{label}/disable` | `disable_ingest_key` | — |
| `POST` | `/api/projects/{project_id}/keys/{label}/enable` | `enable_ingest_key` | — |
| `GET` | `/api/projects/{project_id}/event-rules` | `list_event_rules` | — → `{"rules":[{"family","name","action","to","created_at"}]}`; `to` is absent for a block |
| `POST` | `/api/projects/{project_id}/event-rules/rename` | `rename_event` | body: `family`, `from`, `to` → `{"rule":{…}}` |
| `POST` | `/api/projects/{project_id}/event-rules/merge` | `merge_event` | body: `family`, `from`, `to` → as `rename_event` |
| `POST` | `/api/projects/{project_id}/event-rules/block` | `block_event` | body: `family`, `name` → `{"rule":{…}}` |
| `POST` | `/api/projects/{project_id}/event-rules/remove` | `remove_event_rule` | body: `family`, `name` → `{"status":"removed"}`; a body because names may contain `/` |
| `POST` | `/api/projects/{project_id}/attribute-rules/rename` | `rename_attribute` | body: `from`, `to` → `{"rule":{"key","action","to","created_at"}}` |
| `POST` | `/api/projects/{project_id}/attribute-rules/merge` | `merge_attribute` | body: `from`, `to` → as `rename_attribute` |
| `POST` | `/api/projects/{project_id}/attribute-rules/block` | `block_attribute` | body: `key` → `{"rule":{…}}`; `to` is absent for a block |
| `POST` | `/api/projects/{project_id}/attribute-rules/remove` | `remove_attribute_rule` | body: `key` → `{"status":"removed"}`; a body because keys may contain `/` |
| `GET` | `/api/projects/{project_id}/event-names` | `event_names`, REST only: no MCP tool | query: `from`, `to` → `{"events":[{"family","name","events"}]}`: product events and measure samples in the range, the busiest 200, busiest first, ties by name; `$` names, which take no rule, are left out |
| `GET` | `/api/projects/{project_id}/forms` | `list_forms` | query: `archived` |
| `POST` | `/api/projects/{project_id}/forms` | `create_form` | body: `name`, `purpose`, `expected_fields`, `return_url` → 201, the form as `list_forms` shows it |
| `POST` | `/api/projects/{project_id}/forms/{name}/approve` | `approve_form` | body: `expected_fields` |
| `PATCH` | `/api/projects/{project_id}/forms/{name}` | `update_form` | body: fields to change (merge); `closes_at: null` reopens |
| `POST` | `/api/projects/{project_id}/forms/{name}/archive` | `archive_form` | — |
| `POST` | `/api/projects/{project_id}/forms/{name}/restore` | `restore_form` | — |
| `POST` | `/api/projects/{project_id}/forms/{name}/move` | `move_form` | body: `after` (a live form's name, `""` first) → `{"status":"moved"}` |
| `POST` | `/api/projects/{project_id}/forms/{name}/seen` | `mark_form_seen`, REST only: no MCP tool | body: `until` (RFC 3339, the form's `last_submitted_at` as the page loaded it) → `{"status":"seen"}`; moves `seen_at` forward only |
| `GET` | `/api/projects/{project_id}/forms/{name}/submissions` | `list_submissions` | query: `view`, `archived`, `filters`, `sort`, `distinct`, `offset`, `limit` |
| `GET` | `/api/projects/{project_id}/forms/{name}/submissions/{id}` | `get_submission` | — |
| `GET` | `/api/projects/{project_id}/forms/{name}/submissions.csv` | `export_submissions`, REST only: no MCP tool | query: `view`, `archived`, `filters`, `sort` (text/csv, every matching row) |
| `GET` | `/api/projects/{project_id}/submissions` | `find_submissions` | query: `search`, `limit`, `cursor` |
| `POST` | `/api/projects/{project_id}/submissions/archive` | `archive_submissions` | body: one of `ids`, `form` with `filters` (and `view`), `search` → `{"archived": n}` |
| `POST` | `/api/projects/{project_id}/submissions/restore` | `restore_submissions` | body: one of `ids`, `form` with `filters` (and `view`; archived table by default), `search` → `{"restored": n}` |
| `POST` | `/api/projects/{project_id}/submissions/spam` | `mark_spam` | body: one of `ids`, `form` with `filters` (and `view`; inbox by default), `search` → `{"marked": n}` |
| `POST` | `/api/projects/{project_id}/submissions/not-spam` | `mark_not_spam` | body: one of `ids`, `form` with `filters` (and `view`; spam by default), `search` → `{"unmarked": n}` |
| `GET` | `/api/notifications` | `list_notifications` | query: `archived`, `project_id`, `limit`, `cursor` |
| `POST` | `/api/notifications/archive` | `archive_notifications` | body: one of `ids`, `all: true` → `{"archived": n}` |
| `POST` | `/api/notifications/restore` | `restore_notifications` | body: `ids` → `{"restored": n}` |
| `GET` | `/api/projects/{project_id}/alerts` | `list_alerts` | query: `archived` → `{"alerts":[…],"max_live"}` |
| `POST` | `/api/projects/{project_id}/alerts` | `create_alert` | body: `name`, `condition`, `window_days`, `min_volume`, and `query` with `read`, `where` or `template` with `fields` → 201, the alert with `warnings` |
| `POST` | `/api/projects/{project_id}/alerts/preview` | `preview_alert` | body: a definition as `create_alert`'s, or `id` → `{"days":[…],"gaps":[…],"fired"}` |
| `PATCH` | `/api/projects/{project_id}/alerts/{id}` | `update_alert` | body: fields to change (merge); `snoozed_until: null` wakes it; 409 when another edit changed it mid-merge |
| `POST` | `/api/projects/{project_id}/alerts/{id}/archive` | `archive_alert` | — |
| `POST` | `/api/projects/{project_id}/alerts/{id}/restore` | `restore_alert` | — ; a taken name or a full project is `409` |
| `POST` | `/api/projects/{project_id}/alerts/{id}/check` | `check_alert` | — → the alert, right away, before the check ran; a paused, snoozed or archived alert, or one of an archived project, is `400` |
| `GET` | `/api/projects/{project_id}/alerts/{id}/history` | `alert_history` | query: `limit`, `cursor` → `{"evaluations":[…],"next_cursor"}` |
| `GET` | `/api/projects/{project_id}/views/overview` | `views_overview` | query: `from`, `to`, `kind` |
| `GET` | `/api/projects/{project_id}/views/breakdown` | `views_breakdown` | query: `from`, `to`, `dimension`, `limit` |
| `GET` | `/api/projects/{project_id}/product/events` | `product_events` | query: `from`, `to`, `event` |
| `GET` | `/api/projects/{project_id}/product/attributes` | `product_attributes` | query: `from`, `to`, `event` |
| `GET` | `/api/projects/{project_id}/measures` | `measures` | query: `from`, `to`, `name`, `attr_key` |
| `GET` | `/api/projects/{project_id}/retention` | `retention` | query: `from`, `to`, `actor` |
| `GET` | `/api/projects/{project_id}/identities` | `identities` | query: `from`, `to`, `kind`, `limit` |
| `POST` | `/api/query` | `query` | body: `sql`, or `project_id`, `from`, `to` and `query` → `{"columns","rows","truncated","note","approximate"}`; `truncated`, `note` and `approximate` are absent when empty |
| `GET` | `/api/schema/views` | `schema://views` | — (text/plain) |

Success is the tool's output as JSON, at 200 (201 where noted). Errors are
`{"error":{"code":"…","message":"…"}}`: `invalid` is 400, `not_found` is 404,
`conflict` is 409, `busy` is 429 with `Retry-After` (the SQL engine is at
capacity: try the same request again later), `timeout` is 504 (the query
ran past `CONSOLE_QUERY_TIMEOUT`: narrow it, or try again), anything else
is `internal` at 500, and a missing or bad token is 401. Over MCP the same refusals are
tool errors with the same message; the widget stream's `widget` events
carry the code. An unknown query parameter, an unknown field in a JSON body, a
query string that does not parse (a bad `%` escape, a bare `;`) and a parameter
given twice are all 400: a filter is never dropped silently.

### Writing SQL against the event files

Writing SQL needs an external SQL engine (`SQL_ENGINE_SOCKET`). The SQL
is in DuckDB's dialect, which the docs and the built-in examples assume.

`query` runs one read-only `SELECT` over the raw events twillingate keeps
as files beside its database, on an external SQL engine at
`SQL_ENGINE_SOCKET` ([deployment.md](deployment.md#external-sql-engine));
without one, `sql` is refused as `invalid` with "SQL needs an external SQL
engine (SQL_ENGINE_SOCKET)", and `query`'s structured queries, the
analytics tools and the built-in dashboards, which need no engine, read
the same tables. The
files hold every project's events since the upgrade that began writing
them, and the earlier raw days the database still held when
`twillingate events import` ran on the upgrade to v0.21; nothing older can
be queried.
Today's events are included, each `BUFFER_FLUSH_INTERVAL`. A query is
row-capped (`CONSOLE_QUERY_ROWS_MAX`, default 1000) and time-limited
(`CONSOLE_QUERY_TIMEOUT`, default `30s`); it cannot write, and it reads
the eight tables below and nothing else: a table function that reads files
or the catalog (`read_parquet`, `read_csv`, `glob`, `query`, `duckdb_*`), a
file named in `FROM` (`FROM 'x.parquet'`), a name with a schema
(`main.events`, `information_schema.tables`), any other table (the reader's
own `_tw_*` among them) and `SHOW TABLES` are refused as `invalid` before
it runs. `range`, `generate_series` and `unnest` are the table functions
it may call, and its own `WITH` names read as usual; a path inside a string
compared as text is just text. `query` reads every project's rows: filter
`project_id`. `schema://views` lists the tables' columns. The dialect is
DuckDB's, which the docs and the built-in examples assume ([duckdb.org/docs/sql](https://duckdb.org/docs/stable/sql/introduction)),
close to Postgres: `date_trunc('month', ts)`, `count(DISTINCT user_id)`,
`day BETWEEN DATE '2026-01-01' AND DATE '2026-01-31'`, `GROUP BY ALL`,
`DESCRIBE events` for the columns.

Eight tables. `events` holds every event of the `views`, `product` and
`measures` families, and those three tables hold its rows of one family each.
`checks` holds the server's own availability checks (family `checks`, see
[Monitoring](#monitoring)): it is a table of its own, in SQL and in
[structured queries](#structured-queries) alike, and `events` leaves it out in
both. Three more are derived from the events (below the column list). The
`_tw_*` tables are the reader's own and hold rows before the rules apply: a
query naming one is refused. `checks` needs an SQL engine from 2026.11.01-2 on;
an older one has seven tables, its `events` still holds the `checks` rows and
`SELECT … FROM checks` is refused (filter `family <> 'checks'` there).
`events`, `views`, `product`, `measures` and `checks` have:

| Column | Type | |
| --- | --- | --- |
| `id`, `project_id`, `family`, `event_name` | VARCHAR, BIGINT, VARCHAR, VARCHAR | filter `project_id` (ids from `list_projects`) |
| `ts`, `received_at` | TIMESTAMP (UTC) | |
| `day` | DATE | `ts`'s UTC day |
| `kind`, `actor_id`, `actor_kind`, `user_id`, `group_id`, `session_id` | VARCHAR | |
| `install_id` | VARCHAR | the client's `$install_id`, also when a `$user_id` is the actor; on events imported from the database, only when the install was the actor |
| `user_name`, `group_name` | VARCHAR | the names sent beside `user_id` and `group_id` (see [Identity](#identity)); on events imported from the database, the latest name it held |
| `host`, `path`, `referrer_source`, `utm_source`, `utm_medium`, `utm_campaign` | VARCHAR | |
| `platform`, `os`, `os_version`, `os_name`, `browser`, `browser_version`, `browser_locale`, `app_version`, `app_locale`, `device`, `device_model`, `country` | VARCHAR | as on the views (see [The event model](#the-event-model)) |
| `display_width`, `display_height` | BIGINT | |
| `consent` | BIGINT | 1, 0 or NULL |
| `value`, `measure`, `sample_rate` | DOUBLE, VARCHAR, DOUBLE | `value` and `measure` are set on measures only; `sample_rate` is on every row, 1 unless the event was sampled |
| `bucket` | INTEGER | `measures` only: the log-scale bucket of `value`, `ceil(ln(value) / ln(1.04))`, or `-1000` for a `value` of `1e-17` or less. Group by it to build a histogram; a bucket's width is about 4% of its value |
| `attr_<key>` | VARCHAR | one per attribute key any event carried, the key as sent; in a widget scoped to one project (its SQL reads `:project`), one per key that project's events carried, so another project's key is an error ("Referenced column … not found"), not NULL |

- **A field the event did not send is NULL,** not `''` (`value` and
  `measure` are NULL outside measures; `sample_rate` is the exception,
  1 unless the event was sampled), and an `attr_*` column is NULL on every
  event without that key. `received_at` is NULL too on an event stored
  without it. `query` shows NULL as an empty string: test `IS NULL`, not
  `= ''`.
- **Every key is a column, declared or not.** A key with characters other
  than letters, digits and `_` needs double quotes: `"attr_plan type"`.
  Column names are not case-sensitive: `attr_Plan` and `attr_plan` are one
  column. Two such keys sent on the same day may read as `attr_plan` and
  `attr_plan_1` for that day.
- **Rules apply as you read.** An event renamed or merged reads under its
  new name and a blocked one is absent, whenever its event was stored; an
  attribute renamed or merged reads in its target's column (the target's
  own value first) and a blocked key reads NULL, on product and measures
  events. A rule on a key also covers the keys that differ from it only in
  case, since they read as one column. Removing a rule brings the stored
  names and values back, except on events imported from the database
  on the upgrade to v0.21 (`twillingate events import`): they were stored with the names and keys
  the database's rules had already applied.
- **An event sent twice can show twice** when the copies landed in
  different files (a resend after its day's log was closed), until its
  month's files merge.
- **Filter on `project_id` and `day` or `ts`:** the files are ordered by
  family and time, and DuckDB skips what a filter excludes.

The derived tables are rebuilt by the daily pass from the files, and
today's part (and any day the pass has not caught up with) is computed as
you query. They describe the events as stored: rules do not apply to them.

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

A view with a `session_id` belongs to that session; any other starts a
new one after 30 minutes without a view by the same actor. The Views
dashboard's sessions, bounces and durations are this table's. A view
resent into a late file can count twice until its month merges, as for
events.

`identities`, one row per user (`kind` `user`, from `user_id`) and per
group (`kind` `group`, from `group_id`): `project_id`, `kind`, `id`,
`name` (sent with the latest event that carried one, NULL if never),
`first_seen`, `last_seen` (TIMESTAMP), `views` and `events` (its views and
product events). First and last seen reach back as far as the files do.

`aliases`, one row per `user_id` and `install_id` sent on the same event:
`project_id`, `user_id`, `install_id`, `first_seen`, `last_seen`, `events`.
A person's events across devices, before and after signing in:
`WHERE user_id = 'u1' OR install_id IN (SELECT install_id FROM aliases WHERE user_id = 'u1')`.

The database's `v_*` views and `agg_*` tables went with its events
(migration 042): name one here and the error says so and lists the tables
the files hold. A query that runs past the
SQL engine's memory limit is refused with that cause: a
`COUNT(DISTINCT …)` over a large group is the usual one, rewritten as a
`GROUP BY` in a subquery whose rows are then counted.
When the open logs themselves do not fit that limit, whatever the query,
the error says so: raise the SQL engine's memory limit.

### Structured queries

`query`'s `query` field asks one project's event files a question without
SQL: twillingate answers it itself, with the rules applied as everywhere
else (except on `sessions` and `identities`: the daily pass derives those
from the events as stored, and the query derives the days it has not
caught up with), over `project_id`'s days `from` through `to` (both `YYYY-MM-DD`;
`to` defaults to today, UTC, and `from` to 29 days before `to`; at most
1,100 days a call). A malformed query is refused as `invalid`, with a
message naming the field (`dimensions`, `metrics[0].column`,
`where[1].values`, `metrics[2].where[0].op`); an unknown project is `not_found`.

| Field | Kinds | Meaning |
| --- | --- | --- |
| `kind` | all | `stat`, `trend`, `breakdown`, `retention`, `attributes`, `funnel` or `paths` (below) |
| `table` | all | `events` (every family but `checks`), `views`, `product`, `measures` or `checks`; or `sessions`, one row per session, or `identities`, one row per user or group (below); a retention reads `events`, and may leave it out; an attributes `product`, `measures` or `checks`, its `keys` also `events` (product and measures both, the default) |
| `metrics` | stat, trend, breakdown, attributes | the aggregates, each an output column; a trend takes one to five, exactly one with `series` (several are its series, below); an attributes' `keys` none |
| `where` | all | filters, `{column, op, values}` (`{op, columns}` for `any_set`, `{op, any}` for `any_of`), every one of which a row must satisfy |
| `dimensions` | breakdown, attributes | a breakdown's 1 to 3 columns to group by; an attributes' `day`, `event_name` or both, in that order, before its attribute and value |
| `limit` | breakdown, attributes | groups returned, 1 to 1000 (default 20; an attributes' `values` all of them, its `keys` 50) |
| `order` | breakdown, attributes | a metric name to rank the groups by, descending, ties by the dimensions; or one of the dimensions to sort the groups by, ascending, ties by the other dimensions (`"order": "day"` puts a breakdown by day in date order). Default the first metric; `limit` keeps the first groups in that order; an attributes' default differs (below) |
| `other` | breakdown | `true` adds an `Other` row (every dimension `Other`) summing the groups past `limit`, when there are two or more; a single one past it is listed under its own name, so `"limit": 4` gives at most five rows |
| `series` | trend | a column to split each day by |
| `series_limit` | trend | how many series, 1 to 50, those ranking first by the metric over the range (default 5); only with `series` (a trend without one is refused) |
| `define` | stat, trend, breakdown | up to 5 text columns the query defines for itself: `{name, cases, else}`, `name` `def_` and a lower-case name, `cases` 1 to 20 `{label, where}` in order. Each row reads the `label` of the first case whose `where` (1 or more filters, as the query's, an `any_of` among them for an OR; none naming a `def_` column) it passes, else `else`, or NULL without one. A dimension, a series and a filter, the query's or a metric's, name it as any text column: an event group as a breakdown's rows, a segment by host as a trend's series |
| `shape` | stat, breakdown | `wide` (the default): a column per metric; `long`: a row per metric, the breakdown's dimensions, then `metric` (the metric's name) and `value`, and `previous_value` with `compare` `previous`. Metrics side by side then draw as a bar's `x` or `series`; every metric is a number |
| `steps` | funnel | 2 to 10 steps in order, each `{label, where}`: `label` the step's name, `where` 1 or more filters (as the query's, an `any_of` among them; no `ever`, `never` or `def_` column) an event passes to take it. The answer is a row per step, `step` (its label) and `value`: the actors (`by`) that took it and every step before it, which the `funnel` component draws. The query's `where` narrows every step's events, an `ever` or `never` among its filters; `table` is `events` (the default), `views` or `product` |
| `depth` | paths | 2 to 6 (default 3): the steps of each session read. `paths` reads each session's views (`table` `views`, the default) or product events (`product`) in time order, sessions cut as the `sessions` table cuts them (a declared id, else 30 minutes of the actor's silence, one per kind and actor, midnight UTC), a run of one value one step; its one `dimensions` entry is the column a step reads (`path`, or `event_name` on `product`, by default). The answer is a row per flow from a step to the next, `source` and `target` the step's number and value (`1 /pricing`, `2 /signup`, so each step is a stage of its own), `value` the sessions that took it: the `limit` (default 50) busiest, `truncated` past it. It feeds the `sankey` component as it is. `where` narrows the steps, not the sessions: a view it leaves out, or one with an empty value, still cuts and joins sessions but takes no step; a view without an actor is no one's |
| `by` | funnel | `actor` (the default), `user` or `group`: whose steps are counted; a row without the id takes none |
| `sequence` | funnel | `true`: the steps taken one after another in time, by `ts` (one event may take several in a row, and the events at one `ts` count as one moment, whatever order they are read in); `false`, the default: each taken any time in the range, in any order |
| `interval` | trend | `day` (the default), `week` or `month`: a row per week (from Monday) or calendar month instead of per day, `day` reading the bucket's first day, which may precede `from` (the first and last buckets hold only the range's days). A distinct count (`actors`, `users`, `groups`) counts over the bucket; `daily_sum`, `daily_max`, `daily_avg` and `days` need the days and are refused. `fill` fills every bucket |
| `fill` | trend | `zero` gives every day of the range its row, for every kept series or metric: a counted metric (`count`, `actors`, `users`, `groups`, `bounces`, `weight`, `daily_*`, `days`) reads `0` where it is empty, the others stay empty; `""` or absent, only the days with rows |
| `compare` | stat | `previous` adds a `previous_<name>` column per metric, over as many days ending the day before `from`; `""` or absent, none |
| `output` | retention, attributes | a retention's `grid`, `curve` or `milestones`; an attributes' `values` or `keys` (required) |
| `identified_by` | retention | `install` or `user`: the cohorts a `curve` or `milestones` pools (required there); on a `grid`, optional: that kind's rows alone (without it, both) |
| `offsets` | retention | the days back counted, 1 to 90 (default 45) |
| `milestones` | retention | `milestones` only: 1 to 6 distinct days back, each 0 to `offsets` (default 7, 30 and 45, which need `offsets` of 45 or more) |
| `reserved` | attributes | `values` only: `true` adds the reserved keys (below) |
| `keep` | attributes | `keys` only: up to 1,000 attributes listed past `limit` too (below) |

A dimension, series or filter column is one of `project_id`, `family`,
`event_name`, `day`, `kind`, `actor_id`, `actor_kind`, `user_id`,
`group_id`, `session_id`, `install_id`, `user_name`, `group_name`, `host`,
`path`, `referrer_source`, `utm_source`, `utm_medium`, `utm_campaign`,
`platform`, `os`, `os_version`, `os_name`, `browser`, `browser_version`,
`browser_locale`, `app_version`, `app_locale`, `device`, `device_model`,
`display_width`, `display_height`, `country`, `consent` and `measure`
(as `schema://views` describes them), `bucket` on `measures`, or
`attr_<key>` for an attribute (the key as sent, `attr_plan`). The others
(`id`, `ts`, `received_at`, `value`, `sample_rate`) are not: `value` and
`sample_rate` are read by the metrics. NULL reads as an empty string and
sorts last; numbers sort by value.

Twelve more are computed from those, as the built-in dashboards group by
them; they are text, so `gt`, `gte`, `lt` and `lte` do not take them, but
for `user_first_seen` and `group_first_seen`, which are days and take them
as `day` does:

| Column | Tables | Value |
| --- | --- | --- |
| `resolution` | `events`, `views` | `display_width` and `display_height` as `1920x1080`, where both are above 0; else NULL |
| `device_label` | `events`, `views`, `product` | `device_model` when not empty, else `device` when not empty; else NULL |
| `platform_version` | `events`, `views`, `product` | `platform`, a space, then `app_version` (`ios 2.4.1`), where `app_version` is not empty; else NULL |
| `consent_state` | `events`, `views`, `product` | `given` (`consent` 1), `none` (0) or `unknown` (NULL) |
| `hour` | `events`, `views`, `product`, `measures`, `checks` | the UTC hour of `ts`, `00` to `23`, two digits so the hours sort as text; NULL without a `ts` |
| `weekday` | `events`, `views`, `product`, `measures`, `checks` | the UTC weekday of `ts`, `1 Mon` to `7 Sun`, so the days sort as text (`labels` shows them as `Mon` to `Sun`); NULL without a `ts`. A breakdown by `weekday` and `hour` is the `heatmap` of a week |
| `user_status` | `events`, `views`, `product` | `new` on the day the row's `user_id` was first seen (its `first_seen` in `identities`, over the whole history the files hold, whatever the range), `returning` on a later day; NULL when `user_id` is empty, or not in `identities` (an id only measures carried), and on a measure sent before it was first seen |
| `group_status` | `events`, `views`, `product` | the same of `group_id` |
| `user_label` | `events`, `views`, `product` | the `name` of the row's `user_id` in `identities` (over the whole history, the latest name as `identities` combines it, so every row of a renamed user reads its current name), else the `user_id` itself; NULL when `user_id` is empty |
| `group_label` | `events`, `views`, `product` | the same of `group_id` |
| `user_first_seen` | `events`, `views`, `product` | the day the row's `user_id` was first seen (its `first_seen` in `identities`, a day); NULL when `user_id` is empty or not in `identities` |
| `group_first_seen` | `events`, `views`, `product` | the same of `group_id` |
| `vital` | `measures` | `LCP`, `INP`, `CLS`, `FCP` or `TTFB` for the web vitals' `event_name` (`$lcp`, `$inp`, `$cls`, `$fcp`, `$ttfb`); else NULL |
| `vital_rating` | `measures` | a vital's sample rated by its bucket's value (as a percentile reads it, below) against the vital's two thresholds: `good` up to the first, `needs improvement` up to the second, else `poor`. LCP 2500 and 4000, INP 200 and 500, CLS 0.1 and 0.25, FCP 1800 and 3000, TTFB 800 and 1800, as the built-in Web Vitals dashboard rates them; NULL for the other measures |

`{"column": "user_status", "op": "eq", "values": ["new"]}` with the metric
`users` counts the new users, as the built-in Users dashboard does (with
`family` `in` `views`, `product`). Each label and first-seen day is a
function of its id, so a breakdown by `user_id`, `user_label` and
`user_first_seen` has one row per user, as the built-in top users table:
`{"kind": "breakdown", "table": "events", "dimensions": ["user_id",
"user_label", "user_first_seen"], "metrics": [{"op": "count"}, {"op":
"days"}, {"op": "max", "column": "day"}], "where": [{"column": "family",
"op": "in", "values": ["views", "product"]}, {"column": "user_id", "op":
"is_set"}], "limit": 100}`. A label is not unique, though: two users
who share a name have the same `user_label`, so a breakdown by
`user_label` alone puts them in one row; group by the id beside it.

`sessions` is the table of that name in `schema://views`: the sessions of
the views, derived as the event files are written and, for the days not
derived yet, as the query reads them; rules do not apply to it. Its
dimension, series and filter columns are `project_id`, `day`, `kind`,
`actor_id`, `actor_kind`, `session_id`, `entry_host`, `entry_path`,
`exit_path`, `referrer_source`, `utm_source`, `utm_medium` and
`utm_campaign`; `duration_sec` and `views` are numbers a filter may name
(`{"column": "views", "op": "gt", "values": ["1"]}`) but not a dimension
or series. It takes the metrics `count` (sessions), `actors`, `share`, `ratio`, `sum`,
`avg`, `min` and `max` of `duration_sec` or `views`, and its own
`bounces` and `bounce_rate`; not `users`, `groups` or the `daily_*` ones.

`identities` is the table of that name in `schema://views`: one row per
user and per group of the project, over the whole history the files hold;
rules do not apply to it. A query reads the identities first seen in its
range, and `day` is that day (a trend counts the new users and groups per
day). Its dimension, series and filter columns are `kind` (`user` or
`group`), `id`, `name` and `day`; `views` and `events` are numbers a filter
may name but not a dimension or series. It takes the metrics `count`
(identities), `share`, `ratio` and `sum`, `avg`, `min` and `max` of `views` or `events`.

| Metric `op` | Takes | Counts |
| --- | --- | --- |
| `count` | | rows |
| `actors`, `users`, `groups` | | distinct `actor_id`, `user_id`, `group_id` over the range (NULL left out) |
| `sum`, `avg`, `min`, `max` | `column`: `value`, `sample_rate`, `display_width` or `display_height`; on `sessions` `duration_sec` or `views`; on `identities` `views` or `events`. `min` and `max` also take `day`, `ts` and `received_at`, on `sessions` `day`, `started_at` and `ended_at` (below) | the column's aggregate; empty over no value |
| `latest` | `column`: `value`, or any column a filter names, `attr_<key>` and `def_` ones included, `bucket` and the identity ones (`user_label` and the like) aside | the column's value on the group's latest row by `ts` that has one (a later row with the column NULL or empty text does not hide it) (on the day, in a trend), the greater value on a tie, of the column's type: an instance's version as last seen (`{"op": "latest", "column": "app_version"}` in a breakdown by `group_id`); empty over none. `value` alone reads the latest row whether it has one or not, so a newest row with no value reads as empty: the last `cert` reading (`{"op": "latest", "column": "value"}`) is empty once the origin moves to `http://`. Not on `sessions` or `identities`, nor in a ratio's side or a trend of several metrics |
| `daily_sum`, `daily_max`, `daily_avg` | `of`: `actors`, `users` or `groups` | the distinct count per day, summed, maxed or averaged over the days with rows |
| `days` | | the distinct days with rows (`count(DISTINCT day)`), exact; `0` over none; not on `sessions` or `identities` |
| `bounces` | | `sessions` only: the sessions of one view |
| `bounce_rate` | | `sessions` only: `bounces` divided by the sessions (`0.25`), exact; empty over no session, and in an `Other` row over the sessions of the groups it folds |
| `percentile` | `q`: above 0 and below 1 (`0.75`) | `measures` only: the `q` quantile of `value`, each sample weighing `1 / sample_rate`; empty over no sample |
| `mean` | | `measures` only: `value` weighted so, `SUM(value / sample_rate) / SUM(1 / sample_rate)`; empty over no sample |
| `weight` | | `measures` only: the samples' `1 / sample_rate` summed, the samples a sampled metric stands for |
| `actors_or_null` | | `attributes` only: distinct `actor_id`, a NULL one counting as one more |
| `share` | `of`: `count`, or on `measures` `weight` | breakdown, or trend with `series`: the group's `count` (or `weight`) divided by its partition's (`0.25`); empty when that is 0 |
| `ratio` | `num` and `den`: each a metric of the table | `num` divided by `den` (`2.5`); empty when `den` is 0 or empty, or `num` is empty; a counted `num` over no rows is 0 (below) |

A percentile comes from `bucket`, as the built-in Web Vitals and
Measures dashboards compute theirs: the weights are summed per bucket and
run up in ascending bucket order, and the answer is the value of the
first bucket whose running weight reaches `q` of the total. That value is
the bucket's representative, `2 × 1.04^bucket / 2.04` (`0` for bucket
`-1000`), so a percentile is within about 2% of the samples' own; it is
exact to that resolution, not an estimate, and never `approximate`. An
`Other` row's percentile puts its groups' buckets together.

A share's partition is, in a breakdown, the groups with the same value of
the first dimension (every group with one dimension), as SQL's
`x / SUM(x) OVER (PARTITION BY first dimension)` has it before the limit:
groups past `limit` still count toward their partition, and the `Other`
row's partition is every group. In a trend it is the day's groups, every
series, not only those kept (a series ranks by its share over the range)
unless the answer is `truncated` (below).
A stat is one group, and an unsplit trend has one per day, so both refuse `share` (its value would always be 1). A share is exact, never
`approximate`, and with a metric `where` (below) both the group's and the
partition's are of the rows that pass it.

A ratio's `num` and `den` are metrics the table takes, each with its own
optional `where` (below), but no `as`, `round`, `share` or `ratio`; the
ratio itself takes no `where`, and a refusal names a side's field as
`metrics[0].num.op`. Both sides are over the same rows: in an `Other`
row each is put together over the groups it folds and then divided, and a
`previous_` column divides the previous range's. A ratio is `approximate`
when either side is, and its `round` rounds the quotient. A counted
`num` (`count`, `actors`, `users`, `groups`, `bounces`, `weight`, a
`daily_*` or `days`) with no rows reads `0` when `den` is above 0, so the ratio is
`0` rather than empty: a `daily_*` or `weight` over no rows would be
empty on its own, as SQL's `COALESCE(num, 0)` turns it into 0. Actions per
user: `{"op": "ratio", "as": "per_user", "round": 1, "num": {"op":
"count"}, "den": {"op": "users"}}`.

`min` and `max` of `day` are the first and last day with rows
(`2026-09-01`, a day column, as `MAX(day)` reads in SQL: the built-in
Users dashboard's last seen is `{"op": "max", "column": "day"}` in a
breakdown by `user_id`). Of `ts` or `received_at` (on `sessions`
`started_at` or `ended_at`) they are the first and last time, in UTC, as
`2026-09-01T08:00:05Z`: RFC 3339, to the second the files store, the way
`sql` prints a `TIMESTAMP` (a fraction would show only if one were
stored); a text column. `max` of `received_at` is when the newest event in
the range arrived, empty when none says. Both are empty over no row, take
a metric `where`, an `Other` row's groups, `compare` and a trend's days
like any metric, but neither `sum` nor `avg` takes those columns, nor
does a ratio's side, and `identities` takes none of them.

A metric's column is named by `as`, else `op`, `op_column` (`sum_value`),
`op_of` (`daily_sum_actors`, `share_weight`) or, for a percentile, `p` and `100 × q`
(`p75`, `p99.9`); two metrics may not share a name, nor,
with `compare`, may one be named `previous_<another's name>`.

A metric takes two more optional fields:

- `where`: filters of its own, the same columns and operators as the
  query's `where` (a refusal names them as `metrics[2].where[0].column`).
  A row counts toward that metric only when it passes them too; the other
  metrics still count it. A group exists when any row passes the query's
  `where`, so a metric with none of its rows in a group reads `0` for
  `count`, `actors`, `users`, `groups`, `bounces` and `days`, and empty for the
  others (`sum`, `avg`, `min`, `max`, `daily_*`, `bounce_rate`,
  `percentile`, `mean`, `weight`, `ratio`); `share` reads `0`, or empty when its
  whole partition has none. A `daily_*` metric with a `where` is
  over the days with rows that pass it (its `daily_avg` averages those
  days only), and `days` counts those days (in a trend, `1` or `0` per
  day). They apply alike to the `previous_` columns, an `Other` row and a trend's
  days; a trend of one metric still has a row for every day with rows,
  one of several metrics a row per day with rows that pass its `where`
  (below).
- `round`: 0 to 6 decimal places, half away from zero (`2.5` rounds to
  `3`), applied last, after `Other` is summed and before groups are ranked
  by the metric; with `0` the value reads as an integer (`3`). A metric
  whose value is an integer already (`count`, `sum` of an integer column)
  stays as it is.

| Filter `op` | Values |
| --- | --- |
| `eq`, `ne`, `contains`, `prefix`, `not_prefix` | exactly one (`contains`, `prefix` and `not_prefix` on text columns only; `not_prefix` keeps text that does not start with the value, so `event_name` `not_prefix` `$` leaves out the system names) |
| `in`, `not_in` | one or more |
| `gt`, `gte`, `lt`, `lte` | exactly one: an integer, or `YYYY-MM-DD` on `day`, `user_first_seen` and `group_first_seen`; numeric columns and those days only (`day`, `user_first_seen`, `group_first_seen`, `project_id`, `display_width`, `display_height`, `consent`, `bucket`; `duration_sec` and `views` on `sessions`; `views` and `events` on `identities`) |
| `is_set` | none: the column is not NULL, and on a text column not empty either |
| `any_set` | none, and `columns` (2 to 5) in place of `column`: at least one of them is set, as `is_set` says; `{"op": "any_set", "columns": ["utm_source", "utm_medium", "utm_campaign"]}` keeps the rows carrying any UTM tag |
| `any_of` | none, and `any` (2 to 10 filters, none an `any_of`) in place of `column`: at least one of them passes, an OR; `{"op": "any_of", "any": [{"column": "event_name", "op": "prefix", "values": ["import_"]}, {"column": "event_name", "op": "in", "values": ["inbox_open", "whats_new_open"]}]}` keeps the import events and two others. A metric's `where` takes one too |
| `ever`, `never` | none, and `where` in place of `column`, with `by` and `over`: `ever` keeps the rows of the actors (`by` `actor`, the default; `user` or `group` by its id) with at least one event passing `where` (1 to 10 filters over the project's events, every family, as a query's `where`; an `any_of` among them, no `ever`, `never` or `def_` column), and `never` the rows of the others; a row without the id passes neither. `over` `all` (the default) reads every day up to the query's `to`, `range` only its days. The ids are collected by a scan of the events before the query's own, so the query runs on its own, not in a shared scan. `{"op": "never", "where": [{"op": "any_of", "any": [{"column": "host", "op": "in", "values": ["beta.example.com", "test.example.com"]}, {"column": "app_version", "op": "eq", "values": ["dev"]}]}]}` leaves out everyone who ever used a test host or a dev build; `{"op": "ever", "by": "group", "where": [{"column": "host", "op": "eq", "values": ["app.example.com"]}]}` keeps the groups ever seen on the cloud host. On `sessions` only `by` `actor`; not on `identities`. A metric's `where` takes one too, as a retention's does; a stat's previous period (`compare`) collects its own, over that period's days. The ids collected are charged to a budget of their own, beside the aggregation's |

A NULL value fails every operator, `ne` and `not_in` included (as in
SQL): `{"column": "country", "op": "ne", "values": ["DE"]}` leaves out the
rows without a country too.

An `attributes` answers every attribute key and value the rows of
`product` or `measures` carry, as the built-in Product dashboard's
attribute values and `product_attributes` list them. Each row stands for
one row per attribute it carries (an `attr_<key>` not NULL, after the
rules: a renamed key reads under its target, a blocked one not at all;
an empty value is a value) and, with `reserved`, per reserved key it
has, read from its column (empty as NULL) under its own name:
`$platform`, `$os`, `$os_version`, `$app_version`, `$app_locale`,
`$kind`, `$browser`, `$browser_version`, `$browser_locale`, `$device`,
`$device_model`, `$country`, `$host`, `$path`, `$referrer`
(`referrer_source`), `$utm_source`, `$utm_medium` and `$utm_campaign`.
Those are grouped by `dimensions` (`day`, `event_name`, both or neither),
then `attribute` (the key) and `value`: output `values` has a row per
group, the dimensions, `attribute`, `value`, then a column per metric.
An attribute is named as the files' first spelling of it, so keys equal
but for case (`plan`, `Plan`) are one. It takes the metrics `count`,
`actors`, `users`, `groups` (an empty `group_id` left out) and its own
`actors_or_null` (distinct `actor_id`, NULL counting as one, as the
Product dashboard counts its users; `actors` is `product_attributes`'
unique users), none with a `where` of its own; `where` filters the rows before
they are unpivoted. Without `order` the rows are by `day`, the first
metric descending, then `event_name`, `attribute` and `value` when
`day` is a dimension, else by `event_name`, `attribute`, the first
metric descending and `value`. It tracks as many groups as a breakdown,
past which it is `truncated`; the other fields of the other kinds are
refused.

Output `keys` summarises the keys instead, as `list_attributes` does:
`attribute`, `events` (its pseudo-rows), `values` (its distinct values,
an empty one among them) and `keys_total` (the number of attributes), a
row per attribute, by `events` descending, then `attribute`. It reads
`events` (the rows of `product` and `measures` both: the default),
`product`, `measures` or `checks`, takes `where`, `limit` (the busiest attributes
kept, 50 by default) and `keep` (attributes listed past `limit` too,
named as the answer spells them, exactly: an attribute with no event in
the range is not listed), and refuses `metrics`, `dimensions`,
`reserved` and `order`.

A `retention` answers what the built-in Retention dashboard shows, from
the views and product events of actors identified by a `$user_id` or a
stable `$install_id` (`actor_kind` `user` or `install`, `actor_id` not
empty); measures do not count, and neither do the days from today (UTC)
on, which are partial. An actor's cohort is its first day with such an
event over the whole history the files hold, so an actor first seen
before `from` is in no cohort of the range, even when active in it; the
cohorts are those from `from` to `to`. An actor is back on day `o` (its
offset, 0 to `offsets`) when it sent one `o` days after its cohort day; it
counts as a `user` from the first day it was one, an `install` before, so
an install that signs in on its fourth day counts in its `install` cohort
on days 0 to 2 and as a `user` from day 3. A cohort's size, per kind, is
its count on day 0, and a kind has rows in a cohort only when it has a
size there. `where` filters the events read, as on `events`, and so
decides the cohorts too: an actor's cohort day is its first event that
passes it. The other fields of the other kinds are refused.

- **grid**: `cohort` (a day), `identified_by`, `offset` (a number: the
  days since the cohort day), `size`, `returned` and `retention`
  (`returned / size`); a row per cohort, kind and offset with anyone back,
  by cohort descending, then kind, then offset, or with `identified_by`
  that kind's rows alone. A grid has up to two rows
  per cohort and offset, so a month of cohorts over 45 offsets can pass
  `CONSOLE_QUERY_ROWS_MAX` (1,000 by default): the answer is then cut
  there, keeping the newest cohorts, and `truncated`; narrow the range or
  lower `offsets`;
- **curve**: `offset` and `retention`, one kind's cohorts pooled: at each
  offset, those whose cohort day plus the offset is before today, their
  actors back over their sizes (`0` over none, a cohort with nobody back
  that day still in the sizes); a row per offset some cohort has reached;
- **milestones**: one row, a `d<n>` column per milestone (`d7`, `d30`,
  `d45`): the curve's retention that day, empty when it has no row there
  (every column is, over no cohort).

The retention state of every actor over the whole history is held in the
same 128 MiB as the other kinds; past it the query is refused, as above.

The answer is `{columns, rows, truncated, note, approximate}`, every value
as text:

- **stat**: one row, a column per metric (then `previous_<name>` ones);
- **trend**: `day`, `series` when split, then the metric; a row per day
  (and series) that has rows, by day then series. Days without rows are
  absent, not zero, unless `fill` is `zero`: then every day of the range
  has a row per kept series (the series still chosen by their total over
  the range), `0` for a counted metric. A trend of several metrics is
  long: `day`, `series` (each metric's name, so its `as` is the label)
  and `value`, a number, so no metric of it is a `min` or `max` of a
  day or time; a row per day and metric, by day then the metrics'
  order, each metric's on the days with rows that pass its `where` (a
  `ratio`'s, either side's), or every day with `fill`. A trend with more
  rows (its days, times its series or metrics) than
  `CONSOLE_QUERY_ROWS_MAX` (1,000 by default) is always cut there, and
  `truncated`;
- **breakdown**: a column per dimension, then per metric; the `limit`
  groups first in `order`, then the `Other` row (or the one group past
  `limit`, under its own name);
- **retention**: its output's columns and rows, as above;
- **attributes**: its dimensions, `attribute`, `value`, then its metrics;
  `keys` its `attribute`, `events`, `values` and `keys_total`.

A distinct count over the range (`actors`, `users`, `groups`, an
attributes' `keys`' `values`) is exact up
to 1,024 ids per group; past that it is estimated, within about ±2%, and
its column is named in `approximate`. The `daily_*` metrics, and a
trend's per-day counts, are always exact; but the series a split trend
keeps are chosen by their count over the range, so with a distinct
metric past 1,024 ids that choice rests on estimates. A query tracks at
most 100,000 groups (a trend as many series × days as ten times that) in
at most 128 MiB of memory: past either, or past `CONSOLE_QUERY_ROWS_MAX`
rows, a breakdown's or a split trend's answer is `truncated`, its
untracked groups left out (of `Other` too, and of a `share`'s partition, which then counts only the tracked groups or series), and `note` says so; narrow
the range, add a filter or lower the limit. A stat or an unsplit trend
has no group to leave out: one that needs more memory (a `daily_*` metric
or a trend's distinct count over many days with many ids, whose per-day
ids are all kept) is refused as `invalid`, "the query needs more memory
than allowed; narrow the range or add filters", and so is a breakdown or
split trend whose tracked groups alone grow past twice that. It runs
under `CONSOLE_QUERY_TIMEOUT`.

A stat: visitors and views on the web last week, against the week
before.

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

Two metrics as one trend's series, every day of the range drawn: new
and returning users per day, as the built-in Users dashboard has them.

```json
{"project_id": 1, "query": {
  "kind": "trend", "table": "events", "fill": "zero",
  "where": [{"column": "family", "op": "in", "values": ["views", "product"]}, {"column": "user_id", "op": "is_set"}],
  "metrics": [
    {"op": "users", "as": "New users", "where": [{"column": "user_status", "op": "eq", "values": ["new"]}]},
    {"op": "users", "as": "Returning users", "where": [{"column": "user_status", "op": "eq", "values": ["returning"]}]}]}}
```

A breakdown: the ten busiest paths by unique users, the rest as `Other`.

```json
{"project_id": 1, "from": "2026-09-01", "to": "2026-09-30", "query": {
  "kind": "breakdown", "table": "views", "dimensions": ["path"],
  "metrics": [{"op": "users"}, {"op": "count", "as": "views"}],
  "order": "users", "limit": 10, "other": true}}
```

An attributes: every value of every key the signups carried, per day,
with the reserved keys, as `product_attributes` lists them.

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

A breakdown with filtered metrics side by side: per path, its views and
its product events, and the mean of the measures sent from it, to two
places.

```json
{"project_id": 1, "query": {
  "kind": "breakdown", "table": "events", "dimensions": ["path"],
  "metrics": [
    {"op": "count", "as": "views", "where": [{"column": "family", "op": "eq", "values": ["views"]}]},
    {"op": "count", "as": "events", "where": [{"column": "family", "op": "eq", "values": ["product"]}]},
    {"op": "avg", "column": "value", "as": "mean", "round": 2,
     "where": [{"column": "family", "op": "eq", "values": ["measures"]}]}]}}
```

A breakdown by columns the query defines: users per feature, Cloud
against self-hosted, a feature being a group of events and a deployment
the host. A row reads the first case it passes; `else` labels the rest.

```json
{"project_id": 9, "query": {
  "kind": "breakdown", "table": "product", "dimensions": ["def_feature", "def_deployment"],
  "define": [
    {"name": "def_feature", "cases": [
      {"label": "Apple Pay setup", "where": [{"op": "any_of", "any": [
        {"column": "event_name", "op": "prefix", "values": ["import_shortcut_"]},
        {"column": "event_name", "op": "prefix", "values": ["import_setup_"]}]}]},
      {"label": "Import rules", "where": [{"column": "event_name", "op": "prefix", "values": ["import_rule_"]}]}]},
    {"name": "def_deployment", "cases": [
      {"label": "Cloud", "where": [{"column": "host", "op": "eq", "values": ["app.econumo.com"]}]},
      {"label": "Self-hosted", "where": [{"column": "host", "op": "prefix", "values": ["selfhosted_"]}]}]}],
  "where": [{"column": "def_feature", "op": "is_set"}, {"column": "def_deployment", "op": "is_set"}],
  "metrics": [{"op": "actors", "as": "users"}]}}
```

A breakdown in long shape: per deployment, the share of its active
users who opened the plan and who used any budget feature, a row per
share, for a bar chart of the two (`metric` as `x`, the deployment as
`series`).

```json
{"project_id": 9, "query": {
  "kind": "breakdown", "table": "product", "shape": "long", "dimensions": ["def_deployment"],
  "define": [{"name": "def_deployment", "cases": [
    {"label": "Cloud", "where": [{"column": "host", "op": "eq", "values": ["app.econumo.com"]}]},
    {"label": "Self-hosted", "where": [{"column": "host", "op": "prefix", "values": ["selfhosted_"]}]}]}],
  "where": [{"column": "def_deployment", "op": "is_set"}],
  "metrics": [
    {"op": "ratio", "as": "Opened Plan", "round": 3,
     "num": {"op": "actors", "where": [{"column": "event_name", "op": "eq", "values": ["budget_plan_open"]}]},
     "den": {"op": "actors"}},
    {"op": "ratio", "as": "Any budget feature", "round": 3,
     "num": {"op": "actors", "where": [{"column": "event_name", "op": "prefix", "values": ["budget_"]}]},
     "den": {"op": "actors"}}]}}
```

Paths: where the sessions of the range went from the page they
entered on, three steps deep, the 30 busiest flows.

```json
{"project_id": 1, "query": {"kind": "paths", "depth": 3, "limit": 30,
  "where": [{"column": "kind", "op": "eq", "values": ["web"]}]}}
```

A funnel: of the users who started the Apple Pay setup in the range,
how many downloaded the shortcut, configured it and finished, each step
after the one before it in time, test builds left out.

```json
{"project_id": 9, "query": {
  "kind": "funnel", "table": "product", "by": "user", "sequence": true,
  "where": [{"op": "never", "by": "user", "where": [{"column": "app_version", "op": "eq", "values": ["dev"]}]}],
  "steps": [
    {"label": "Started setup", "where": [{"column": "event_name", "op": "prefix", "values": ["import_setup_"]}]},
    {"label": "Shortcut downloaded", "where": [{"column": "event_name", "op": "eq", "values": ["import_shortcut_download"]}]},
    {"label": "Shortcut configured", "where": [{"column": "event_name", "op": "eq", "values": ["import_shortcut_configure"]}]},
    {"label": "Setup complete", "where": [{"column": "event_name", "op": "eq", "values": ["import_setup_complete"]}]}]}}
```

A stat of the share of consenting visitors: visitors counted per day
with `$consent` 1, over those with any `$consent`; `0` when every one of
them declined. It reads as the built-in Views dashboard's share with
consent in force, which counts a visitor once per day and answer: the
two differ only when a visitor changes their answer within a day.

```json
{"project_id": 1, "query": {
  "kind": "stat", "table": "views", "compare": "previous",
  "metrics": [{"op": "ratio", "as": "consent_share", "round": 3,
    "num": {"op": "daily_sum", "of": "actors", "where": [{"column": "consent", "op": "eq", "values": ["1"]}]},
    "den": {"op": "daily_sum", "of": "actors", "where": [{"column": "consent", "op": "is_set"}]}}]}}
```

A breakdown of measures: per page, the samples of LCP and the p75 of
LCP, INP and CLS, as the built-in Web Vitals dashboard's table has them.

```json
{"project_id": 1, "query": {
  "kind": "breakdown", "table": "measures", "dimensions": ["path"], "limit": 50,
  "where": [{"column": "event_name", "op": "in", "values": ["$lcp", "$inp", "$cls"]},
            {"column": "path", "op": "ne", "values": [""]}],
  "metrics": [
    {"op": "count", "as": "samples", "where": [{"column": "event_name", "op": "eq", "values": ["$lcp"]}]},
    {"op": "percentile", "q": 0.75, "as": "lcp_p75", "round": 0, "where": [{"column": "event_name", "op": "eq", "values": ["$lcp"]}]},
    {"op": "percentile", "q": 0.75, "as": "inp_p75", "round": 0, "where": [{"column": "event_name", "op": "eq", "values": ["$inp"]}]},
    {"op": "percentile", "q": 0.75, "as": "cls_p75", "round": 3, "where": [{"column": "event_name", "op": "eq", "values": ["$cls"]}]}]}}
```

A breakdown of ratings: each vital's share of samples, by weight, rated
good, needs improvement or poor, as the built-in Web Vitals dashboard's
ratings chart has them.

```json
{"project_id": 1, "query": {
  "kind": "breakdown", "table": "measures", "dimensions": ["vital", "vital_rating"], "order": "vital",
  "where": [{"column": "vital", "op": "is_set"}],
  "metrics": [{"op": "share", "of": "weight", "as": "share", "round": 3}]}}
```

A breakdown of sessions: the bounce rate and average session length per
referrer.

```json
{"project_id": 1, "query": {
  "kind": "breakdown", "table": "sessions", "dimensions": ["referrer_source"],
  "metrics": [{"op": "count", "as": "sessions"}, {"op": "bounce_rate"}, {"op": "avg", "column": "duration_sec"}]}}
```

A retention grid: the cohorts of September's first week, each kind's size
and who came back on each of the 30 days after.

```json
{"project_id": 1, "from": "2026-09-01", "to": "2026-09-07", "query": {
  "kind": "retention", "output": "grid", "offsets": 30}}
```

A retention curve: the signed-in users' cohorts of the last 30 days,
pooled, on the web only.

```json
{"project_id": 1, "query": {
  "kind": "retention", "output": "curve", "identified_by": "user",
  "where": [{"column": "kind", "op": "eq", "values": ["web"]}]}}
```

Retention milestones: the installs back on days 1, 7 and 30.

```json
{"project_id": 1, "query": {
  "kind": "retention", "output": "milestones", "identified_by": "install", "milestones": [1, 7, 30]}}
```
