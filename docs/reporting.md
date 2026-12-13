# Reporting

How dashboards at `/app/` are built and changed, through the tools and routes
below; the console's own editor uses the same routes. The MCP endpoint serves
this file as `docs://reporting`; `reporting_guide` returns its live parts
(components, built-in widgets, tables, projects, dashboards) with its
[Workflow](#workflow) and [Rules](#rules) in one call. Most widgets need no
SQL: a built-in one copied, or a structured query. Widget SQL is DuckDB SQL
over the event files, run by an external SQL engine (`SQL_ENGINE_SOCKET`,
[deployment.md](deployment.md#external-sql-engine)); without one, `sql` is no
source type and the other widgets are unaffected.

Collecting data and querying it with `query` are in
[twillingate.md](twillingate.md); running the collector and the console in
[deployment.md](deployment.md).

## Concepts

**A dashboard** is a titled, ordered list of widgets. Its `owner` is `system`
or `user`:

- **System dashboards** ship with the release and have ids 1–999: Views,
  Product, Users, Groups, Retention, Web Vitals, Measures and Availability,
  one group (`group_id` 1, `group_title` "Reports"). They are read-only and
  never archived. Two things change: `update_dashboard` with `sidebar` takes
  the group out of the sidebar or back, and the project tab tools put one on
  a project's page or take it off. To customize one, `duplicate_dashboard`:
  the copy is a user dashboard, and the source stays as it was.
- **User dashboards** are the ones created through the tools. Their ids start
  at 1001.

**A dashboard is in a group.** Dashboards sharing a `group_id` are one sidebar
entry, drawn as tabs in tab order, named by the group's `group_title` when it
has one, else by its first live dashboard. A dashboard made on its own starts
as a group of one, its `group_id` its own id; beyond that a `group_id` is
just a number the group's dashboards share: read it from `list_dashboards` or
`get_dashboard`, never assume it names a member. A dashboard is shown in the
sidebar, by its group, and as a tab of a project's page
([Project tabs and the sidebar](#project-tabs-and-the-sidebar)).

**A widget** is a component plus a source:

- the **component** is how it is drawn (`line`, `stat`, `table`, …; see
  [Components](#components)). It says which source types it accepts and
  which columns its query must return;
- the **source** is `{"type": "query" | "sql" | "md", "content": "…"}`: a
  structured query as JSON (`query`, the one to reach for), one read-only
  DuckDB `SELECT` over the event files' tables (`sql`, the escape hatch;
  see [Tables](#tables)), or Markdown text (`md`).

A widget also has a `name`, unique on its dashboard (derived from the title
when omitted: lower case, `-` for each run of other characters, `-2`, `-3`, …
when taken, `widget` when nothing is left), an optional `title` (the card
shows a header only when there is one), `props` (the component's options,
checked against its props schema), and a `width` and `height`
([Layout and groups](#layout-and-groups)).

**A `query` source's content** is an object (or its JSON text) with these
fields; an object for a `sql` or `md` source is refused:

| Field | What it is | Refused |
| --- | --- | --- |
| `query` | A [structured query](twillingate.md#structured-queries) of any kind (`stat`, `trend`, `breakdown`, `retention`, `attributes`, `funnel`, `paths`): the same object as the `query` tool's `query` argument | an invalid query |
| `rename` | Optional. Maps the query's output columns to the names the component reads: `{"day": "x", "previous_value": "previous"}` | a name that is no output column; two columns given one name |
| `labels` | Optional. Shows a column's values as others, keyed by the column's name after `rename`: `{"label": {"new": "New users", "": "Unknown"}}`. The key `""` labels the empty value; an unlisted value shows as it is. Labels never merge rows: two values under one label are two rows | a day or number column; a name that is no column |
| `columns` | Optional. Keeps only the columns it names, by their names after `rename`, in its order. Without it every column is kept | an empty list; a name that is no column; a name given twice |
| `project_id` | Optional. The project the widget always reads, whatever the switcher shows | |

The columns a query returns: a stat its metrics, then `previous_<name>` for
each with `compare: previous`; a trend `day`, `series` when split, and its
metric, or with several metrics `day`, `series` (each metric's `as`) and
`value`; a breakdown its dimensions, then its metrics; the other kinds as
[Structured queries](twillingate.md#structured-queries) lists them. Each
column has a type, and the component's input must take it: metrics, a trend's
`value` and `previous_<name>` are numbers (a `min` or `max` of a day is a
day, of a time text); `day`, `user_first_seen` and `group_first_seen` are
days; `project_id`, `display_width`, `display_height`, `consent` and `bucket`
are numbers; every other column is text, as is every dimension of a breakdown
with `other`. An input that takes text takes any column. Every component that
takes `sql` takes `query`, except a remote `table` (`mode: remote`), which
takes `sql` only.

**A widget's source decides what it follows.** SQL that uses `:project`
follows the page's project switcher; SQL that uses `:from` or `:to` follows
the range switcher; SQL that uses neither is fixed, and shows whatever it
names. A `query` source follows the range, and the project unless its content
names a `project_id` (a project with no event files shows no rows). A
dashboard shows a switcher only when one of its live widgets follows it.
`get_dashboard` reports `follows_project` and `follows_range` for the
dashboard and for each widget.

**A dashboard can declare selectors**, up to 5 pickers its page shows beside
the switchers, each `{name, label, column}`:

```json
{"selectors": [
  {"name": "deployment", "label": "Deployment", "column": "attr_deployment"},
  {"name": "campaign",   "label": "Campaign",   "column": "utm_campaign"}
]}
```

`name` is a lower-case letter followed by up to 31 lower-case letters, digits
or `_`, unique on the dashboard and not `project`, `from` or `to`; it is the
SQL parameter (`:deployment`). `column` is a text filter column of `events`
(`utm_campaign`, `host`, `country`, `device_label`, …) or `attr_<key>` for
any key, sent yet or not; a day column, a number column and a `def_` column
are refused. `label` defaults to the column without `attr_`.
`create_dashboard` and `update_dashboard` take `selectors` as the whole list
(`[]` clears it); each tab of a group has its own, and `duplicate_dashboard`
copies them. The Views system dashboard ships four: host, source, medium and
campaign. A viewer picks values of each, and nothing picked means All.

**A widget follows a selector** as it follows a switcher. A `query` widget on
`events`, `views`, `product`, `measures` or `checks` follows each one whose
column its table takes as a filter; on `sessions` only `utm_source`,
`utm_medium`, `utm_campaign`, `referrer_source` and `host` (filtered as the
session's `entry_host`); on `identities` none. A `sql` widget follows each
one whose `:name` it reads; Markdown none. `get_dashboard` lists the
dashboard's `selectors` and each widget's `follows_selectors`.
`selector_values` lists what a viewer can pick; a value rarer than a
project's 1,000 busiest of the column in the range is not found by its
`search`, and an empty value is never listed. See
[Selector parameters](#selector-parameters).

**Every write validates the whole result** and refuses with a message that
says what to change: the component exists and accepts the source type; props
match the schema; the size is in range; Markdown is not empty. A structured
query must be valid and, after `rename` and `columns`, return the columns the
component reads, of the types they take (checked without reading data). SQL
must use only the three parameters and the dashboard's selectors, run, and
return those columns: it is run on the last seven days with each selector
bound to the empty list and, when it uses `:project`, on each live project
with event files in turn, the one with the newest day first; it passes on the first project it
runs on and is refused, with the first project's error, only when it fails on
all. Every write except the viewer's selection is recorded in the audit log
with the edge it came through (`mcp` or `api`).

**Loading a widget** (`widget_data`) answers in one envelope, whatever the
component:

```json
{ "widget_id": 42, "source_type": "sql",
  "project_id": 7, "from": "2026-08-27", "to": "2026-09-25",
  "cached_at": "2026-09-25T10:00:00Z", "refresh_after": "2026-09-25T10:01:00Z",
  "removed": false,
  "data": { "columns": ["x", "y"], "rows": [["2026-08-27", "40"]], "truncated": false } }
```

- `project_id` appears only for a widget that follows the project, `from` and
  `to` only for one that follows the range; both echo the values applied.
- `data` is `{columns, rows, truncated}` for `sql` and `query` (every value a
  string, as the `query` tool returns them) and `{markdown}` for `md`.
- `truncated: true` means the result hit `CONSOLE_QUERY_ROWS_MAX`: group the
  query or narrow it.
- `data.approximate`, when present, names the columns whose values are
  estimates (a `query` source's distinct count past 1,024 ids, within about
  ±2%, under the name `rename` gave it). Components show them with "≈".
- `page` appears only for a remote table: `{offset, limit, matched, total,
  sort, distinct, filters}`, what was applied. `data.truncated` is then
  `matched > offset + limit`: there are more rows.
- `removed: true` with `data: null` means the widget's component is no longer
  in the release ([Components](#components)).
- A query that no longer runs, or rows that no longer fit the component, is a
  refusal, never data ([Refusals and fixes](#refusals-and-fixes)).

`sql` and `query` results are cached per widget and per value it follows (for
a remote table, per page: its filters, sort, distinct, offset and limit). An
ordinary load reuses a result up to `REPORTING_CACHE_MAX_AGE` old (default
`15m`); `fresh=true` reuses one only up to `REPORTING_REFRESH_MAX_AGE` old
(default `1m`), and `refresh_after` says when a fresh load would run the
query again. A dashboard with auto-refresh on reloads every
`auto_refresh_seconds` (`list_dashboards`), the longer of the two ages.
Changing a widget's source starts it on new entries. Widget queries run under
the same guards as `query`: one read-only `SELECT`, `CONSOLE_QUERY_TIMEOUT`
(default `30s`) and `CONSOLE_QUERY_ROWS_MAX` (default 1000).

### Filtering and paging a table

Viewers filter a `table` by column. By default (`mode` `local`) the page
filters and sorts the rows it loaded, up to `CONSOLE_QUERY_ROWS_MAX`; with
props `{"mode": "remote"}` the server filters, sorts and pages the whole
result in SQL, and `widget_data` takes `filters`, `sort`, `distinct`,
`offset` and `limit` for it.

- `filters` is JSON text: a list of `{column, op, value}`, combined with AND;
  a column may appear in several (`Count > 10`, `Count < 100`). `op` is `=`,
  `!=`, `<`, `>`, `in` or `not in`; `in` and `not in` take a list of strings
  (at least one), the others one string; a number goes quoted (`"100"`,
  `["1", "2"]`).
- Cells compare as the table shows them: an integer in decimal, a real in its
  shortest form, text as is, `NULL` as empty. `=`, `!=`, `in` and `not in`
  compare that text exactly and case-sensitively, so an integer `100` equals
  `"100"`.
- `<` and `>` compare as numbers when the value is a decimal number (a cell
  that is not a number never matches) and as text by code point otherwise,
  which orders `YYYY-MM-DD` dates (`Day > 2026-09-25`). `formats` play no
  part: `1,000` is text, and a `percent` cell holding `0.38` passes `> 0.3`,
  not `> 30`.
- An empty cell (`NULL` or `''`) matches `!=` and `not in` only.
- `sort` is `<column>:asc` or `<column>:desc`, split on the last `:`. It
  orders the whole result, not the page: non-empty cells first, numbers
  before text, numbers by value, text by code point, empty cells last in both
  directions; ties break by every column in order, so pages never overlap or
  skip a row. Without it, the query's own order.
- `offset` (default 0) and `limit` (up to `CONSOLE_QUERY_ROWS_MAX`; 0 or
  absent means that maximum) pick the page; `page.matched` counts the rows
  the filters keep and `page.total` the rows the query returns.
- `distinct` names a column and returns `data` with columns `value` and
  `rows`: that column's values among rows matching the **other** filters,
  most frequent first, paged by the same `offset` and `limit`; `page.matched`
  then counts values, not rows. It cannot be combined with `sort`.
- Every malformed argument is `invalid` (an unknown column or `op`, a list
  where one value goes or the reverse, an unquoted number, a negative
  `offset`, a `limit` out of range), and so is any of these arguments on a
  widget that is not a remote table. A filter that matches nothing is not
  refused: no rows, `matched: 0`.

A remote table's query returns every row, with no `LIMIT`. This one turns
every `attr_*` column into (key, value) rows. `attr_$`, a column no attribute
can name, keeps the unpivot working on a project where no event has carried
an attribute, where `COLUMNS('^attr_')` alone matches nothing and the query
fails; it is NULL, and `UNPIVOT` drops NULLs:

```
add_widget {"dashboard_id": 3, "component": "table", "title": "Attribute values",
            "props": {"mode": "remote"},
            "source": {"type": "sql", "content": "SELECT substr(attr_key, 6) AS \"Attribute\", attr_value AS \"Value\", count(*) AS \"Count\" FROM (UNPIVOT (SELECT COLUMNS('^(day|attr_.*)$'), NULL::VARCHAR AS \"attr_$\" FROM product WHERE project_id = :project AND day BETWEEN :from AND :to) ON COLUMNS('^attr_') INTO NAME attr_key VALUE attr_value) GROUP BY attr_key, attr_value ORDER BY \"Attribute\", \"Count\" DESC, \"Value\""}}
```

A viewer's filter and sort on it reach the server as:

```
widget_data {"widget_id": 42, "project_id": 7, "from": "2026-09-01", "to": "2026-09-30",
             "filters": "[{\"column\":\"Attribute\",\"op\":\"in\",\"value\":[\"plan\",\"tier\"]}]",
             "sort": "Count:desc", "limit": 100}
```

## Workflow

Reuse before you write, and write a structured query before SQL: a copy or
a `query` source needs no SQL engine, follows both switchers, and keeps
working when the event files' columns change. SQL is the escape hatch for
what a structured query cannot say.

1. **Call `reporting_guide`.** It names the running version, the components
   and the columns each one reads, the built-in widgets, the tables, the
   active projects and the dashboards there are.
2. **Reuse a built-in widget when one shows it.** The guide's Built-in
   widgets lists every system widget with what it reads: `copy_widget` puts
   one on your dashboard, unchanged and independent of the original. For a
   whole page, `duplicate_dashboard` a system dashboard (or its group, with
   `whole_group`) and work on the copy. For one segment, both take `where`
   and `project_id`: the Users dashboard for one host's users only is a
   `duplicate_dashboard` of it with
   `where: [{"op": "ever", "where": [{"column": "host", "op": "eq", "values": ["app.example.com"]}]}]`.
3. **Otherwise write a structured query** (`{"type": "query"}`): a stat, a
   trend, a breakdown, a retention, an attributes, a funnel or a paths
   query, the grammar of `query`'s `query` argument
   ([twillingate.md](twillingate.md#structured-queries)). Try it with
   `query`'s `query` form for one project and a few days until the numbers
   are the ones the widget should show, then save the same object as the
   source's `query`, with `rename` mapping its columns to the component's
   inputs (`{"day": "x", "count": "y"}` for `line`).
   [Examples](#examples) has one per component.
4. **Write SQL only for what a structured query cannot say**: joining two
   tables, an expression over a column (arithmetic, a string function, a
   date bucket other than a day, a week or a month), a remote `table`
   (`mode: remote`). A `CASE` of labels is a query's `define`, an actor's
   latest value a `latest` metric, a condition on what else an actor did
   ("users who ever used a test host") a filter's `ever` or `never`, an OR
   an `any_of`. Name in the widget's title or a Markdown note what made it
   SQL. `WHERE project_id = :project` follows the project switcher,
   `day BETWEEN :from AND :to` the range switcher.
5. **Write it.** `create_dashboard` with its widgets in order, or `add_widget`
   on an existing user dashboard with `after`, `width` and `height`.
   `create_dashboard` with `group_id` adds the dashboard as a tab of that
   group. To replace a system dashboard, `duplicate_dashboard` it with
   `whole_group`, take the original out of the sidebar with
   `update_dashboard` `{sidebar: false}`, and put the copy on a project's
   page with `add_project_tab`.
6. **Check it with `widget_data`** for a project and a range, as the page
   loads it: the envelope echoes what the widget followed, and a refusal says
   what to change.
7. **Fix with `update_widget`; undo with `archive_widget`**, which
   `restore_widget` reverses. Nothing is deleted on request.

## Rules

- System dashboards (ids 1–999) are read-only and never archived:
  `update_dashboard` with `sidebar` hides or shows a system group,
  `add_project_tab`/`remove_project_tab` put one on a project's page or take
  it off, `duplicate_dashboard` makes an editable copy (it never hides the
  source), and `copy_widget` copies one widget, a system one included, onto a
  user dashboard. Your own dashboards are always in the sidebar:
  `update_dashboard` refuses `sidebar` on one, and `archive_dashboard` takes
  one away.
- Prefer a copy of a built-in widget, then a `query` source; a `sql` source
  is for what neither can show (see Workflow, step 4).
- A query returns exactly the columns the component reads, named by alias; a
  column marked optional may be left out, and only `table` takes any columns.
- Widget SQL is DuckDB SQL, one `SELECT`, over the eight tables (`events`,
  `views`, `product`, `measures`, `checks`, `sessions`, `identities`,
  `aliases`) and nothing else.
- SQL needs an external SQL engine (`SQL_ENGINE_SOCKET`). Without one,
  `list_components`' `source_types` leaves out `sql`; adding, copying,
  previewing or updating the content of a `sql` widget, and duplicating a
  dashboard (or group) that holds one, is refused as `invalid` with "SQL
  needs an external SQL engine (SQL_ENGINE_SOCKET)". A stored one stays on
  its dashboard and its card answers the same refusal while the other
  widgets load: rewrite it as a `query` source with `update_widget` (a
  remote table has no `query` form).
- Saving, previewing and running a widget refuse SQL that reads past the
  eight tables: a table function other than `range`, `generate_series`
  and `unnest` (`read_parquet`, `read_csv`, `glob` and the others read
  files or the catalog), a file named in `FROM`, a name with a schema
  (`main.events`, which would read every project's rows past `:project`)
  and any other table. A `WITH` name of the widget's own reads as usual,
  where it is in scope; a path inside a string compared as text is fine.
- A widget whose SQL reads `:project` sees only that project's
  `attr_<key>` columns: a key no event of the project carried is an error
  ("Referenced column "attr_plan" not found"), not a column of NULLs. Name
  only keys the project sends, or read them with `COLUMNS('^attr_')`.
- The only parameters are `:project`, a BIGINT, and `:from` and `:to`,
  DATEs in UTC like `day`: `day BETWEEN :from AND :to`, and `:to - :from + 1`
  is the range's length in days; and the names of the dashboard's selectors,
  each a `VARCHAR[]`, the empty list for All: `(len(:name) = 0 OR
  list_contains(:name, <column>))`. `?`, `$1` and `$name` are refused.
  Outside strings and comments, a `:` before a letter reads as a parameter
  (`::` casts are fine): write a slice `list[a : b]` and a lambda
  `lambda x: x + 1`, with a space after the colon.
- Group in SQL: a widget gets at most `CONSOLE_QUERY_ROWS_MAX` rows (default
  1000) and `CONSOLE_QUERY_TIMEOUT` (default 30s). A result cut at the cap draws
  as "partial". A pie keeps to five slices, the rest summed as `Other`,
  and a line chart to five lines: the palette has five colors. A query's
  `"limit": 4, "other": true` gives those five slices, a fifth group
  listed under its own name when it is the only one left.
- A widget that follows neither switcher says in its title what it is fixed
  to ("Signups, all time").
- To move a widget, `update_widget` it with the `after` you want. Names are
  unique on a dashboard, archived widgets included.
- Markdown renders without raw HTML.
- Undo is archiving. Archived user dashboards and widgets are deleted
  `RETENTION_ARCHIVED_DAYS` after archiving (default 30).

## Tables

Widget SQL reads the eight tables `query` reads: `events`, `views`,
`product`, `measures`, `checks`, `sessions`, `identities` and `aliases`.
Their columns are in `reporting_guide`, `schema://views` and
[twillingate.md](twillingate.md#writing-sql-against-the-event-files). What
is specific to a widget:

- **Scope.** When the SQL uses `:project`, every table holds that project's
  rows only. Write `WHERE project_id = :project` all the same: it is what
  makes the widget follow the switcher. A widget without `:project` reads
  every project.
- **An absent value is NULL, not `''`:** `x IS NOT NULL` keeps the rows that
  have one, `coalesce(x, '(none)')` names the others.
- **Dates are DATEs:** `day`, `:from`, `:to` and `current_date` (today, UTC).
  `:from - 1` is the day before the range, `day - first_day` a number of days
  (a BIGINT). A DATE takes an INTEGER, not a BIGINT, so the first day of the
  range before is `:from - CAST(:to - :from + 1 AS INTEGER)`. Return `day`,
  not `ts`, for a `day` input: a TIMESTAMP reads `2026-08-20 10:00:00`.
  `identities.first_seen` is a TIMESTAMP: compare `first_seen::DATE`.
- **Numbers:** `/` divides as DOUBLE (`5 / 2` is 2.5, `5 // 2` is 2). Write
  `x::DOUBLE / y` for a share: a literal `1.0` is a DECIMAL.
- **Visitors.** The system dashboards count visitors and active users as
  `count(DISTINCT actor_id)` per day, then sum the days: a person on three
  days counts three times. The same count over the whole range counts each
  person once; `user_id` counts signed-in people only. Choose one and say
  which in the title when it matters.
- **Cost.** Filter on `day`: the files are kept per project and per day or
  month, and a query without a `day` condition reads the project's whole
  history. `count(DISTINCT …)` over a long range keeps every value in
  memory, and a query past the SQL engine's memory limit is refused: count
  the rows of a `GROUP BY` subquery instead, or narrow the range.

## Tools

| Tool | Input | Returns |
| --- | --- | --- |
| `reporting_guide` | none | markdown: the running version and its release notes, the source types and components, the built-in widgets, the tables, the active projects, the dashboards, and this page's [Workflow](#workflow) and [Rules](#rules). MCP only |
| `list_components` | none | `source_types` and `components`: each one's `description`, `accepts`, `inputs`, `props` schema, `default_width` and `default_height` |
| `list_dashboards` | none | `dashboards` in sidebar order (system, then user), archived ones included: `dashboard_id`, `title`, `owner`, `group_id`, `group_title` (absent when the group has no name), `project_id` (the project its viewer last chose), `widgets` (live count), `selectors`, `archived_at`, `sidebar`, `project_tab`; plus `timezone`, `purge_after_days`, `spam_purge_after_days`, `auto_refresh_seconds` and `console_url` (each absent when off or unset) |
| `get_dashboard` | `dashboard_id` | the dashboard with its `group_id`, `group_title`, `selectors`, `follows_project`, `follows_range`, its `tabs` (the group's live dashboards, in tab order) and its live `widgets` in order, each with `follows_project`, `follows_range` and `follows_selectors` |
| `list_widgets` | `dashboard_id`, `component` (both optional; they combine) | `widgets`, archived ones included, each with its `dashboard` and 1-based `position` there |
| `widget_data` | `widget_id`, `project_id`, `from`, `to`, `fresh`, `selectors` (JSON text); for a remote table `filters`, `sort`, `distinct`, `offset`, `limit` | the envelope in [Concepts](#concepts) |
| `selector_values` | `dashboard_id`, `name`, `project_ids` (1 to 10), `from`, `to`, `search`, `picked` | `values`: `{value, count}`, the busiest first, at most 100, then the `picked` ones the range lacks with `count` 0 |
| `create_dashboard` | `title` (at least 2 characters), `group_id`, `after`, `selectors`, `widgets` | the new dashboard, as `get_dashboard` returns it; one invalid widget or selector creates nothing |
| `update_dashboard` | `dashboard_id`, `title`, `whole_group`, `group_id`, `after`, `selectors`; or, in a call of its own, `sidebar` | the dashboard, as `list_dashboards` lists it. `whole_group` takes `title` alone; `sidebar` is for system dashboards only |
| `duplicate_dashboard` | `dashboard_id`, `whole_group`, `group_id`, `where`, `project_id` | a user copy with copies of its live widgets, in the sidebar and on no project's page. `where` (filters, as a structured query's) and `project_id` narrow every copied `query` widget: its rows must also pass `where`, and it reads `project_id` whatever the switcher shows. Markdown is copied as it is; a `sql` widget among the copies, or a filter one of the queries cannot take, refuses the whole copy. An archived dashboard is refused |
| `archive_dashboard` | `dashboard_id`, `whole_group` | archives a user dashboard (`whole_group`: every live member of its group); see [Archiving and the purge](#archiving-and-the-purge) |
| `restore_dashboard` | `dashboard_id`, `whole_group` | brings it back (`whole_group`: every archived member of its group) |
| `list_project_tabs` | `project_id` | `tabs`, in order: each `dashboard_id`, `title`, `owner`, `group_id` |
| `add_project_tab` | `project_id`, `dashboard_id`, `after` | `tabs`. Any live dashboard goes last, or right after `after` (a tab of the project; `0` first). One already there is a `409 conflict` |
| `remove_project_tab` | `project_id`, `dashboard_id` | `tabs`; the dashboard is kept |
| `move_project_tab` | `project_id`, `dashboard_id`, `after` | `tabs`; moves the tab after another tab of the project (`0` first) |
| `add_widget` | `dashboard_id`, `component`, `source`, `title`, `name`, `props`, `width`, `height`, `after` | the widget |
| `update_widget` | `widget_id` and any of `name`, `component`, `title`, `props`, `source`, `width`, `height`, `after` | the widget; omitted fields are kept. A change of only `width`, `height`, `after`, `title` and `name` runs no query |
| `copy_widget` | `widget_id`, `dashboard_id`, `after`, `where`, `project_id` | the independent copy, same size; the original may be on a system dashboard. `where` and `project_id` narrow a `query` widget's copy as `duplicate_dashboard`'s do. A `sql` widget reading a selector the target dashboard lacks is refused |
| `archive_widget` | `widget_id` | hides it in place |
| `restore_widget` | `widget_id` | puts it back where it was; a `sql` widget reading a selector its dashboard no longer has is refused |
| `list_widget_shares` | `widget_id`, `state` (`live` or `archived`), both optional | every share, live ones newest first, archived ones most recently archived first, with its URLs and archive date; `project_id` and `project_name` are `null` for a share with no project |
| `update_widget_share` | `id`, `archive_after` | the share, its `archive_at` counted from now (`null` for `project` or `never`); an archived share is a `409 conflict` |
| `archive_widget_share` | `id` | the share, taken down at once |
| `restore_widget_share` | `id`, `archive_after` (default `30d`) | the share, live again at its old URL |

**Resources:** `docs://reporting` (this document), and three live JSON
snapshots built on each read by the same code as their list tool:
`schema://components` (`list_components`), `schema://dashboards`
(`list_dashboards`) and `schema://widgets` (`list_widgets`, unfiltered).

## HTTP API

Every tool above except `reporting_guide` is also a REST route under `/api/`,
with the same bearer token, JSON and error shape as the routes in
[twillingate.md](twillingate.md#http-api): a refusal is `400 invalid`,
`404 not_found` or `409 conflict`. Five routes have no tool:

- `view` stores the project a viewer chose on a dashboard with a project
  switcher, and refuses one without. It is viewer state, so it is allowed on
  system dashboards and not audited. The range is not stored on the server.
- `widget_stream` loads a dashboard's widgets in one request
  ([below](#streaming-a-dashboards-widgets)).
- `preview_widget` runs an unsaved `sql` or `query` source for the project
  and range given and returns the rows with `problem`, the first way they do
  not fit the component. With `dashboard_id` the draft may read that
  dashboard's selectors, bound to `selectors`; `selectors` without it is
  refused. Agents call `add_widget`, which validates.
- `create_widget_share` uploads a share's pictures and
  `widget_share_image` reads one back in any state
  ([Sharing a widget](#sharing-a-widget)).

| Method | Path | Mirrors | Input |
|---|---|---|---|
| `GET` | `/api/components` | `list_components` | — |
| `GET` | `/api/dashboards` | `list_dashboards` | — |
| `GET` | `/api/dashboards/{dashboard_id}` | `get_dashboard` | — |
| `GET` | `/api/widgets` | `list_widgets` | query: `dashboard_id`, `component` |
| `GET` | `/api/widgets/{widget_id}/data` | `widget_data` | query: `project_id`, `from`, `to`, `fresh`, `selectors` (JSON text, URL-encoded), and for a remote table `filters`, `sort`, `distinct`, `offset`, `limit` |
| `GET` | `/api/dashboards/{dashboard_id}/selectors/{name}/values` | `selector_values` | query: `project_id` (repeat it, 1 to 10 times), `from`, `to`, `search`, `picked` (repeat it) |
| `POST` | `/api/dashboards` | `create_dashboard` | body: `title`, `group_id`, `after`, `selectors`, `widgets` → 201 |
| `PATCH` | `/api/dashboards/{dashboard_id}` | `update_dashboard` | body: `title`, `whole_group`, `group_id`, `after`, `selectors`; or `sidebar` |
| `POST` | `/api/dashboards/{dashboard_id}/duplicate` | `duplicate_dashboard` | optional body: `whole_group`, `group_id`, `where`, `project_id` → 201 |
| `POST` | `/api/dashboards/{dashboard_id}/archive` | `archive_dashboard` | body: `whole_group` (optional) |
| `POST` | `/api/dashboards/{dashboard_id}/restore` | `restore_dashboard` | body: `whole_group` (optional) |
| `GET` | `/api/projects/{project_id}/tabs` | `list_project_tabs` | — |
| `POST` | `/api/projects/{project_id}/tabs` | `add_project_tab` | body: `dashboard_id`, `after` → 201 |
| `POST` | `/api/projects/{project_id}/tabs/{dashboard_id}/remove` | `remove_project_tab` | — |
| `POST` | `/api/projects/{project_id}/tabs/{dashboard_id}/move` | `move_project_tab` | body: `after` |
| `POST` | `/api/dashboards/{dashboard_id}/widgets` | `add_widget` | body: the widget, `after` → 201 |
| `PATCH` | `/api/widgets/{widget_id}` | `update_widget` | body: fields to change |
| `POST` | `/api/widgets/{widget_id}/copy` | `copy_widget` | body: `dashboard_id`, `after`, `where`, `project_id` → 201 |
| `POST` | `/api/widgets/{widget_id}/archive` | `archive_widget` | — |
| `POST` | `/api/widgets/{widget_id}/restore` | `restore_widget` | — |
| `PUT` | `/api/dashboards/{dashboard_id}/view` | `view`, REST only: no MCP tool | body: `project_id` → `{"status":"saved"}` |
| `POST` | `/api/widgets/stream` | `widget_stream`, REST only: no MCP tool | body: `{"widgets":[{"widget_id","project_id","from","to","fresh","selectors"}]}`, at most 64 → `text/event-stream` |
| `POST` | `/api/widgets/preview` | `preview_widget`, REST only: no MCP tool | body: `component`, `props`, `source`, `project_id`, `from`, `to`, `dashboard_id`, `selectors` → `{columns, rows, truncated, approximate, problem, elapsed_ms}` |
| `POST` | `/api/widget-shares` | `create_widget_share`, REST only: no MCP tool | multipart: `widget_id`, `project_id` (optional), `from`, `to`, `archive_after`, `caption_project`, `caption_range`, `selection` (JSON text, `{"deployment":["cloud"]}`), `image`, `image_2x` → 201 |
| `GET` | `/api/widget-shares` | `list_widget_shares` | query: `widget_id`, `state` |
| `PATCH` | `/api/widget-shares/{id}` | `update_widget_share` | body: `archive_after` |
| `POST` | `/api/widget-shares/{id}/archive` | `archive_widget_share` | — |
| `POST` | `/api/widget-shares/{id}/restore` | `restore_widget_share` | body: `archive_after` (optional) |
| `GET` | `/api/widget-shares/{id}/image` | `widget_share_image`, REST only: no MCP tool | — (image/png, any state) |

### Streaming a dashboard's widgets

`POST /api/widgets/stream` loads up to 64 widgets in one request. Each item
takes what `GET /api/widgets/{widget_id}/data` takes, except a remote table's
`filters`, `sort`, `distinct`, `offset` and `limit`, which stay on the GET
route. `selectors` goes on each item as a JSON object rather than text
(`"selectors": {"deployment": ["cloud"]}`) and is checked against that
widget's own dashboard, so one request can mix dashboards. A bad body or more
than 64 widgets is a plain JSON error before anything streams. The answer is
Server-Sent Events, each event flushed as it is written:

```
event: widget
data: {"widget_id":12,"data":{"widget_id":12,"source_type":"query",…}}

event: widget
data: {"widget_id":13,"error":{"code":"not_found","message":"widget 13 is archived"}}

: keepalive

event: done
data: {}
```

- **One `widget` event per widget**, in the order they are ready, cached ones
  first: `data` is the GET route's body for that widget, byte for byte, and
  `error` carries the code and message the GET route would answer
  (`invalid`, `not_found`, `conflict`, `internal`). One widget's refusal
  never fails the others.
- **The cache is the GET route's**: the same entries and ages, and `fresh`
  asks for `REPORTING_REFRESH_MAX_AGE`.
- **Closing the request** stops every query of it still running; a widget it
  had not finished is not cached.
- **`: keepalive`** goes out every 15 seconds, and **`done`** ends the
  stream.

## Components

Each component reads the columns its query returns, by name: alias them
(`SELECT day AS x, count(*) AS y …`, or a `query` source's `rename`). A
column type is `number`, `text` or `day` (`YYYY-MM-DD`). A column marked
optional may be left out; a column the component does not read is refused,
except by `table`, which shows whatever the query returns. `format` is
`number`, `percent` (of a fraction: `0.25` reads 25%) or `duration` (of
seconds) everywhere it appears. `width` and `height` default to the
component's size below.

| Component | Accepts | Inputs: the columns the query returns | Props | Default width × height |
| --- | --- | --- | --- | --- |
| `stat` | `sql`, `query` | `value` number (an empty one shows "–", never 0); `previous` number, optional (shows the change; an empty one shows none); `x` day, optional (a sparkline under the number, which becomes the series' `aggregate`; an empty value is left out of both) | `format`, `aggregate` (`sum`, `last`, `avg`) | 3 × 3 |
| `line` | `sql`, `query` | `x` day, text or number (numbers plot to scale, ascending); `y` number; `series` text, optional (one line per value; keep it to 5 lines, one per chart color) | `format`, `curve` (`linear`, `monotone`, `step`) | 6 × 8 |
| `area` | `sql`, `query` | as `line` | `format`, `curve`, `stacked` | 6 × 8 |
| `bar` | `sql`, `query` | `x` text or day; `y` number; `series` text, optional | `format`, `horizontal`, `stacked` | 6 × 8 |
| `bar_list` | `sql`, `query` | `label` text; `value` number (a ranked list with an inline bar) | `format` | 6 × 8 |
| `pie` | `sql`, `query` | `label` text; `value` number; keep it to 5 slices, one per chart color, the rest grouped as `Other` | `format`, `donut` | 4 × 8 |
| `radar` | `sql`, `query` | `axis` text; `value` number; `series` text, optional | `format` | 4 × 8 |
| `radial` | `sql`, `query` | `label` text; `value` number; `max` number, optional (a ring toward a target) | `format` | 4 × 8 |
| `scatter` | `sql`, `query` | `x` number; `y` number; `series` text, optional; `size` number, optional | `format` | 6 × 8 |
| `funnel` | `sql`, `query` | `step` text; `value` number, in query order | `format` | 6 × 8 |
| `combo` | `sql`, `query` | `x` day or text; `bar` number; `line` number (two units on two axes) | `bar_format`, `line_format` | 6 × 8 |
| `heatmap` | `sql`, `query` | `x` text or day; `y` text or day; `value` number (a retention grid: cohort day × days since) | `format`, `labels` (print values in cells) | 6 × 10 |
| `calendar` | `sql`, `query` | `day` day; `value` number (a year of days) | `format` | 12 × 4 |
| `map` | `sql`, `query` | `country` text, ISO alpha-2; `value` number (unknown codes are listed under the map) | `format` | 6 × 8 |
| `treemap` | `sql`, `query` | `label` text; `value` number; `parent` text, optional (two levels, e.g. browser → version) | `format` | 6 × 8 |
| `sankey` | `sql`, `query` | `source` text; `target` text; `value` number (one row per flow; a name is one node in whichever column it appears, so a page that is a target and a source joins two stages; a row that would loop back is left out and listed under the chart) | `format` | 12 × 8 |
| `table` | `sql`, `query` (local mode only) | any columns, shown in query order; column names are the headers | `formats` (column → format), `colorscale` (columns shaded by value), `mode` (`local`, the default, or `remote`: [Filtering and paging a table](#filtering-and-paging-a-table)) | 6 × 10 |
| `markdown` | `md` | none | none | 12 × 2 |

`list_components` is the authority: it returns each component's props as a
JSON schema, and its `description` says when to use it. The input schemas of
`add_widget`, `update_widget` and `create_dashboard` carry the same contract,
and a call that breaks it is refused before it runs, with
`validating "arguments": …` and the field at fault.

`/app/gallery/components` draws every component with sample data, its
contract and a copyable `add_widget` snippet: point the owner there to pick
one by name.

**When a release removes a component,** its widgets stay, with `component`
null: `widget_data` answers `removed: true`. Such a widget can be switched to
another component with `update_widget`, resized, moved or archived. The new
`component` may come with `title`, `props` and `source` in the same call, and
the whole widget is checked against it; without a `component`, only `width`,
`height` and `after` can change, and it cannot be copied until it has a
component again. A component that comes back in a later release does not
reattach itself.

## Examples

At least one widget per component, each ready for `add_widget`: the component
in the heading, the block as the source's content (`query` for a JSON block,
`sql` for SQL, `md` for Markdown) and the props shown. A structured query
comes first; SQL appears only where it shows what a query cannot. Unless it
says otherwise, each follows both switchers.

### `stat` as a structured query

Views in the range against the period before: the stat returns `value` and
`previous_value`, and `rename` gives the second the name the component reads:

```json
{
  "query": {"kind": "stat", "table": "views", "metrics": [{"op": "count", "as": "value"}], "compare": "previous"},
  "rename": {"previous_value": "previous"}
}
```

Props: `{"format": "number"}`

### `stat` with a sparkline

Views in the range, with the days drawn under the number: a trend returns
`day`, which the component reads as `x`:

```json
{
  "query": {"kind": "trend", "table": "views", "metrics": [{"op": "count", "as": "value"}]},
  "rename": {"day": "x"}
}
```

Props: `{"format": "number", "aggregate": "sum"}`

### `line` as a structured query

Visitors per day, one line per kind (`web`, `app`, …): a trend returns `day`,
`series` and its metric:

```json
{
  "query": {"kind": "trend", "table": "views", "metrics": [{"op": "actors"}], "series": "kind"},
  "rename": {"day": "x", "actors": "y"}
}
```

Props: `{"curve": "monotone"}`

### `line` as a retention curve

The share of the range's signed-in users back on each day after their first:
a retention curve returns `offset` (a number, the days since the cohort day)
and `retention`, and a numeric `x` plots to scale:

```json
{
  "query": {"kind": "retention", "output": "curve", "identified_by": "user", "offsets": 30},
  "rename": {"offset": "x", "retention": "y"}
}
```

Props: `{"format": "percent", "curve": "linear"}`

### `area` as a structured query

Views per day, stacked by platform, an empty platform labelled:

```json
{
  "query": {"kind": "trend", "table": "views", "metrics": [{"op": "count"}], "series": "platform"},
  "rename": {"day": "x", "count": "y"},
  "labels": {"series": {"": "(none)"}}
}
```

Props: `{"stacked": true}`

### `bar` as a structured query

The ten most frequent product events, as horizontal bars:

```json
{
  "query": {"kind": "breakdown", "table": "product", "metrics": [{"op": "count"}], "dimensions": ["event_name"], "limit": 10},
  "rename": {"event_name": "x", "count": "y"}
}
```

Props: `{"horizontal": true}`

### `bar_list` as a structured query

Top pages by views:

```json
{
  "query": {"kind": "breakdown", "table": "views", "metrics": [{"op": "count"}], "dimensions": ["path"], "where": [{"column": "path", "op": "is_set"}], "limit": 10},
  "rename": {"path": "label", "count": "value"}
}
```

Props: `{"format": "number"}`

### `pie` as a structured query

Visitors by device, the four largest and the rest as `Other`:

```json
{
  "query": {"kind": "breakdown", "table": "views", "metrics": [{"op": "daily_sum", "of": "actors", "as": "value"}], "dimensions": ["device_label"], "limit": 4, "other": true},
  "rename": {"device_label": "label"},
  "labels": {"label": {"": "Unknown"}}
}
```

Props: `{"format": "number", "donut": true}`

### `radar` as a structured query

Views per weekday, Monday first, its labels the days' names:

```json
{
  "query": {"kind": "breakdown", "table": "views", "metrics": [{"op": "count", "as": "value"}], "dimensions": ["weekday"], "order": "weekday"},
  "rename": {"weekday": "axis"},
  "labels": {"axis": {"1 Mon": "Mon", "2 Tue": "Tue", "3 Wed": "Wed", "4 Thu": "Thu", "5 Fri": "Fri", "6 Sat": "Sat", "7 Sun": "Sun"}}
}
```

Props: `{"format": "number"}`

### `radial` as a structured query

Visitors by kind (`web`, `app`, …):

```json
{
  "query": {"kind": "breakdown", "table": "views", "metrics": [{"op": "actors", "as": "value"}], "dimensions": ["kind"]},
  "rename": {"kind": "label"}
}
```

Props: `{"format": "number"}`

### `radial`

"Signups this month, goal 100", with a `max` target: it follows the project
and is fixed to the calendar month:

```sql
SELECT 'Signups' AS label, count(*) AS value, 100 AS max
FROM product
WHERE project_id = :project AND event_name = 'signup'
  AND day >= date_trunc('month', current_date)
```

Props: `{"format": "number"}`

### `scatter` as a structured query

Per page, its views (`x`) against its visitors (`y`); `columns` drops the
page itself:

```json
{
  "query": {"kind": "breakdown", "table": "views", "metrics": [{"op": "count", "as": "x"}, {"op": "actors", "as": "y"}], "dimensions": ["path"], "where": [{"column": "path", "op": "is_set"}], "limit": 50},
  "columns": ["x", "y"]
}
```

Props: `{"format": "number"}`

### `funnel` as a structured query

The users who viewed a page, then signed up, then subscribed, each step
after the one before it: a funnel returns `step` and `value`:

```json
{
  "query": {
    "kind": "funnel",
    "by": "user",
    "sequence": true,
    "steps": [
      {"label": "Visited", "where": [{"column": "family", "op": "eq", "values": ["views"]}]},
      {"label": "Signed up", "where": [{"column": "event_name", "op": "eq", "values": ["signup"]}]},
      {"label": "Subscribed", "where": [{"column": "event_name", "op": "eq", "values": ["subscribed"]}]}
    ]
  }
}
```

Props: `{"format": "number"}`

### `combo` as a structured query

Views as bars and visitors as a line, per day: a breakdown by day returns
both metrics side by side:

```json
{
  "query": {"kind": "breakdown", "table": "views", "metrics": [{"op": "count", "as": "bar"}, {"op": "actors", "as": "line"}], "dimensions": ["day"], "order": "day", "limit": 1000},
  "rename": {"day": "x"}
}
```

Props: `{"bar_format": "number", "line_format": "number"}`

### `combo`

Visitors as bars and the bounce rate as a line: a join of two tables, on two
axes:

```sql
SELECT v.day AS x, v.visitors AS bar, s.bounces::DOUBLE / nullif(s.sessions, 0) AS line
FROM (SELECT day, count(DISTINCT actor_id) AS visitors
      FROM views
      WHERE project_id = :project AND day BETWEEN :from AND :to
      GROUP BY day) v
LEFT JOIN (SELECT day, count(*) AS sessions, count(*) FILTER (WHERE views = 1) AS bounces
           FROM sessions
           WHERE project_id = :project AND day BETWEEN :from AND :to
           GROUP BY day) s ON s.day = v.day
ORDER BY x
```

Props: `{"bar_format": "number", "line_format": "percent"}`

### `heatmap` as a structured query

Views by weekday and hour:

```json
{
  "query": {"kind": "breakdown", "table": "views", "metrics": [{"op": "count", "as": "value"}], "dimensions": ["weekday", "hour"], "order": "weekday", "limit": 1000},
  "rename": {"hour": "x", "weekday": "y"},
  "labels": {"y": {"1 Mon": "Mon", "2 Tue": "Tue", "3 Wed": "Wed", "4 Thu": "Thu", "5 Fri": "Fri", "6 Sat": "Sat", "7 Sun": "Sun"}}
}
```

Props: `{"format": "number"}`

### `heatmap` as a retention grid

Retention of signed-in users, cohort day by days since: a retention grid
returns a row per cohort and offset, and `columns` keeps the three the
component reads:

```json
{
  "query": {"kind": "retention", "output": "grid", "identified_by": "user", "offsets": 30},
  "rename": {"cohort": "x", "offset": "y", "retention": "value"},
  "columns": ["x", "y", "value"]
}
```

Props: `{"format": "percent", "labels": true}`

### `calendar` as a structured query

Views per day of the range:

```json
{
  "query": {"kind": "trend", "table": "views", "metrics": [{"op": "count", "as": "value"}]}
}
```

Props: `{"format": "number"}`

### `map` as a structured query

Visitors by country:

```json
{
  "query": {"kind": "breakdown", "table": "views", "metrics": [{"op": "daily_sum", "of": "actors", "as": "value"}], "dimensions": ["country"], "where": [{"column": "country", "op": "is_set"}], "limit": 250}
}
```

Props: `{"format": "number"}`

### `treemap` as a structured query

Views by browser, then version:

```json
{
  "query": {"kind": "breakdown", "table": "views", "metrics": [{"op": "count", "as": "value"}], "dimensions": ["browser", "browser_version"], "where": [{"column": "browser", "op": "is_set"}], "limit": 50},
  "rename": {"browser": "parent", "browser_version": "label"},
  "labels": {"label": {"": "Unknown"}}
}
```

Props: `{"format": "number"}`

### `sankey` as a structured query

Where the sessions went, three steps deep: paths returns `source`, `target`
and `value`, each step's pages a stage of their own:

```json
{
  "query": {"kind": "paths", "depth": 3, "limit": 30}
}
```

Props: `{"format": "number"}`

### `sankey`

Two stages from two tables: arrivals by referrer and page, then events by the
page they were sent from. The rows share the page names, so each page is one
node in the middle; each stage keeps its top rows:

```sql
SELECT * FROM (
  SELECT referrer_source AS source, path AS target, count(*) AS value
  FROM views
  WHERE project_id = :project AND day BETWEEN :from AND :to
    AND referrer_source IS NOT NULL AND path IS NOT NULL
  GROUP BY 1, 2 ORDER BY 3 DESC LIMIT 15
)
UNION ALL
SELECT * FROM (
  SELECT path, event_name, count(*)
  FROM product
  WHERE project_id = :project AND day BETWEEN :from AND :to AND path IS NOT NULL
  GROUP BY 1, 2 ORDER BY 3 DESC LIMIT 15
)
```

Props: `{"format": "number"}`

### `table` as a structured query

Top pages with views and visitors, the views column shaded. Column names
are the headers; a viewer filters and sorts the rows returned on the page:

```json
{
  "query": {"kind": "breakdown", "table": "views", "metrics": [{"op": "count", "as": "Views"}, {"op": "actors", "as": "Visitors"}], "dimensions": ["path"], "where": [{"column": "path", "op": "is_set"}], "limit": 100},
  "rename": {"path": "Page"}
}
```

Props: `{"formats": {"Views": "number", "Visitors": "number"}, "colorscale": ["Views"]}`

### `markdown`

A note at the top of a dashboard, as an `md` source:

```markdown
**Visitors** count each person once per day. Today's figures grow as its
events arrive.
```

Props: `{}`

### Percentiles from measures

A `query` source's `percentile` metric reads a percentile without SQL
([twillingate.md](twillingate.md#structured-queries)), as the Web Vitals and
Measures system dashboards do. In SQL, read it from the histogram: `bucket`
is a sample's log-scale bucket, and a sampled row counts `1 / sample_rate`
times. A name sent as two kinds (`measure`) is two series, so group by both.
p75 per metric:

```sql
WITH h AS (SELECT event_name, measure, bucket, sum(1 / sample_rate) AS w
           FROM measures
           WHERE project_id = :project AND day BETWEEN :from AND :to
           GROUP BY 1, 2, 3),
     c AS (SELECT *, sum(w) OVER (PARTITION BY event_name, measure ORDER BY bucket) AS run,
                     sum(w) OVER (PARTITION BY event_name, measure) AS total FROM h)
SELECT event_name, measure,
       min(CASE WHEN bucket = -1000 THEN 0 ELSE 2 * pow(1.04, bucket) / 2.04 END)
         FILTER (WHERE run >= 0.75 * total) AS p75,
       sum(w) AS est_count
FROM c GROUP BY 1, 2
```

Use `0.5` or `0.95` for p50 or p95, add `day` to the grouping and the
`PARTITION BY` for one value per day, and `browser`, `device` or an
`attr_<key>` column for one per value. The mean is exact:
`sum(value / sample_rate) / sum(1 / sample_rate)`. A `time` measure is in
milliseconds; show it with the `number` format and put "(ms)" in the title,
since `duration` renders seconds.

## Parameters and ranges

A `sql` source can use three named parameters, and beside them only the names
of its dashboard's selectors:

| Parameter | Value | Using it means |
| --- | --- | --- |
| `:project` | the selected project's id, a BIGINT | the widget follows the project switcher, and its tables hold that project's rows only |
| `:from` | the first day of the selected range, a DATE | the widget follows the range switcher |
| `:to` | the last day of the selected range, a DATE | the widget follows the range switcher |

| | SQL uses it: follows the switcher | SQL does not: fixed |
| --- | --- | --- |
| **project** | `WHERE project_id = :project` | one project (`WHERE project_id = 7`), several, or all (`GROUP BY project_id`) |
| **range** | `WHERE day BETWEEN :from AND :to` | all time, a window relative to now (`day >= current_date - 364`), or set dates (`DATE '2026-01-01'`) |

A project's page has no project switcher: a tab there gives every widget
that follows the project that project. A widget that does not follow it shows
the same data on every project page.

The page offers these range presets; the multi-day ones are whole days and
leave out today, which is still filling:

| Id | Label | `:from` → `:to` |
| --- | --- | --- |
| `today` | Today | today → today |
| `yesterday` | Yesterday | yesterday → yesterday |
| `7d` | Last week | today − 7 → yesterday |
| `30d` | Last month | today − 30 → yesterday |
| `90d` | Last 90 days | today − 90 → yesterday |
| `custom` | Custom… | the dates the viewer picks |

The API never takes a preset: `widget_data` takes `from` and `to`, required
for a widget that follows the range and ignored otherwise, with `from` ≤
`to`, at most 365 days apart, and `from` not after today; a `to` after today
is clamped to today. Days are UTC (`timezone` on `list_dashboards`): "today"
is the UTC date, whatever the viewer's clock says.

### Selector parameters

Each of the dashboard's selectors is a parameter of its `sql` widgets, by its
`name`: `:deployment` is a `VARCHAR[]` of the values the viewer picked.
**All**, nothing picked, is the **empty list**, never NULL:

```sql
AND (len(:deployment) = 0 OR list_contains(:deployment, attr_deployment))
```

An `attr_` column still errors on a project that never sent the attribute,
even at All ([Rules](#rules)).

A `query` widget needs no change: for each selector it follows with values
picked, its query gains `{"column": <the selector's column>, "op": "in",
"values": [...]}` ahead of its own `where` (on a funnel or a `paths` query,
on every step). An attribute no event in the range carries matches nothing:
the widget shows no rows, not an error.

`widget_data` takes the picked values as `selectors`, JSON text of name to a
list of values, `{"deployment": ["cloud", "self-hosted"]}`, at most 100
values per selector; a stream item takes the same as an object. An absent
name or an empty list is All. A name the widget's dashboard does not declare
is refused (`dashboard 12 has no selector x`); a selector the widget does not
follow is ignored, so a page sends one `selectors` object to every widget.

A dashboard with a Deployment selector, a `query` stat and a `sql` bar list
both following it:

```json
{"title": "Deployments",
 "selectors": [{"name": "deployment", "label": "Deployment", "column": "attr_deployment"}],
 "widgets": [
  {"component": "stat", "title": "Visitors",
   "source": {"type": "query", "content": "{\"query\":{\"kind\":\"stat\",\"table\":\"views\",\"metrics\":[{\"op\":\"actors\",\"as\":\"value\"}]}}"}},
  {"component": "bar_list", "title": "Top pages",
   "source": {"type": "sql", "content": "SELECT path AS label, count(*) AS value FROM views WHERE project_id = :project AND day BETWEEN :from AND :to AND (len(:deployment) = 0 OR list_contains(:deployment, attr_deployment)) GROUP BY path ORDER BY value DESC LIMIT 10"}}
 ]}
```

`get_dashboard` then reports `"follows_selectors": ["deployment"]` on both.
`widget_data` with `"selectors": "{\"deployment\": [\"cloud\"]}"` runs the
stat's query with `"where": [{"column": "attr_deployment", "op": "in",
"values": ["cloud"]}]` and binds the bar list's `:deployment` to `['cloud']`.

## Layout and groups

A dashboard's widgets are one ordered list that fills a 12-column grid left to
right, wrapping to the next row when a widget does not fit. Nothing backfills a
gap, so a 6 × 8 chart followed by four 3 × 3 stats puts the stats in a 2 × 2
block beside the chart.

- **`width`** is columns out of 12, from 1 to 12: 3 is a quarter, 4 a third,
  6 a half, 12 the full width. A narrow grid draws fewer columns: below
  900px a widget up to 6 wide takes half the row and a wider one the whole
  row; below 640px only widgets up to 3 wide share a row, two by two.
- **`height`** is rows of 40px, from 1 to 12: 3 is about 120px, 8 about
  320px, at every screen width.
- **`after`** places a widget: a widget id on the same dashboard puts it
  right after that one, `0` puts it first, and leaving it out puts it last
  (`add_widget`, `copy_widget`) or leaves it where it is (`update_widget`).
- **`after` on a dashboard** follows what the id it names is. On
  `update_dashboard`: a dashboard in the *same* group moves this one among
  that group's tabs; a dashboard in *another* group moves this one's *whole
  group* to sit right after that other group in the sidebar; `0` moves it
  (or its whole group) to the top; naming itself is a no-op. On
  `create_dashboard` nothing else moves: the new dashboard goes right after
  the named dashboard's whole group, or, with a `group_id`, right after
  that tab.
- **`group_id`** says which group a dashboard is in. On `create_dashboard`,
  a `group_id` from `list_dashboards` adds the new dashboard as a tab of
  that group (`after` then names a tab there, `0` first); omitted, it starts
  a group of its own. On `update_dashboard`, a `group_id` moves the
  dashboard into that group as a tab, and `group_id: 0` takes it out as a
  group of one, its `group_id` its own id. When a dashboard leaves a group
  whose `group_id` is its own id, the tabs left behind take the id of their
  first live tab: a group's id can change, so read it before using it.

A two-tab dashboard, in two calls:

```
create_dashboard {"title": "Overview"}                  → id 1001, group_id 1001
create_dashboard {"title": "Detail", "group_id": 1001}   → id 1002, group_id 1001
```

The sidebar shows one entry, "Overview" (the group's first live dashboard),
with two tabs. `update_dashboard` with `whole_group` and a `title` names the
group and leaves the dashboards' own titles alone:

```
update_dashboard {"dashboard_id": 1001, "whole_group": true, "title": "Ops"}   → group_title "Ops"
```

A group of one live tab has one name, its tab's title: `whole_group` with a
`title` retitles that tab too, and a `title` on that tab renames a named
group with it. A tab that joins such a group keeps the group's name, and
restoring an archived tab brings back the name the group had. A group name
can be replaced, never cleared; a system or archived dashboard cannot be
renamed. Duplicating a named group with `whole_group` names the copy with the
same name and " (copy)". A dashboard title and a group name need at least 2
characters (trimmed).

## Project tabs and the sidebar

A dashboard is reached two ways: by its group's entry in the sidebar, and as
a tab of a project's page (`/app/projects/{project_id}`).

- **Each project keeps its own list of tabs**, in one order, system and user
  dashboards alike: `list_project_tabs` lists it, and `add_project_tab`,
  `remove_project_tab` and `move_project_tab` change one project's page and
  no other. Any tab can be moved or removed; a system tab added back goes
  last unless `add_project_tab` says `after`. A user dashboard's last tab
  can be removed too: it stays in the sidebar.
- **Every dashboard has two flags,** listed by `list_dashboards`:
  - `sidebar`: its group is in the sidebar. Only a system group leaves it:
    `update_dashboard` with `sidebar` writes every member of the group, and
    its tabs stay on project pages. On your own dashboards it is always
    true, and `update_dashboard` refuses to set it.
  - `project_tab`: a project created from now on gets this system dashboard
    as a tab. Only a release sets it; it is always false on your own.
- **How tabs appear:** a new project gets every system dashboard with
  `project_tab` and none of your own, which `add_project_tab` adds to one
  project at a time. A system dashboard a new release adds goes onto every
  existing project once, as its last tab; a system tab you removed stays
  removed. Archiving a user dashboard takes it off every project page, and
  restoring it puts it back where it was.

Replacing a system dashboard on a project's page, in four calls:

```
duplicate_dashboard {"dashboard_id": 1, "whole_group": true}   → id 1001, a user group
update_dashboard {"dashboard_id": 1, "sidebar": false}          → Reports leaves the sidebar
add_project_tab {"project_id": 3, "dashboard_id": 1001}         → project 3 gains the copy, last
remove_project_tab {"project_id": 3, "dashboard_id": 1}         → and loses the system Views tab
```

## Sharing a widget

A share is a frozen picture of one widget, public at
`CONSOLE_URL/share/<id>`. The console captures the widget as two PNGs and
uploads them (a card's "…" menu, Share…); the server stores them under a new
UUIDv7 and never runs the widget's query again. The project, the range and
the picked selector values are part of the picture, so none changes
afterwards: a new picture is a new link. The id is unlisted, not secret:
anyone with the link can open it, and nothing lists shares publicly. Links
are built from `CONSOLE_URL` (default `INGEST_URL`); with neither set,
creating a share is refused with "set CONSOLE_URL to share widgets". A
console on a LAN or tailnet exposes only `/share/*` to the internet with a
proxy rule
([deployment.md](deployment.md#shared-widgets-on-a-private-console)).

An agent cannot create a share, since only a browser captures the picture:
it lists, re-dates, archives and restores them. Three routes serve a share,
with no token:

| Route | Answers |
| --- | --- |
| `/share/<id>` | A page with no script: the image, the day the snapshot was taken, and link-preview tags that unfurl it as a large image card; `noindex` |
| `/share/<id>.png` | The 1200×630 image |
| `/share/<id>@2x.png` | The 2400×1260 image |

An unknown or archived share answers 404 on all three, and so does one whose
archive date has passed. The page's captions name only what the widget
follows: the project, the range, and each selector it followed that had
values.

**Archiving.** `archive_after` is `7d`, `30d` (the default), `90d`, `365d`,
or no date: `project` for a share with a project (it stays until the project
is deleted) and `never` for one without (until archived by hand); each
refuses the other. A dated share answers 404 from its `archive_at` on, and
the next daily pass archives it. The date can be changed on a live share
(`update_widget_share`, counted from now) and is asked again on restore
(`restore_widget_share`, default `30d`). The page and images are served
`no-cache`, so archiving takes effect at once; only the copy a platform took
when it unfurled the link is beyond recall.

**A share outlives its widget, not its project.** It keeps its own copy of
the title, the project name and the images, so archiving, purging or deleting
the widget or its dashboard leaves it up; `list_widget_shares` then gives
`widget_id`, `dashboard_id` and `dashboard_title` as `null`. Archiving the
project leaves its shares up too. Deleting the project, with `project delete`
or by the purge, deletes its shares, live and archived; a share with no
project is never deleted that way. A share has no project when it was made on
a dashboard without a project switcher whose `query` widgets pin none.

The console lists shares at `/app/shares` (`?widget=<id>` for one widget's).

Creating a share is REST only (`POST /api/widget-shares`, multipart). It is
refused (`400 invalid`) when an image is not a PNG of exactly its size or is
over 5 MB, when the range spans more than 365 days or ends after today, and
when `archive_after` is not one of the values the share takes; an unknown or
archived widget, or an unknown project, is a `404`. `caption_project` and
`caption_range` (`1` or `0`, default `1`) say whether the page names the
project and the range; without `project_id`, `caption_project` is always
false. `list_widget_shares` reports both as booleans.

## Archiving and the purge

Archiving is how to undo, and the only way to remove anything:

- `archive_widget` hides a widget in place; `restore_widget` puts it back
  where it was. An archived widget keeps its name, so the name stays taken,
  and it cannot be updated or copied until restored.
- `archive_dashboard` archives a user dashboard with its widgets: it leaves
  the sidebar and every project page. `restore_dashboard` brings it back
  where it was in both (its project tabs are kept while it is archived).
  `whole_group` archives every live member of the group, or restores every
  archived one, including one archived on its own earlier.
- Both refuse a system dashboard, and system widgets cannot be archived.
- `list_dashboards` and `list_widgets` include archived items with their
  `archived_at`, so you can find one to restore. `get_dashboard` still opens
  an archived dashboard, with only its live widgets and its group's live
  tabs.
- `archive_widget_share` takes a share down at once: its page and images
  answer 404 until `restore_widget_share` puts it back at its old URL with a
  new archive date.
- In the console, `/app/archive` lists archived dashboards, shares and
  projects, and `/app/gallery/dashboards` lists the system groups, hidden
  ones included.

Archived projects, dashboards, widgets and widget shares are **deleted
`RETENTION_ARCHIVED_DAYS` after archiving** (default 30; `0` keeps them
forever) by the daily pass, which runs at each start and then daily at
03:00 UTC. A purged dashboard takes its widgets with it, and leaves their
shares up. A purged project takes all of its data: its event files, ingest
keys and widget shares. Nothing returns the purge date; it follows from
`archived_at` and `list_dashboards`' `purge_after_days`.

## Refusals and fixes

A refusal is a tool error over MCP and `400 invalid` over HTTP unless noted;
its message names what to change. In `create_dashboard` it starts with the
widget's name (`widget visitors: …`), and nothing is created. The rows below
are the ones whose fix is more than the message says.

| Refusal | Fix |
| --- | --- |
| query source: json: unknown field "metric" | A `query` source's content is `{"query": {…}, "rename": {…}, "labels": {…}, "columns": […], "project_id": …}`, each query field as [structured queries](twillingate.md#structured-queries) spells it. |
| rename: sessions is not a column of the query; its columns are day, actors | `rename` maps the query's own output columns. |
| labels.status: not a column of the query; its columns are label, value | `labels` keys on a column's name after `rename`, and labels a text column only. |
| a remote table takes sql only; a query source needs props.mode "local" | Drop `mode`, or write the table's source as `sql`. |
| stat.value: the query's column is text, not number | Rename a column of that type onto the input: a metric for a number, `day` for a day. |
| sql uses :path; widgets get only :project, :from and :to | Write the value into the SQL, or use one of the three; to pick it on the page, declare a selector named `path` on the dashboard. |
| dashboard 12 has no selector campaign | `selectors` names a selector the widget's dashboard does not declare; `get_dashboard` lists its `selectors`. A selector the widget does not follow is fine. |
| selectors: pass the dashboard_id whose selectors they are | A preview takes `selectors` only with the `dashboard_id` they belong to. |
| sql uses :deployment; widgets get only :project, :from and :to, and this dashboard's selector :campaign | The SQL reads a selector this dashboard does not declare: add it with `update_dashboard`, or read one it has. `copy_widget` and `restore_widget` refuse such a widget the same way. |
| widget count (12) reads :deployment, which these selectors no longer have; change its sql or archive it first (`409 conflict`) | A selector a live `sql` widget reads cannot be removed or renamed. Keep its `name` (its `label` and `column` can change), or change the widget first. |
| selectors[0].column: day is a day column; a selector picks text values | A selector's column is a text filter column of `events` or `attr_<key>`. |
| line.y: "n/a" is not number | Return a number, a `YYYY-MM-DD` day or text as the input asks; `CAST(… AS DOUBLE)` where needed. An empty value (SQL `NULL`) always passes. |
| Catalog Error: Table with name … does not exist! …; widget SQL is DuckDB SQL over events, views, product, measures, checks, sessions, identities and aliases; see docs://reporting | The SQL names a table, column or function DuckDB does not have here, or does not parse: write it over the eight [Tables](#tables). |
| read_parquet() is not allowed (only range, generate_series and unnest are); SQL here reads only the tables events, views, product, measures, checks, sessions, identities and aliases, by their plain names, and its own WITH names | A widget never reads a file itself. The same refusal names a schema-qualified table (`main.events names a schema`: write `events`, scoped by `:project`) and any other table (`"x" is not a table here`). |
| sql must be a single statement; remove what follows the ';' | One `SELECT` (or `WITH … SELECT`). An unterminated string or comment and an unmatched `(` or `)` are refused too. |
| the query ran out of the SQL engine's memory limit … | Count the rows of a `GROUP BY` subquery rather than `count(DISTINCT …)` over a large group, or narrow the range. |
| the event files changed under the query on every attempt … | The daily pass was rewriting the files the query read; retry in a moment. |
| validating "arguments": … (an MCP input schema error) | The path is the schema's, not the widget's: for `create_dashboard` it points into `widgets/items`, not at a particular widget, so find the value it names in your own input. Over REST the same mistake gets the server's own refusal. |
| after 7 is not a widget on dashboard 1001 | Name a widget on the same dashboard, `0` for first, or leave `after` out for last. |
| after 7 is archived; name a live widget (or: a live dashboard) | `after` never names an archived item: name a live one, or restore it first. |
| group 5 has no live user dashboard | Give a `group_id` from `list_dashboards` naming a group with a live user dashboard; a system group cannot be joined. |
| after 7 is not a member of group 5 | With a `group_id`, `after` names a live dashboard in that group, `0` for its first tab. |
| after 7 is not a user dashboard | Without a `group_id`, `after` names a live user dashboard, `0` for the top. |
| dashboard 1 is a built-in dashboard and is never archived; update_dashboard {sidebar: false} takes its group out of the sidebar | Hide a system group with `update_dashboard` `{sidebar: false}`, show it with `{sidebar: true}`. |
| dashboard 1001 is your own: your own dashboards are always in the sidebar; archive_dashboard takes one away | `sidebar` is for system dashboards only. |
| sidebar goes on its own; give title, after, group_id or selectors in another call | Send `sidebar` without `title`, `after`, `group_id` or `selectors`. |
| after 7 is not one of project 1's tabs | Name a tab of that project, `0` for the first, or (in `add_project_tab`) leave `after` out for last. |
| dashboard 1001 is archived; restore_dashboard first | Updating, adding to or duplicating an archived dashboard is refused. For a widget: widget 42 is archived; restore_widget first. |
| widget 42's component was removed; set component first | `update_widget` with a `component`; see [Components](#components). |
| the sql uses :project; pass project_id (or: uses :from or :to; pass from and to) | `preview_widget` only: pass them. |
| widget 42 follows the project switcher; pass project_id | Pass `project_id` to `widget_data`. For the range: widget 42 follows the date range; pass from and to. |
| whole_group renames the group; it takes no after, group_id or selectors | Send `whole_group` with `title` alone; move the dashboard or set its selectors in another call. |
| dashboard 1001 changed while placing this widget; try again (`409 conflict`) | Another write placed a widget or dashboard at the same spot; call again. |
| `404 not_found` | The dashboard, widget or project id does not exist; `list_dashboards`, `list_widgets` and `list_projects` name them. `widget_data` on an archived widget is a 404 too, and so is `remove_project_tab` or `move_project_tab` of a dashboard that is not a tab of the project. |

**After an update.** A widget whose query no longer runs, or whose rows no
longer fit its component, refuses in `widget_data` with the reason, ending
"if this started after an update, see the release notes at
https://github.com/dmtrkzntsv/twillingate/releases". `reporting_guide` names
the running version and links its notes, which name renamed columns and
removed components. Rewrite the source with `update_widget`, or switch a
removed component's widgets to another (`list_widgets` with `component`
finds them), then check each with `widget_data`. System dashboards are fixed
by the release itself.
