import { getAuthHeader, refreshAccess, reportUnauthorized } from './auth'
import type { Filter } from './table-view'

/** A 4xx/5xx from the API: `{"error":{"code","message"}}` (api-contract.md). */
export class ApiError extends Error {
  status: number
  code?: string

  constructor(status: number, message: string, code?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

/** What a failed call tells the person: the server's refusal, or why none came (a failed `fetch` is a TypeError). */
export function errorMessage(err: unknown): string {
  if (err instanceof TypeError) return "Couldn't reach the server"
  return err instanceof Error ? err.message : String(err)
}

async function errorFrom(res: Response): Promise<ApiError> {
  try {
    const body = (await res.json()) as { error?: { code?: string; message?: string } }
    return new ApiError(res.status, body.error?.message ?? res.statusText, body.error?.code)
  } catch {
    return new ApiError(res.status, res.statusText)
  }
}

function request(path: string, init?: RequestInit): Promise<Response> {
  const headers = new Headers(init?.headers)
  const auth = getAuthHeader()
  if (auth) headers.set('Authorization', auth)
  return fetch(path, { ...init, headers })
}

/**
 * Sends a request to an API route, adding the Authorization header when
 * there is one. On a 401 it refreshes the access token once and retries; if
 * that also fails (or there was nothing to refresh with) it reports the
 * failure. A non-2xx answer throws an `ApiError`.
 */
async function send(path: string, init?: RequestInit): Promise<Response> {
  let res = await request(path, init)
  if (res.status === 401 && (await refreshAccess())) {
    res = await request(path, init)
  }
  if (!res.ok) {
    if (res.status === 401) reportUnauthorized()
    throw await errorFrom(res)
  }
  return res
}

/** Calls an API route and reads its JSON answer (see `send` for auth and refusals). */
export async function api<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await send(path, init)
  if (res.status === 204) return undefined as T
  return (await res.json()) as T
}

/** Calls an API route that answers a file, such as a PNG, and returns it as a Blob. */
async function apiBlob(path: string): Promise<Blob> {
  return (await send(path)).blob()
}

export interface DashboardInfo {
  dashboard_id: number
  title: string
  owner: 'system' | 'user'
  group_id: number
  /** The group's name, on every member of a named group; absent otherwise (group names D2). */
  group_title?: string
  /** The project its viewer last chose; the range is the browser's (stored-range.ts). */
  project_id?: number
  widgets: number
  /** The dashboard's group is in the sidebar; the same on every member. */
  sidebar: boolean
  /** Every project created from now on gets this built-in as a tab; set by the release, always false on the user's own. */
  project_tab: boolean
  archived_at?: string
}

/** One tab of a dashboard's group: enough to link to it and label it (tabs D18). */
export interface DashboardTab {
  dashboard_id: number
  title: string
}

export interface DashboardsResponse {
  timezone: string
  dashboards: DashboardInfo[]
  /** Days until an archived dashboard is purged; absent when retention is off (D17a). */
  purge_after_days?: number
  /** RETENTION_SPAM_DAYS: days until a submission marked as spam is deleted; absent when 0 (kept until marked as not spam). */
  spam_purge_after_days?: number
  /** How often a dashboard with auto-refresh on reloads: max(REPORTING_CACHE_MAX_AGE, REPORTING_REFRESH_MAX_AGE); absent when both are 0. */
  auto_refresh_seconds?: number
  /** CONSOLE_URL, where /mcp is; absent when it is not set. */
  console_url?: string
}

/** A widget's source: SQL or a structured query (JSON) for the chart components, Markdown for the markdown one. */
export interface WidgetSource {
  type: 'sql' | 'query' | 'md'
  content: string
}

export interface Widget {
  widget_id: number
  dashboard_id: number
  name: string
  component: string | null
  title?: string
  width: number
  height: number
  props: Record<string, unknown>
  source: WidgetSource
  follows_project: boolean
  follows_range: boolean
  /** The names of the dashboard's selectors this widget narrows by; always an array. */
  follows_selectors: string[]
  archived_at?: string
}

/** A picker the dashboard's page shows beside the switchers: values of `column` a viewer narrows the widgets to. */
export interface Selector {
  name: string
  label: string
  column: string
}

/** One value a selector offers, with its event count over the projects and range asked for (0 for a picked value they lack). */
export interface SelectorValue {
  value: string
  count: number
}

export interface DashboardDetail extends Omit<DashboardInfo, 'widgets'> {
  follows_project: boolean
  follows_range: boolean
  /** The pickers the page shows, in order; always an array. */
  selectors: Selector[]
  widgets: Widget[]
  /** The group's live members, in order, this dashboard included; always an array (tabs D18). */
  tabs: DashboardTab[]
}

/** One tab of a project's page (a dashboard shown with the project pinned). */
export interface ProjectTab {
  dashboard_id: number
  title: string
  owner: 'system' | 'user'
  group_id: number
}

export interface SqlData {
  columns: string[]
  rows: string[][]
  truncated: boolean
  /** The columns any value of which is an estimate, shown with "≈"; absent when every value is exact. */
  approximate?: string[]
}

export interface MarkdownData {
  markdown: string
}

export interface WidgetData {
  widget_id: number
  source_type: 'sql' | 'query' | 'md'
  project_id?: number
  from?: string
  to?: string
  cached_at?: string
  refresh_after?: string
  removed: boolean
  data: SqlData | MarkdownData | null
  /** A remote table's place in the whole result: `matched` rows after the filters, `total` before them. */
  page?: PageInfo
}

export interface PageInfo {
  offset: number
  limit: number
  matched: number
  total: number
  sort?: string
  distinct?: string
  filters: Filter[]
}

export interface WidgetDataQuery {
  project_id?: number
  from?: string
  to?: string
  fresh?: boolean
  /** The values picked of the selectors the widget follows; sent to the GET route as JSON text. */
  selectors?: Record<string, string[]>
  /** Client only, never sent: the column of each selector in `selectors`, so a cached answer is keyed by the filter it ran, not only its name. */
  selector_columns?: Record<string, string>
  // A remote table's view (filters as JSON, sort as `column:asc|desc`); other widgets refuse them.
  filters?: string
  sort?: string
  distinct?: string
  offset?: number
  limit?: number
}

/** One widget of a stream request: what the GET route takes, without a remote table's view. */
export interface WidgetStreamItem {
  widget_id: number
  project_id?: number
  from?: string
  to?: string
  fresh?: boolean
  selectors?: Record<string, string[]>
}

export interface SaveViewBody {
  project_id: number
}

/**
 * The update_dashboard body a move sends: `after` names a live dashboard
 * (0 for first); `group_id` regroups, 0 taking the dashboard out as its
 * own group (tabs D6-D8; D15).
 */
export interface MoveBody {
  group_id?: number
  after?: number
}

/**
 * The update_widget body a drag sends: a new place (`after` a live widget
 * of the same dashboard, 0 for first) or a new size. Either runs no query.
 */
export interface WidgetLayoutBody {
  after?: number
  width?: number
  height?: number
}

/** The add_widget body: the server validates it whole. */
export interface WidgetBody {
  component: string
  title?: string
  props?: Record<string, unknown>
  source: WidgetSource
}

/** The update_widget body an edit sends: only the fields that changed. A component alone fills a removed widget's. */
export interface WidgetContentBody {
  component?: string
  title?: string
  props?: Record<string, unknown>
  source?: WidgetSource
}

/** The preview body: an unsaved widget's SQL or structured query run with the project and range the editor holds. */
interface PreviewBody {
  component: string
  props?: Record<string, unknown>
  source: { type: 'sql' | 'query'; content: string }
  project_id?: number
  from?: string
  to?: string
  /** The dashboard whose selectors `selectors` names; `selectors` is refused without it. */
  dashboard_id?: number
  selectors?: Record<string, string[]>
}

/** What a preview answers: the rows, or the problem that kept them (the widget's own, not the request's). */
export interface PreviewResult extends SqlData {
  problem?: string
  elapsed_ms: number
}

/** A widget as GET /api/widgets lists it: with its dashboard and place, archived ones included. */
export interface ListedWidget extends Widget {
  dashboard: DashboardInfo
  position: number
}

export interface Project {
  project_id: number
  name: string
  archived?: boolean
  /** When it was archived (RFC 3339); absent while live. */
  archived_at?: string
  allowed_origins: string[]
  /** Whether the project's new form submissions are checked for spam; on unless it turned the check off. */
  spam_filter?: boolean
}

/** One origin's availability monitor; empty strings mean unknown. */
export interface Monitor {
  origin: string
  enabled: boolean
  /** How often it is actually checked: the project's one check per interval goes round its enabled monitors. 0 when off. */
  check_every_seconds: number
  /** The page the check requests on the origin; empty for the root. */
  path: string
  contains: string
  /** Another of the project's origins the check must be redirected to; empty when the origin may answer itself. */
  redirect_to: string
  /** Redirect hops the last answered check followed. */
  redirects: number
  cert: { expires_at: string; issuer: string; valid: boolean; error: string; checked_at: string }
  /** The latest availability check, scheduled or manual; checked_at is empty before the first. */
  last: { checked_at: string; up: boolean; status: number; reason: string; error: string; ms: number }
  /** The last manual check; running while requested_at is set and finished_at is empty or before it. Its result is in last. */
  check: { requested_at: string; finished_at: string }
}

/** A main domain's last reading, which the enabled monitors' origins on it share. */
export interface MonitorDomain {
  domain: string
  origins: string[]
  expires_at: string
  checked_at: string
}

/** A project's monitoring (GET /api/projects/{id}/monitors): every origin a check can target, on or off. */
export interface Monitors {
  /** Seconds between the project's checks (MONITOR_INTERVAL); its enabled monitors take turns, see check_every_seconds. */
  interval_seconds: number
  timeout_seconds: number
  /** Monitoring is off on this install: nothing runs and a check on demand is refused. */
  paused: boolean
  monitors: Monitor[]
  domains: MonitorDomain[]
}

export interface MonitorBody {
  origin: string
  enabled?: boolean
  path?: string
  contains?: string
  redirect_to?: string
}

export interface IngestKey {
  project_id: number
  label: string
  key: string
  state: 'active' | 'disabled'
  /** The tag that installs the script with this key. */
  snippet?: string
}

/** When a share archives itself; with no date, `project` for a share with a project and `never` for one without. */
export type ArchiveAfter = '7d' | '30d' | '90d' | '365d' | 'project' | 'never'
export type ShareState = 'live' | 'archived'

/** A public link to one widget's image over a range: its page, its two images, and when it archives itself. */
export interface WidgetShare {
  id: string
  url: string
  image_url: string
  image_2x_url: string
  /** Null once the widget is purged; the share keeps its title and range. */
  widget_id: number | null
  dashboard_id: number | null
  dashboard_title: string | null
  /** Null for a share with no project, taken from a dashboard with none to share under. */
  project_id: number | null
  project_name: string | null
  from: string
  to: string
  title: string
  /** Whether the share's page names the project, and the range: only what the widget followed. */
  caption_project: boolean
  caption_range: boolean
  created_at: string
  /** Null for a share with no date: it lives as long as its project, or with none until archived. */
  archive_at: string | null
  archived_at: string | null
}


/** A limit in force: a setting (with its environment variable and default) or one of the wire format's fixed limits. */
interface Limit {
  group: 'retention' | 'ingest' | 'alerts'
  name: string
  /** Absent for a fixed limit. */
  setting?: string
  /** In unit. */
  value: number
  /** Absent for a fixed limit. */
  default?: number
  /** Absent for a count or a plain number. */
  unit?: 'days' | 'bytes' | 'characters' | 'seconds'
  /** What 0 means when it is not the number: kept forever. */
  zero?: string
  description: string
}

/** The events in the event files from `from` through `to` (the 30 days ending today, UTC), of every family and project. */
interface Events30d {
  count: number
  from: string
  to: string
}

/**
 * The instance-wide AI the form spam filter uses (`ai_status`): whether AI_DSN is set and how (`mode` null when not),
 * whether it can be used, whether a connected cloud is unreachable for now (`paused`: new submissions go to the inbox
 * unchecked; always false on a console-only server), the connected cloud account, the models (empty for a kind turned
 * off) and the latest failed check's error.
 */
export interface AIStatus {
  configured: boolean
  mode: 'openrouter' | 'cloud' | null
  connected: boolean
  paused: boolean
  account: string
  models: { chat: string; decision: string }
  last_error: string
}

/**
 * The limits answer: the limits in force, the events of the last 30 days (absent when the server could not count
 * them), and whether INGEST_DISABLED refuses every ingest route (absent from a server older than the switch).
 */
interface LimitsResponse {
  limits: Limit[]
  events_30d?: Events30d
  ingest_disabled?: boolean
}

export interface UsageDay {
  day: string
  views: number
  events: number
  measures: number
  /** The availability monitor's rows, not the site's traffic: leave them out of its sums. */
  checks: number
  /** The project's event file bytes as the daily pass measured them that day; null on a day not measured. */
  total_bytes: number | null
}

export interface ProjectUsage {
  project_id: number
  series: UsageDay[]
  totals: { views: number; events: number; measures: number; checks: number }
  /** When the newest event in the project's files arrived, whatever the range; null with none. */
  last_received_at: string | null
  /** The oldest day the project's event files hold; null with none. */
  first_day: string | null
  /** The event file bytes the daily pass last measured (it also runs at start), measured_at a UTC day; null until the first measurement. */
  size: { total_bytes: number; measured_at: string } | null
}

interface UsageResponse {
  from: string
  to: string
  database_bytes: number
  /** The database file's size per day as the daily pass measured it; null on a day not measured. */
  database_series: { day: string; bytes: number | null }[]
  projects: ProjectUsage[]
}

export interface CreateProjectBody {
  name: string
  allowed_origins?: string[]
  /** update_project only: turns the spam check of the project's new form submissions on or off. */
  spam_filter?: boolean
}

export interface CreatedProject {
  project_id: number
  key?: string
  snippet?: string
  note?: string
}

export interface IssuedKey {
  key: string
  snippet?: string
  status: string
  note?: string
}

export interface RangeQuery {
  from?: string
  to?: string
}

export type EventFamily = 'product' | 'measures'

/** An event rule: `name` is renamed to `to` as it arrives, or (a block, no `to`) dropped. */
export interface EventRule {
  family: EventFamily
  name: string
  action: 'rename' | 'block'
  to?: string
  created_at?: string
}

/** An event name a project received in a range, busiest first; `$` names are left out. */
export interface EventName {
  family: EventFamily
  name: string
  events: number
}

/**
 * One attribute key of a project over a range, read from the event files, with the rules on it.
 * `$` keys are listed too; rules cover custom keys only.
 */
export interface ProjectAttribute {
  key: string
  /** Product events and measures that carried it over the range. */
  events: number
  /** Its distinct values over the range. */
  values: number
  /** Whether any event in the range carried it; false for a blocked key or rename target none carried. */
  received: boolean
  /** Whether a block rule hides it from every read. */
  blocked: boolean
  /** The keys renamed or merged into this one; absent when there are none. */
  aliases?: string[]
}

/**
 * A project's attribute keys over a range (at most 92 days), busiest first:
 * `attributes` holds the 500 busiest received keys and every key a rule names;
 * `keys_total` counts every key received.
 */
export interface ProjectAttributes {
  project_id: number
  from: string
  to: string
  attributes: ProjectAttribute[]
  keys_total: number
}

/** An attribute rule: `key` is stored as `to` as it arrives, or (a block, no `to`) stripped from events. */
interface AttributeRule {
  key: string
  action: 'rename' | 'block'
  to?: string
  created_at?: string
}

interface ProjectsResponse {
  projects: Project[]
}

/** How an alert's values read: a count, a 0 to 1 fraction shown as a percent, a plain number, or a silence alert's age in hours; empty for a broken alert. */
export type AlertUnit = 'count' | 'fraction' | 'number' | 'hours' | ''

/** Where an alert stands (docs/twillingate.md, Alert states). */
export type AlertState = 'pending' | 'ok' | 'breached' | 'no_data' | 'broken' | 'paused' | 'snoozed'

/** What one evaluation found; `error` is a failed try that is retried. */
export type AlertOutcome = 'ok' | 'breached' | 'no_data' | 'broken' | 'error'

/** The line an alert watches, one shape per `type`. */
export type AlertCondition =
  | { type: 'threshold'; op: 'below' | 'above'; value: number }
  | { type: 'change'; direction: 'drop' | 'rise' | 'either'; percent: number; against: 'previous' | 'week_ago' }
  | { type: 'silence'; hours: number }

/** The one number a stat or funnel alert reads: a stat's metric (and the volume a rate is judged by), a funnel's step and what it is divided by. */
export interface AlertRead {
  metric?: string
  volume?: string
  step?: string
  from?: 'start' | 'previous'
}

/** A structured query filter, as a silence alert's `where` holds them. */
export type AlertFilter = Record<string, unknown>

/** An alert as list_alerts answers it; empty strings are none. */
export interface Alert {
  id: number
  project_id: number
  name: string
  /** Empty when the stored definition no longer holds (the alert is broken). */
  kind: 'stat' | 'funnel' | 'silence' | ''
  unit: AlertUnit
  /** The structured query as it runs, defaults written out; a silence alert's is the stat built from `where`. */
  query: unknown
  read: AlertRead
  /** A silence alert's event filters. */
  where?: AlertFilter[]
  condition: AlertCondition
  window_days: number
  /** 0 for none. */
  min_volume: number
  template?: 'event_count' | 'unique_people' | 'conversion' | 'no_events'
  fields?: Record<string, string>
  paused: boolean
  snoozed_until: string
  state: AlertState
  reason: string
  last_value: number | null
  last_value_text: string
  last_evaluated_at: string
  /** The last day a metric alert's window ended on, YYYY-MM-DD. */
  last_day: string
  check_requested_at: string
  /** True until an evaluation at or after `check_requested_at`. */
  check_pending: boolean
  /** The newest 14 evaluations, newest first. */
  recent: { at: string; value: number | null; outcome: AlertOutcome }[]
  created_at: string
  updated_at: string
  archived_at: string
  /** Create and a new definition only: what the project has never sent. */
  warnings?: string[]
}

/** list_alerts' answer: the alerts by name, and how many live ones a project may hold. */
export interface AlertsResponse {
  alerts: Alert[]
  max_live: number
}

/** Exactly one source defines what an alert watches; a request never carries two. */
export type AlertSource =
  | { template: string; fields: Record<string, string> }
  | { where: AlertFilter[] }
  | { query: unknown; read: AlertRead }

/** update_alert's body: what is omitted is kept; `snoozed_until` null wakes the alert. */
export interface AlertPatch {
  name?: string
  condition?: AlertCondition
  window_days?: number
  min_volume?: number
  paused?: boolean
  snoozed_until?: string | null
  fields?: Record<string, string>
}

/** preview_alert's backtest: a metric alert's days, a silence alert's gaps, and how often it would have fired. */
export interface AlertPreview {
  days: { day: string; value: number | null; compare: number | null; volume: number | null; outcome: 'ok' | 'breached' | 'no_data' }[]
  gaps: { from: string; to: string; hours: number }[]
  fired: number
}

/** One stored evaluation of an alert. */
export interface AlertEvaluation {
  id: number
  at: string
  /** The days read; empty for silence. */
  from: string
  to: string
  value: number | null
  compare: number | null
  volume: number | null
  outcome: AlertOutcome
  error: string
}

/** alert_history's page, newest first. */
export interface AlertHistory {
  evaluations: AlertEvaluation[]
  next_cursor?: string
}

/** A form as list_forms answers it (forms D8, D12): a draft until approved with the fields it keeps. */
export interface Form {
  name: string
  status: 'draft' | 'approved'
  purpose: string
  return_url: string
  /** Every field name submissions have sent, sorted. */
  fields: string[]
  /** What an approved form keeps, in column order; absent on a draft. */
  expected_fields?: string[]
  created_at: string
  /** A draft is archived at this time unless approved. */
  draft_until?: string
  approved_at?: string
  /** Submissions from this time on are refused. */
  closes_at?: string
  /** Active submissions; archived ones are counted apart. */
  submissions: number
  last_submitted_at?: string
  /** Active submissions that arrived after `seen_at` (project landing D5). */
  new_submissions: number
  /** Archived submissions, purged RETENTION_ARCHIVED_DAYS after archiving unless restored. */
  archived_submissions: number
  /** Submissions in the spam view, deleted RETENTION_SPAM_DAYS after being marked. */
  spam_submissions: number
  /** The time up to which the console marked this form read; absent until it has. */
  seen_at?: string
  /** An approved, active form raises a form_submission notification for each submission; approval turns it on. */
  notify_submissions: boolean
  archived: boolean
  archived_at?: string
}

/** project_activity's row (project landing D6): the newest day with data, the unread submissions, and the live forms. */
export interface ProjectActivity {
  project_id: number
  last_event_day: string | null
  new_submissions: number
  /** Live (not archived) forms. */
  forms: number
  /** Live forms still drafts, waiting to be approved. */
  draft_forms: number
}

/** list_forms' answer: the forms, and where a plain HTML form posts. */
interface FormsResponse {
  forms: Form[]
  /** INGEST_URL + `/ingest/forms`, so a form's action is `<action_base>/<name>?key=…`; empty without INGEST_URL. */
  action_base: string
}

/** create_form's body: a form made up front, approved, keeping `expected_fields` (one or more). */
export interface NewForm {
  /** `^[a-z0-9_-]{1,64}$`; a name the project already has, archived forms included, is a 409. */
  name: string
  purpose?: string
  expected_fields: string[]
  /** Absolute http(s), its origin among the project's allowed origins. */
  return_url?: string
}

/** update_form's body: an omitted field is kept; `closes_at` null reopens. */
export interface FormUpdate {
  purpose?: string
  return_url?: string
  closes_at?: string | null
  expected_fields?: string[]
  /** Whether each submission to the approved, active form raises a notification. */
  notify_submissions?: boolean
}

/** One page of a form's submissions table (D12a); `ids` holds each row's submission id, in row order. */
export interface SubmissionsPage {
  columns: string[]
  rows: string[][]
  ids: string[]
  /** Spam state by submission id, for the rows that have one. */
  spam?: Record<string, SpamState>
  matched: number
  total: number
  offset: number
  limit: number
}

/** Which table list_submissions reads: the inbox is the default, so it is left out of a query. */
export type SubmissionsView = 'inbox' | 'archived' | 'spam'

/** list_submissions' arguments, a remote table's as widget_data takes them; `archived` reads the archived submissions, `view: 'spam'` the spam. */
export interface SubmissionsQuery {
  archived?: boolean
  view?: SubmissionsView
  filters?: string
  sort?: string
  distinct?: string
  offset?: number
  limit?: number
}

/**
 * Where the visit a submission arrived in came from, its first view's:
 * each key left out when empty, `{}` when no visit matched.
 */
export interface Attribution {
  referrer?: string
  utm_source?: string
  utm_medium?: string
  utm_campaign?: string
}

/**
 * A submission's spam state as the API answers it (`at` absent while it is
 * not spam): who made the latest call, the AI's probability when it
 * answered, and where its check stands.
 */
export interface SpamState {
  /** When it was marked as spam (RFC 3339); absent while it is not spam. */
  at?: string
  by?: 'ai' | 'user'
  /** 0 to 1; null without an AI answer. */
  score: number | null
  check: 'pending' | 'done' | 'failed' | null
}

/**
 * What a visitor typed, and where the visit it arrived in came from. The
 * page, the visitor and their environment are on its `$form_submit` event.
 */
export interface Submission {
  id: string
  form: string
  received_at: string
  fields: Record<string, string>
  /** When it was archived; absent while active. */
  archived_at?: string
  /** Absent when the submission has no spam state at all. */
  spam?: SpamState
  attribution: Attribution
}

/** A submission find_submissions found; the search reaches archived submissions and forms too. */
export interface FoundSubmission extends Submission {
  /** It or its form is archived. */
  archived: boolean
}

/**
 * archive_submissions and restore_submissions take exactly one selector:
 * ids, a form's table filters (its archived table to restore), or a search.
 */
export type SubmissionsSelector = { ids: string[] } | { form: string; filters: string; view?: SubmissionsView } | { search: string }

/** The closed list of notification types (docs/twillingate.md, Notification types). */
export type NotificationType =
  | 'uptime_down'
  | 'uptime_still_down'
  | 'uptime_up'
  | 'uptime_blip'
  | 'cert_failing'
  | 'cert_still_failing'
  | 'cert_recovered'
  | 'domain_failing'
  | 'domain_still_failing'
  | 'domain_recovered'
  | 'cert_expiring'
  | 'domain_expiring'
  | 'form_draft_created'
  | 'form_draft_discarded'
  | 'form_submission'
  | 'alert_breached'
  | 'alert_still_breached'
  | 'alert_recovered'
  | 'alert_broken'
  | 'ai_disconnected'

/** How the send to NOTIFY_URL went: `none` with no NOTIFY_URL configured. */
export type Delivery = 'pending' | 'sent' | 'failed' | 'none' | 'skipped'

/** One inbox item as list_notifications answers it: the message the channel got, whose title there also starts with an emoji and the project. */
export interface Notification {
  id: number
  type: NotificationType
  /** Both absent when it belongs to no project. */
  project_id?: number
  /** The project's name when the notification was created. */
  project?: string
  /** What it is about: an origin, a domain or a form. */
  subject: string
  title: string
  body: string
  /** The console page it leads to, inside the app (`/projects/3/forms/contact`). */
  path: string
  /** The facts it was rendered from; never a form field value. */
  fields: Record<string, string>
  created_at: string
  /** Absent while active. */
  archived_at?: string
  delivery: Delivery
  /** Why the last send failed. */
  delivery_error?: string
}

/** One page of the inbox; `active` counts the active items across every project. */
export interface NotificationsPage {
  notifications: Notification[]
  active: number
  next_cursor?: string
}

/** list_notifications' arguments, all optional: the active items of every project, newest first. */
export interface NotificationsQuery {
  archived?: boolean
  project_id?: number
  limit?: number
  cursor?: string
}

interface ComponentsResponse {
  source_types: ('md' | 'query' | 'sql')[]
  components: unknown[]
}

function toQuery(q: object): string {
  const params = new URLSearchParams()
  for (const [k, v] of Object.entries(q as Record<string, string | number | boolean | undefined>)) {
    if (v !== undefined) params.set(k, String(v))
  }
  const s = params.toString()
  return s ? `?${s}` : ''
}

/** What `selectorValues` reads: 1 to 10 projects, the range, and optionally a search and the values already picked. */
export interface SelectorValuesQuery {
  project_id: number[]
  from: string
  to: string
  search?: string
  picked?: string[]
}

/** A selector values query as URL parameters: `project_id` and `picked` repeated, once per value. */
function selectorValuesQuery(q: SelectorValuesQuery): string {
  const params = new URLSearchParams()
  for (const id of q.project_id) params.append('project_id', String(id))
  params.set('from', q.from)
  params.set('to', q.to)
  if (q.search) params.set('search', q.search)
  for (const v of q.picked ?? []) params.append('picked', v)
  return `?${params}`
}

function json(method: string, body: unknown): RequestInit {
  return { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }
}

function alertPath(projectId: number, id: number): string {
  return `/api/projects/${projectId}/alerts/${id}`
}

function formPath(projectId: number, name: string): string {
  return `/api/projects/${projectId}/forms/${encodeURIComponent(name)}`
}

export const endpoints = {
  dashboards: () => api<DashboardsResponse>('/api/dashboards'),
  dashboard: (id: number) => api<DashboardDetail>(`/api/dashboards/${id}`),
  widgetData: (id: number, { selectors, selector_columns: _columns, ...q }: WidgetDataQuery) =>
    api<WidgetData>(`/api/widgets/${id}/data${toQuery({ ...q, selectors: selectors && JSON.stringify(selectors) })}`),
  /** What a dashboard's selector offers: its column's values, the busiest first, at most 100, then the picked ones the range lacks. */
  selectorValues: (dashboardId: number, name: string, q: SelectorValuesQuery) =>
    api<{ values: SelectorValue[] }>(
      `/api/dashboards/${dashboardId}/selectors/${encodeURIComponent(name)}/values${selectorValuesQuery(q)}`
    ),
  /**
   * Opens the stream of several widgets' answers (`POST /api/widgets/stream`):
   * the response, whose body is read as Server-Sent Events (widget-stream.ts).
   */
  widgetStream: (widgets: WidgetStreamItem[], signal?: AbortSignal) =>
    send('/api/widgets/stream', { ...json('POST', { widgets }), signal }),
  components: () => api<ComponentsResponse>('/api/components'),
  /** Moves, resizes or edits a widget of the user's own dashboard. */
  updateWidget: (id: number, body: WidgetLayoutBody | WidgetContentBody) => api<Widget>(`/api/widgets/${id}`, json('PATCH', body)),
  /** Creates an empty user dashboard: a group of its own, or the last tab of group `group_id` (widget editor D20). */
  createDashboard: (body: { title: string; group_id?: number }) => api<DashboardDetail>('/api/dashboards', json('POST', body)),
  /** Adds a widget last on a user dashboard; the server validates it whole. */
  addWidget: (dashboardId: number, body: WidgetBody) => api<Widget>(`/api/dashboards/${dashboardId}/widgets`, json('POST', body)),
  /** Copies a widget, a built-in one included, onto a user dashboard: nil `after` last, an id right after that widget. */
  copyWidget: (id: number, body: { dashboard_id: number; after?: number }) => api<Widget>(`/api/widgets/${id}/copy`, json('POST', body)),
  archiveWidget: (id: number) => api<{ status: string }>(`/api/widgets/${id}/archive`, json('POST', {})),
  restoreWidget: (id: number) => api<{ status: string }>(`/api/widgets/${id}/restore`, json('POST', {})),
  /** Every widget, archived ones included, with its dashboard. */
  listWidgets: () => api<{ widgets: ListedWidget[] }>('/api/widgets'),
  /** Runs an unsaved widget's SQL with the project and range given (the editor's Run query). */
  previewWidget: (body: PreviewBody) => api<PreviewResult>('/api/widgets/preview', json('POST', body)),
  /** The query schema reference as text; parseSchemaViews reads the views out of it. */
  schemaViews: async () => (await apiBlob('/api/schema/views')).text(),
  saveView: (id: number, sel: SaveViewBody) =>
    api<{ status: string }>(`/api/dashboards/${id}/view`, json('PUT', sel)),
  /** Copies a dashboard as one of its own, into group `group_id` as a tab, or its whole group (tabs D10-D11); never archives anything. */
  duplicate: (id: number, body: { whole_group?: boolean; group_id?: number } = {}) =>
    api<DashboardDetail>(`/api/dashboards/${id}/duplicate`, json('POST', body)),
  /** Archives a dashboard of the user's, or its whole group (D1); a built-in one is refused (see `setSidebar`). */
  archive: (id: number, wholeGroup = false) =>
    api<{ status: string }>(`/api/dashboards/${id}/archive`, json('POST', wholeGroup ? { whole_group: true } : {})),
  /** Restores a dashboard, or its whole group (D1). */
  restore: (id: number, wholeGroup = false) =>
    api<{ status: string }>(`/api/dashboards/${id}/restore`, json('POST', wholeGroup ? { whole_group: true } : {})),
  /** Moves a tab or a group by naming the dashboard it goes after (tabs D6-D7; D15). */
  move: (id: number, body: MoveBody) =>
    api<DashboardInfo>(`/api/dashboards/${id}`, json('PATCH', body)),
  /**
   * Retitles a user dashboard: its tab's title everywhere, and, when it is
   * its group's only live tab, the group's name with it.
   */
  rename: (id: number, title: string) => api<DashboardInfo>(`/api/dashboards/${id}`, json('PATCH', { title })),
  /**
   * Names the dashboard's group (group names D5); a name is replaced, never
   * cleared. The tabs keep their titles, except the only live tab of a group
   * of one, which takes the name.
   */
  renameGroup: (id: number, title: string) =>
    api<DashboardInfo>(`/api/dashboards/${id}`, json('PATCH', { whole_group: true, title })),
  /** Puts a built-in dashboard's whole group in or out of the sidebar; a built-in is never archived, and your own are always in it (project tabs D5). */
  setSidebar: (id: number, sidebar: boolean) => api<DashboardInfo>(`/api/dashboards/${id}`, json('PATCH', { sidebar })),
  /** A project page's tabs, in order. */
  projectTabs: (projectId: number) => api<{ tabs: ProjectTab[] }>(`/api/projects/${projectId}/tabs`),
  /** Shows a dashboard as a tab of the project; `after` places one of the user's own, omitted puts it last. */
  addProjectTab: (projectId: number, body: { dashboard_id: number; after?: number }) =>
    api<{ tabs: ProjectTab[] }>(`/api/projects/${projectId}/tabs`, json('POST', body)),
  removeProjectTab: (projectId: number, dashboardId: number) =>
    api<{ tabs: ProjectTab[] }>(`/api/projects/${projectId}/tabs/${dashboardId}/remove`, json('POST', {})),
  /** Reorders the user's own tabs: after `after` (one of the project's own tabs), 0 first. */
  moveProjectTab: (projectId: number, dashboardId: number, after: number) =>
    api<{ tabs: ProjectTab[] }>(`/api/projects/${projectId}/tabs/${dashboardId}/move`, json('POST', { after })),
  projects: () => api<ProjectsResponse>('/api/projects'),
  keys: (projectId?: number) => api<{ keys: IngestKey[]; note?: string }>(`/api/keys${toQuery({ project_id: projectId })}`),
  createProject: (body: CreateProjectBody) => api<CreatedProject>('/api/projects', json('POST', body)),
  updateProject: (id: number, body: Partial<CreateProjectBody>) => api<{ project_id: number }>(`/api/projects/${id}`, json('PATCH', body)),
  monitors: (id: number) => api<Monitors>(`/api/projects/${id}/monitors`),
  updateMonitor: (id: number, body: MonitorBody) => api<Monitors>(`/api/projects/${id}/monitors`, json('PATCH', body)),
  checkMonitor: (id: number, origin: string) => api<Monitors>(`/api/projects/${id}/monitors/check`, json('POST', { origin })),
  moveProject: (id: number, after: number) => api<{ status: string }>(`/api/projects/${id}/move`, json('POST', { after })),
  archiveProject: (id: number) => api<{ status: string }>(`/api/projects/${id}/archive`, json('POST', {})),
  restoreProject: (id: number) => api<{ status: string }>(`/api/projects/${id}/restore`, json('POST', {})),
  issueKey: (id: number, label: string) => api<IssuedKey>(`/api/projects/${id}/keys`, json('POST', { label })),
  disableKey: (id: number, label: string) =>
    api<{ status: string }>(`/api/projects/${id}/keys/${encodeURIComponent(label)}/disable`, json('POST', {})),
  enableKey: (id: number, label: string) =>
    api<{ status: string }>(`/api/projects/${id}/keys/${encodeURIComponent(label)}/enable`, json('POST', {})),
  limits: () => api<LimitsResponse>('/api/limits'),
  aiStatus: () => api<AIStatus>('/api/ai'),
  /** Starts connecting the instance to twillingate cloud's AI: the cloud page to send the browser to, which comes back to /ai/callback. */
  aiConnect: (returnTo: string) => api<{ authorize_url: string }>('/api/ai/connect', json('POST', { return_to: returnTo })),
  /** Finishes a connect with what the cloud sent back to /ai/callback; answers the page it was started from. */
  aiConnectFinish: (body: { code: string; state: string; iss?: string }) =>
    api<{ return_to: string }>('/api/ai/connect/finish', json('POST', body)),
  aiDisconnect: () => api<{ disconnected: boolean }>('/api/ai/disconnect', json('POST', {})),
  usage: (q: RangeQuery & { project_id?: number }) => api<UsageResponse>(`/api/usage${toQuery(q)}`),
  eventRules: (id: number) => api<{ rules: EventRule[] }>(`/api/projects/${id}/event-rules`),
  eventNames: (id: number, q: RangeQuery) => api<{ events: EventName[] }>(`/api/projects/${id}/event-names${toQuery(q)}`),
  renameEvent: (id: number, body: { family: EventFamily; from: string; to: string }) =>
    api<{ rule: EventRule }>(`/api/projects/${id}/event-rules/rename`, json('POST', body)),
  mergeEvent: (id: number, body: { family: EventFamily; from: string; to: string }) =>
    api<{ rule: EventRule }>(`/api/projects/${id}/event-rules/merge`, json('POST', body)),
  blockEvent: (id: number, body: { family: EventFamily; name: string }) =>
    api<{ rule: EventRule }>(`/api/projects/${id}/event-rules/block`, json('POST', body)),
  removeEventRule: (id: number, body: { family: EventFamily; name: string }) =>
    api<{ status: string }>(`/api/projects/${id}/event-rules/remove`, json('POST', body)),
  listAttributes: (id: number, q: RangeQuery) => api<ProjectAttributes>(`/api/projects/${id}/attributes${toQuery(q)}`),
  renameAttribute: (id: number, body: { from: string; to: string }) =>
    api<{ rule: AttributeRule }>(`/api/projects/${id}/attribute-rules/rename`, json('POST', body)),
  mergeAttribute: (id: number, body: { from: string; to: string }) =>
    api<{ rule: AttributeRule }>(`/api/projects/${id}/attribute-rules/merge`, json('POST', body)),
  blockAttribute: (id: number, body: { key: string }) =>
    api<{ rule: AttributeRule }>(`/api/projects/${id}/attribute-rules/block`, json('POST', body)),
  removeAttributeRule: (id: number, body: { key: string }) =>
    api<{ status: string }>(`/api/projects/${id}/attribute-rules/remove`, json('POST', body)),
  widgetShares: (q: { widget_id?: number; state?: ShareState }) => api<{ shares: WidgetShare[] }>(`/api/widget-shares${toQuery(q)}`),
  // No Content-Type here: the browser sets multipart/form-data with its boundary for a FormData body.
  createWidgetShare: (form: FormData) => api<WidgetShare>('/api/widget-shares', { method: 'POST', body: form }),
  updateWidgetShare: (id: string, archive_after: ArchiveAfter) =>
    api<WidgetShare>(`/api/widget-shares/${id}`, json('PATCH', { archive_after })),
  archiveWidgetShare: (id: string) => api<WidgetShare>(`/api/widget-shares/${id}/archive`, json('POST', {})),
  restoreWidgetShare: (id: string, archive_after: ArchiveAfter) =>
    api<WidgetShare>(`/api/widget-shares/${id}/restore`, json('POST', { archive_after })),
  /** A share's 1x PNG in any state; the public image URL answers 404 once the share is archived. */
  widgetShareImage: (id: string) => apiBlob(`/api/widget-shares/${id}/image`),
  /** A project's alerts by name; `archived` lists the archived ones instead. */
  alerts: (projectId: number, archived = false) =>
    api<AlertsResponse>(`/api/projects/${projectId}/alerts${toQuery({ archived: archived || undefined })}`),
  /** Creates an alert from a template; answers it as list_alerts does, with `warnings` for what the project has never sent. */
  createAlert: (
    projectId: number,
    body: AlertSource & { name: string; condition: AlertCondition; window_days?: number; min_volume?: number },
  ) => api<Alert>(`/api/projects/${projectId}/alerts`, json('POST', body)),
  updateAlert: (projectId: number, id: number, patch: AlertPatch) =>
    api<Alert>(alertPath(projectId, id), json('PATCH', patch)),
  archiveAlert: (projectId: number, id: number) => api<Alert>(`${alertPath(projectId, id)}/archive`, json('POST', {})),
  restoreAlert: (projectId: number, id: number) => api<Alert>(`${alertPath(projectId, id)}/restore`, json('POST', {})),
  /** Asks for an evaluation now, served within a minute: the alert comes back with `check_pending` true. */
  checkAlert: (projectId: number, id: number) => api<Alert>(`${alertPath(projectId, id)}/check`, json('POST', {})),
  /** Backtests a saved alert (`{id}`) or a definition, without saving. */
  previewAlert: (
    projectId: number,
    body: { id: number } | (AlertSource & { condition: AlertCondition; window_days?: number; min_volume?: number }),
  ) => api<AlertPreview>(`/api/projects/${projectId}/alerts/preview`, json('POST', body)),
  alertHistory: (projectId: number, id: number, cursor?: string, limit = 50) =>
    api<AlertHistory>(`${alertPath(projectId, id)}/history${toQuery({ cursor, limit })}`),
  /** A project's forms, in the project's order (move_form; a new one last); `archived` lists the archived ones instead. */
  forms: (projectId: number, archived = false) =>
    api<FormsResponse>(`/api/projects/${projectId}/forms${toQuery({ archived: archived || undefined })}`),
  /** Creates a form up front, approved and last in the order; answers it as list_forms does. */
  createForm: (projectId: number, body: NewForm) => api<Form>(`/api/projects/${projectId}/forms`, json('POST', body)),
  /** Puts a live form right after the live form `after` (`''` first). */
  moveForm: (projectId: number, name: string, after: string) =>
    api<{ status: string }>(`${formPath(projectId, name)}/move`, json('POST', { after })),
  approveForm: (projectId: number, name: string, expected_fields: string[]) =>
    api<{ status: string }>(`${formPath(projectId, name)}/approve`, json('POST', { expected_fields })),
  updateForm: (projectId: number, name: string, body: FormUpdate) =>
    api<{ status: string }>(formPath(projectId, name), json('PATCH', body)),
  projectActivity: () => api<{ projects: ProjectActivity[] }>('/api/project-activity'),
  markFormSeen: (projectId: number, name: string, until: string) =>
    api<{ status: string }>(`${formPath(projectId, name)}/seen`, json('POST', { until })),
  archiveForm: (projectId: number, name: string) => api<{ status: string }>(`${formPath(projectId, name)}/archive`, json('POST', {})),
  restoreForm: (projectId: number, name: string) => api<{ status: string }>(`${formPath(projectId, name)}/restore`, json('POST', {})),
  submissions: (projectId: number, name: string, q: SubmissionsQuery) =>
    api<SubmissionsPage>(`${formPath(projectId, name)}/submissions${toQuery(q)}`),
  submission: (projectId: number, name: string, id: string) =>
    api<Submission>(`${formPath(projectId, name)}/submissions/${encodeURIComponent(id)}`),
  /** Every active form's submissions with a field value containing `search`, for an erasure request. */
  findSubmissions: (projectId: number, q: { search: string; limit?: number; cursor?: string }) =>
    api<{ submissions: FoundSubmission[]; next_cursor?: string }>(`/api/projects/${projectId}/submissions${toQuery(q)}`),
  markSpam: (projectId: number, body: SubmissionsSelector) =>
    api<{ marked: number }>(`/api/projects/${projectId}/submissions/spam`, json('POST', body)),
  markNotSpam: (projectId: number, body: SubmissionsSelector) =>
    api<{ unmarked: number }>(`/api/projects/${projectId}/submissions/not-spam`, json('POST', body)),
  archiveSubmissions: (projectId: number, body: SubmissionsSelector) =>
    api<{ archived: number }>(`/api/projects/${projectId}/submissions/archive`, json('POST', body)),
  restoreSubmissions: (projectId: number, body: SubmissionsSelector) =>
    api<{ restored: number }>(`/api/projects/${projectId}/submissions/restore`, json('POST', body)),
  /** The inbox, a page at a time; `archived` reads the archived items instead. */
  listNotifications: (q: NotificationsQuery) => api<NotificationsPage>(`/api/notifications${toQuery(q)}`),
  /** Archives the items with these ids, or every active one. */
  archiveNotifications: (body: { ids: number[] } | { all: true }) =>
    api<{ archived: number }>('/api/notifications/archive', json('POST', body)),
  restoreNotifications: (ids: number[]) => api<{ restored: number }>('/api/notifications/restore', json('POST', { ids })),
  /** The submissions table as CSV, every row the filters match, read with the console's auth. */
  exportSubmissions: (projectId: number, name: string, q: { archived?: boolean; view?: SubmissionsView; filters?: string; sort?: string }) =>
    apiBlob(`${formPath(projectId, name)}/submissions.csv${toQuery(q)}`),
}
