// Pure helpers the Alerts tab builds on: values by unit, the threshold input,
// the alert's definition in words, and the rules the server applies to what a
// request may carry (docs/twillingate.md, Alerts).
import type { Alert, AlertCondition, AlertRead, AlertSource, AlertState, AlertUnit } from './api'

const NONE = '—'
const grouped = new Intl.NumberFormat('en-US', { maximumFractionDigits: 0 })
const twoDecimals = new Intl.NumberFormat('en-US', { maximumFractionDigits: 2 })

/** A 0 to 1 fraction as percent points, rounded so 0.07 reads 7 and not 7.000000000000001. */
function percentPoints(fraction: number): number {
  return Number((fraction * 100).toPrecision(12))
}

/** A value as its unit reads it: `1,240`, `3.4%`, `2.5`, `7h` or `45m` (the bare age of a silence alert, floored at 0 as the server floors it, so a clock skew never reads `-556m`); `—` for none. */
export function formatAlertValue(unit: AlertUnit, v: number | null): string {
  if (v === null) return NONE
  switch (unit) {
    case 'fraction':
      return `${percentPoints(v).toFixed(1)}%`
    case 'count':
      return grouped.format(v)
    case 'hours': {
      const age = Math.max(v, 0)
      return age < 1 ? `${Math.floor(age * 60)}m` : `${Math.floor(age)}h`
    }
    default:
      return twoDecimals.format(v)
  }
}

/** A threshold as the editor's input shows it: a percent for a fraction, otherwise the number. */
export function thresholdToInput(unit: AlertUnit, value: number): string {
  return String(unit === 'fraction' ? percentPoints(value) : value)
}

/** The threshold an input's text means, in the read's unit; null for empty text or what is not a finite number. */
export function inputToThreshold(unit: AlertUnit, text: string): number | null {
  const t = text.trim()
  if (t === '') return null
  const n = Number(t)
  if (!Number.isFinite(n)) return null
  return unit === 'fraction' ? Number((n / 100).toPrecision(12)) : n
}

function plural(n: number, word: string): string {
  return `${n} ${word}${n === 1 ? '' : 's'}`
}

/** A threshold as words: a fraction's percent with trailing zeros trimmed, a count or number with up to two decimals (a typed 0.5 stays 0.5), otherwise as the unit reads it. */
function thresholdText(unit: AlertUnit, value: number): string {
  if (unit === 'fraction') return `${percentPoints(value)}%`
  if (unit === 'count' || unit === 'number') return twoDecimals.format(value)
  return formatAlertValue(unit, value)
}

/** The line an alert watches, in words: `below 3% over 7 days`, `drops 30% against the 7 days before`, `no event for 6 hours`; empty for a condition of no known type (a broken alert's). */
export function describeCondition(a: Pick<Alert, 'condition' | 'unit' | 'window_days'>): string {
  const c = a.condition
  const days = a.window_days
  switch (c.type) {
    case 'threshold':
      return `${c.op} ${thresholdText(a.unit, c.value)} over ${plural(days, 'day')}`
    case 'change': {
      const verb = c.direction === 'drop' ? 'drops' : c.direction === 'rise' ? 'rises' : 'moves'
      const span = days === 1 ? 'day' : `${days} days`
      const against = c.against === 'previous' ? `the ${span} before` : `the same ${span} a week earlier`
      return `${verb} ${c.percent}% against ${against}`
    }
    case 'silence':
      return `no event for ${plural(c.hours, 'hour')}`
    default:
      return ''
  }
}

/** The value a template's field takes when it is absent (docs/twillingate.md, Templates): the people a template counts. */
export const TEMPLATE_DEFAULTS: Partial<Record<NonNullable<Alert['template']>, Record<string, string>>> = {
  unique_people: { who: 'actors' },
  conversion: { people: 'actor' },
}

/** What a template alert watches, from its fields. */
function describeTemplate(template: NonNullable<Alert['template']>, f: Record<string, string>): string {
  const onPath = f.path ? ` on ${f.path}` : ''
  switch (template) {
    case 'event_count':
      return `Count of ${f.event}${onPath}`
    case 'unique_people': {
      const who = f.who === 'users' ? 'Signed-in users' : 'Visitors'
      return f.event ? `${who} doing ${f.event}` : who
    }
    case 'conversion': {
      const from = f.from_path ? `${f.from_event} on ${f.from_path}` : f.from_event
      const to = f.to_path ? `${f.to_event} on ${f.to_path}` : f.to_event
      return `Conversion from ${from} to ${to}${f.people === 'user' ? ' (signed-in users)' : ''}`
    }
    case 'no_events':
      return `Events named ${f.event}${onPath}`
  }
}

