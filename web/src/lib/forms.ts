import type { Attribution, DashboardsResponse, Form, ProjectActivity } from './api'
import { plural } from './format'

const DAY = 86_400_000

/** Whether a project's forms have something to look at: submissions not read yet, or a draft waiting to be approved. */
export function formsNeedAttention(a: ProjectActivity | undefined): boolean {
  return a !== undefined && (a.new_submissions > 0 || a.draft_forms > 0)
}

/** A day as the forms pages name it, in the viewer's time: "Oct 9". */
export function formatDay(d: Date): string {
  return new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric' }).format(d)
}

/** A day and time, in the viewer's time: "Oct 9, 5:00 PM". */
export function formatDayTime(d: Date): string {
  return new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' }).format(d)
}

/**
 * Where a submission's visit came from, on one line: its UTM source,
 * medium and campaign as "news / email / fall", then the referrer after a
 * dot; the parts it has, "" with none.
 */
export function formatSource(a: Attribution): string {
  const utm = [a.utm_source, a.utm_medium, a.utm_campaign].filter(Boolean).join(' / ')
  return [utm, a.referrer].filter(Boolean).join(' · ')
}

/** A time as the API takes it: RFC 3339 in UTC, whole seconds. */
export function rfc3339(d: Date): string {
  return d.toISOString().replace(/\.\d{3}Z$/, 'Z')
}

/** Whether the form refuses submissions from its closing time on, as of `now`. */
export function isClosed(form: Pick<Form, 'closes_at'>, now = Date.now()): boolean {
  return form.closes_at !== undefined && Date.parse(form.closes_at) <= now
}

/**
 * A form's status line (D12): `Closed` once its closing time has passed,
 * else a draft's `Draft · expires in N days` (N rounded up; "today" under a
 * day), else `Closes <date>` with a closing time ahead, else `Approved`.
 */
export function formStatus(form: Form, now = Date.now()): string {
  if (isClosed(form, now)) return 'Closed'
  if (form.status === 'draft') {
    const left = form.draft_until ? Date.parse(form.draft_until) - now : 0
    if (left < DAY) return 'Draft · expires today'
    const n = Math.ceil(left / DAY)
    return `Draft · expires in ${plural(n, 'day')}`
  }
  if (form.closes_at) return `Closes ${formatDay(new Date(form.closes_at))}`
  return 'Approved'
}

/**
 * The fields a picker offers, in order: the kept ones in their order (the
 * table's column order), then every other field seen, then the ones
 * checked that nothing sent yet (added by name, not saved yet).
 */
export function pickerFields(fields: string[], kept: string[] = [], checked: string[] = []): string[] {
  const listed = [...kept, ...fields.filter((f) => !kept.includes(f))]
  return [...listed, ...checked.filter((f) => !listed.includes(f))]
}

const MAX_FIELD_NAME = 64

/**
 * Why `name` cannot be a field added by name, as the server would refuse
 * it: a `$` prefix (the context keys), more than 64 characters, or a
 * control character. `''` when it can.
 */
export function fieldNameProblem(name: string): string {
  if (name.startsWith('$')) return 'Names starting with $ are reserved for context keys.'
  if ([...name].length > MAX_FIELD_NAME) return `At most ${MAX_FIELD_NAME} characters.`
  // eslint-disable-next-line no-control-regex
  if (/[\u0000-\u001f\u007f]/.test(name)) return 'No control characters.'
  return ''
}

/**
 * `checked` with `field` toggled: unchecking keeps the others' order, and
 * checking appends, so the columns already chosen do not move.
 */
export function toggleField(checked: string[], field: string): string[] {
  return checked.includes(field) ? checked.filter((f) => f !== field) : [...checked, field]
}

/**
 * RETENTION_ARCHIVED_DAYS as the dashboards list carries it: the days, null
 * when archived items are never purged, undefined until the list has
 * loaded (unknown, not off).
 */
export type PurgeDays = number | null | undefined

export function purgeDays(dash: DashboardsResponse | undefined): PurgeDays {
  return dash === undefined ? undefined : (dash.purge_after_days ?? null)
}

/** When archived submissions are deleted, as one sentence. */
export function purgeNote(days: PurgeDays): string {
  if (days === null) return 'Archived submissions are kept until restored: RETENTION_ARCHIVED_DAYS is 0.'
  if (days === undefined) return 'Archived submissions are deleted for good RETENTION_ARCHIVED_DAYS after archiving unless restored.'
  return `Archived submissions are deleted for good ${plural(days, 'day')} after archiving unless restored.`
}

/** RETENTION_SPAM_DAYS as the dashboards list gives it: null when spam is kept until marked as not spam, undefined while unknown. */
export function spamPurgeDays(dash: DashboardsResponse | undefined): PurgeDays {
  return dash === undefined ? undefined : (dash.spam_purge_after_days ?? null)
}