/** What an alert watches, in words; a broken alert's definition no longer holds, whatever template made it. */
export function describeSource(a: Alert): string {
  if (a.kind === '') return 'A definition that no longer holds'
  if (a.template) return describeTemplate(a.template, a.fields ?? {})
  switch (a.kind) {
    case 'funnel':
      return `Funnel step ${a.read.step} over ${a.read.from === 'previous' ? 'the step before' : 'the first step'}`
    case 'stat':
      return `${a.read.metric} of a stat query`
    case 'silence': {
      const n = a.where?.length ?? 0
      return n === 0 ? 'Every event' : `Events matching ${plural(n, 'filter')}`
    }
    default:
      return 'A definition that no longer holds'
  }
}

/** A threshold's window as the rule sentence ends: `a day`, `over 7 days`. */
function windowPhrase(days: number): string {
  return days === 1 ? 'a day' : `over ${days} days`
}

/** The part of the rule sentence after its subject: `is below 50% over 7 days`, `drops by at least 30% compared with the previous day`; empty for a silence condition or one of no known type. */
function conditionPhrase(a: Pick<Alert, 'condition' | 'unit' | 'window_days'>): string {
  const c = a.condition
  switch (c.type) {
    case 'threshold':
      return `is ${c.op} ${thresholdText(a.unit, c.value)} ${windowPhrase(a.window_days)}`
    case 'change': {
      const verb = c.direction === 'drop' ? 'drops' : c.direction === 'rise' ? 'rises' : 'changes'
      const span = a.window_days === 1 ? 'day' : `${a.window_days} days`
      const against = c.against === 'previous' ? `the previous ${span}` : `the same ${span} a week earlier`
      return `${verb} by at least ${c.percent}% compared with ${against}`
    }
    default:
      return ''
  }
}

/** What a metric alert's rule sentence watches, mid-sentence: `the count of signup`, `visitor conversion from signup to paid`, `the count of a stat query`. */
function ruleSubject(a: Alert): string {
  const f = { ...(a.template ? TEMPLATE_DEFAULTS[a.template] : {}), ...(a.fields ?? {}) }
  const on = (event: string | undefined, path: string | undefined) => (path ? `${event} on ${path}` : `${event}`)
  switch (a.template) {
    case 'event_count':
      return `the count of ${on(f.event, f.path)}`
    case 'unique_people': {
      const who = f.who === 'users' ? 'signed-in users' : 'visitors'
      return f.event ? `the number of ${who} doing ${f.event}` : `the number of ${who}`
    }
    case 'conversion':
      return `${f.people === 'user' ? 'signed-in user' : 'visitor'} conversion from ${on(f.from_event, f.from_path)} to ${on(f.to_event, f.to_path)}`
  }
  const source = describeSource(a)
  return `the ${source.charAt(0).toLowerCase()}${source.slice(1)}`
}

/**
 * An alert's whole rule as one sentence, as its page shows it: `Alert when
 * visitor conversion from signup to activated is below 50% over 7 days.`,
 * `Alert when more than 6 hours pass without a signup event.`; empty for a
 * broken alert, whose definition no longer holds.
 */
export function ruleSentence(a: Alert): string {
  if (a.kind === '') return ''
  const c = a.condition
  if (c.type === 'silence') {
    const f = a.fields ?? {}
    const pass = `more than ${plural(c.hours, 'hour')} ${c.hours === 1 ? 'passes' : 'pass'}`
    if (a.template === 'no_events') return `Alert when ${pass} without a ${f.event} event${f.path ? ` on ${f.path}` : ''}.`
    return `Alert when ${pass} without ${a.where?.length ? 'an event matching the filters' : 'any event'}.`
  }
  const condition = conditionPhrase(a)
  return condition ? `Alert when ${ruleSubject(a)} ${condition}.` : ''
}

const utcDay = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', timeZone: 'UTC' })
const utcDayYear = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', year: 'numeric', timeZone: 'UTC' })

/** The UTC days a metric check read, ending on `lastDay` (YYYY-MM-DD): `Nov 28 UTC`, `Nov 22–28 UTC`, `Oct 30 – Nov 5 UTC`, the years said when they differ; empty without a last day or a window. */
export function windowText(lastDay: string, days: number): string {
  if (!lastDay || !(days >= 1)) return ''
  const end = new Date(`${lastDay}T00:00:00Z`)
  if (Number.isNaN(end.getTime())) return ''
  const start = new Date(end.getTime() - (days - 1) * 86_400_000)
  if (days === 1) return `${utcDay.format(end)} UTC`
  if (start.getUTCFullYear() !== end.getUTCFullYear()) return `${utcDayYear.format(start)} – ${utcDayYear.format(end)} UTC`
  if (start.getUTCMonth() !== end.getUTCMonth()) return `${utcDay.format(start)} – ${utcDay.format(end)} UTC`
  return `${utcDay.format(start)}–${end.getUTCDate()} UTC`
}

/** A silence alert's last value, the age of its latest event when it was checked, as its page says it: `At last check, the latest event was 7 hours old` (floored at 0 as the server floors it, whole minutes under an hour, `less than a minute` under one); for none, that no event had been seen. */
export function silenceAgeText(hours: number | null): string {
  if (hours === null) return 'At last check, no matching event had been seen'
  const age = Math.max(hours, 0)
  const minutes = Math.floor(age * 60)
  const text = minutes < 1 ? 'less than a minute' : age < 1 ? plural(minutes, 'minute') : plural(Math.floor(age), 'hour')
  return `At last check, the latest event was ${text} old`
}

/** The one source a preview or save body carries: the template's, else a silence alert's `where`, else `query` with `read`. list_alerts returns `query` beside the others, and the server refuses two. */
export function alertSource(a: Alert): AlertSource {
  if (a.template) return { template: a.template, fields: a.fields ?? {} }
  if (a.kind === 'silence') return { where: a.where ?? [] }
  return { query: a.query, read: a.read }
}

/** An alert's definition as one string, in a fixed order: its source (`query`, `read`, `where`, `template`, `fields`), condition, window and minimum volume. The same for the same definition whatever else changed (a rename, a pause, a snooze, a restore), so what is read of the definition alone (its backtest) is keyed by it. */
export function definitionKey(a: Alert): string {
  return JSON.stringify([a.query, a.read, a.where ?? null, a.condition, a.window_days, a.min_volume, a.template ?? null, a.fields ?? null])
}

/** Whether `min_volume` means anything to the server: not for silence, and not for a threshold on a stat with no volume metric (its value is what is watched). */
export function takesMinVolume(kind: string, condition: AlertCondition, read: AlertRead): boolean {
  if (kind === 'funnel') return true
  if (kind === 'stat') return condition.type === 'change' || Boolean(read.volume)
  return false
}

/** The condition types a kind of alert may have. */
export function conditionTypes(kind: string): AlertCondition['type'][] {
  if (kind === 'silence') return ['silence']
  if (kind === 'stat' || kind === 'funnel') return ['threshold', 'change']
  return []
}

/** The evaluations `recent` holds at most (list_alerts' 14). */
const RECENT_LIMIT = 14

/** When a breached alert's current breach began: the oldest evaluation of the newest run of breached in `recent` (newest first). An evaluation with no data, a failed one and a broken one neither end the run nor extend it; an ok one ends it. Null when the alert is not breached, and when the run fills a full `recent` with no ok before it (the breach began earlier than `recent` reaches). */
export function breachedSince(a: Alert): string | null {
  if (a.state !== 'breached') return null
  let since: string | null = null
  for (const e of a.recent) {
    if (e.outcome === 'breached') since = e.at
    else if (e.outcome === 'ok') return since
  }
  return a.recent.length >= RECENT_LIMIT ? null : since
}

const SNOOZE_MS = { '1h': 3_600_000, '1d': 86_400_000, '1w': 7 * 86_400_000 }

/** The time a snooze of the choice ends, as an RFC 3339 UTC string without fractions. */
export function snoozeUntil(now: Date, choice: '1h' | '1d' | '1w'): string {
  const end = new Date(now.getTime() + SNOOZE_MS[choice])
  return end.toISOString().replace(/\.\d{3}Z$/, 'Z')
}

const STATE_LABELS: Record<AlertState, string> = {
  pending: 'Pending',
  ok: 'OK',
  breached: 'Breached',
  no_data: 'No data',
  broken: 'Broken',
  paused: 'Paused',
  snoozed: 'Snoozed',
}

/** A state as the console names it: `OK`, `No data`, …; a state it does not know yet (a newer server's) as it is sent. */
export function stateLabel(state: AlertState): string {
  return STATE_LABELS[state] ?? String(state)
}

/** Why the server refuses to check an alert now (archived, of an archived project, paused or snoozed, in that order); null when it may be checked. */
export function checkBlocked(a: Pick<Alert, 'archived_at' | 'paused' | 'state'>, projectArchived = false): string | null {
  if (a.archived_at !== '') return 'Archived alerts are not checked'
  if (projectArchived) return 'Alerts of an archived project are not checked'
  if (a.paused) return 'Paused alerts are not checked'
  if (a.state === 'snoozed') return 'Snoozed alerts are not checked'
  return null
}

/** The event a create's or a save's warning says the project has never sent; null for any other warning. */
function neverSentEvent(w: string): string | null {
  return /^`([^`]+)` has never been sent/.exec(w)?.[1] ?? null
}

/** A warning as the console says it: `Never sent yet: <name>` for an event the project never sent, any other as the server words it. */
export function warningText(w: string): string {
  const name = neverSentEvent(w)
  return name === null ? w : `Never sent yet: ${name}`
}

/** The warnings as the console says them in a few lines: the events the project never sent in one (`Never sent yet: signup, paid`), then each other as the server words it. */
export function warningsText(warnings: string[]): string[] {
  const names = warnings.map(neverSentEvent).filter((n): n is string => n !== null)
  const others = warnings.filter((w) => neverSentEvent(w) === null)
  return names.length > 0 ? [`Never sent yet: ${names.join(', ')}`, ...others] : others
}