/** When spam is deleted, as one sentence. */
export function spamPurgeNote(days: PurgeDays): string {
  if (days === null) return 'Spam is kept until marked as not spam: RETENTION_SPAM_DAYS is 0.'
  if (days === undefined) return 'Spam is deleted for good RETENTION_SPAM_DAYS after being marked unless marked as not spam.'
  return `Spam is deleted for good ${plural(days, 'day')} after being marked unless marked as not spam.`
}

/**
 * When the daily pass may delete a spam submission: the earlier of its
 * spam deadline (`spamAt` + RETENTION_SPAM_DAYS) and, once archived, its
 * archived one (`archivedAt` + RETENTION_ARCHIVED_DAYS), as the purge goes
 * by both. A setting of 0 (null) sets no deadline; one not known yet
 * (undefined) makes the date unknown, since it could be the earlier one.
 */
export type SpamDeletion = { kind: 'date'; date: Date } | { kind: 'unknown' } | { kind: 'never' }

export function spamDeletion(spamAt: string, archivedAt: string | undefined, spamDays: PurgeDays, archivedDays: PurgeDays): SpamDeletion {
  const deadlines: [string, PurgeDays][] = [[spamAt, spamDays]]
  if (archivedAt) deadlines.push([archivedAt, archivedDays])
  let earliest: Date | undefined
  for (const [at, days] of deadlines) {
    if (days === undefined) return { kind: 'unknown' }
    if (!days) continue
    const date = new Date(at)
    date.setUTCDate(date.getUTCDate() + days)
    if (!earliest || date < earliest) earliest = date
  }
  return earliest ? { kind: 'date', date: earliest } : { kind: 'never' }
}

/** The question before archiving spam, for n submissions. */
export function archiveSpamTitle(n: number): string {
  return n === 1 ? 'Archive this submission?' : `Archive these ${n.toLocaleString('en-US')} submissions?`
}

/** What archiving spam discards, for n submissions. */
export function archiveSpamDescription(n: number): string {
  return n === 1
    ? 'Any pending notification and conversion event will be discarded.'
    : 'Any pending notifications and conversion events will be discarded.'
}

/** A form's name as the ingest path takes it (create_form's rule). */
export const FORM_NAME = /^[a-z0-9_-]{1,64}$/

/** Why `name` cannot be a new form's name, `''` when it can or is still empty. */
export function formNameProblem(name: string): string {
  if (name === '' || FORM_NAME.test(name)) return ''
  return 'Use 1 to 64 lower-case letters, digits, _ and -.'
}

/**
 * The `after` that moves form `name` to index `to` among a project's forms
 * (move_form's): `''` for first, else the form before that place once
 * `name` is taken out.
 */
export function formAfter(names: string[], name: string, to: number): string {
  const rest = names.filter((n) => n !== name)
  return to <= 0 ? '' : (rest[Math.min(to, rest.length) - 1] ?? '')
}

function attr(v: string): string {
  return v.replace(/&/g, '&amp;').replace(/"/g, '&quot;').replace(/</g, '&lt;').replace(/>/g, '&gt;')
}

/**
 * A tagged form for a page with the SDK, posting to form `name`: one
 * control per field (an email input for `email`, a text area for
 * `message`, a plain input for the rest), `email` and `message` when it
 * names none.
 */
export function formSnippet(name: string, fields: string[] = []): string {
  const shown = fields.length > 0 ? fields : ['email', 'message']
  const controls = shown.map((f) =>
    f === 'email'
      ? '  <input name="email" type="email" required>'
      : f === 'message'
        ? '  <textarea name="message"></textarea>'
        : `  <input name="${attr(f)}">`
  )
  return [`<form data-twillingate-form="${attr(name)}">`, ...controls, '  <button>Send</button>', '</form>'].join('\n')
}

/** Where a form lives under a project: its tab on the Forms page. */
export function formPath(projectId: number, name: string, search = ''): string {
  const path = `/projects/${projectId}/forms/${encodeURIComponent(name)}`
  return search ? `${path}?${search}` : path
}

/** The toast after a change of a form's closing: reopened, closed, or when it closes. */
export function closingDone(name: string, closesAt: string | null, now = Date.now()): string {
  if (closesAt === null) return `Reopened ${name}`
  return Date.parse(closesAt) <= now ? `Stopped ${name}` : `${name} stops ${formatDayTime(new Date(closesAt))}`
}

/**
 * Rows as CSV, the header first, as the server's export writes them: a
 * cell that starts with `=`, `+`, `-`, `@`, a tab or a carriage return gets
 * a `'` in front, so a spreadsheet shows it as text rather than running it
 * as a formula; a cell with a comma, quote or line break is quoted.
 */
export function toCSV(columns: string[], rows: string[][]): string {
  const cell = (v: string) => {
    const safe = /^[=+\-@\t\r]/.test(v) ? `'${v}` : v
    return /[",\r\n]/.test(safe) ? `"${safe.replaceAll('"', '""')}"` : safe
  }
  return [columns, ...rows].map((r) => r.map(cell).join(',')).join('\r\n') + '\r\n'
}
