import { useInfiniteQuery } from '@tanstack/react-query'
import type { AlertActions } from '@/hooks/use-alert-actions'
import { formatAge, formatAlertValue, windowText } from '@/lib/alerts'
import type { Alert } from '@/lib/api'
import { alertHistoryQuery } from '@/lib/queries'
import { formatAgo } from '@/lib/units'
import { CheckNow } from './AlertActions'
import AlertDefinition from './AlertDefinition'
import AlertStateBadge from './AlertStateBadge'
import AlertTrend from './AlertTrend'

const archivedFormat = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', year: 'numeric' })

/** A change rule's comparison as it follows the value: `vs 1,500 the previous day`; empty for any other rule. */
function againstText(a: Alert, compare: number): string {
  const c = a.condition
  if (c.type !== 'change') return ''
  const span = a.window_days === 1 ? 'day' : `${a.window_days} days`
  return `vs ${formatAlertValue(a.unit, compare)} ${c.against === 'previous' ? `the previous ${span}` : `the same ${span} a week earlier`}`
}

/**
 * A change rule's comparison at its last check: the `compare` of the
 * history row that check wrote, read from the history the page loads
 * anyway. Only a row with the value the card shows (not a failed check's,
 * which leaves the last value as it was); none otherwise. While a check
 * is requested the card has no time to match (Check now clears it, keeping
 * the reading), so the newest row with the shown value stands for it.
 */
function useComparison(projectId: number, a: Alert): string {
  const history = useInfiniteQuery({ ...alertHistoryQuery(projectId, a.id), enabled: a.condition.type === 'change' })
  if (a.condition.type !== 'change' || unchecked(a)) return ''
  const rows = history.data?.pages[0]?.evaluations ?? []
  const row = a.last_evaluated_at ? rows.find((e) => e.at === a.last_evaluated_at) : rows[0]
  if (!row || row.outcome === 'error' || row.value !== a.last_value || row.compare === null) return ''
  return againstText(a, row.compare)
}

/** Whether the alert has no reading to show: new, paused or snoozed. Not the same as an empty `last_evaluated_at`, which Check now also leaves while the last reading stands. */
function unchecked(a: Alert): boolean {
  return a.state === 'pending' || a.state === 'paused' || a.state === 'snoozed'
}

/** Why an alert has no check to show: paused or snoozed (either resets the alert, its last check gone with it), else waiting for one. */
function uncheckedText(a: Alert): string {
  if (a.state === 'paused') return 'Not checked while paused'
  if (a.state === 'snoozed') return 'Not checked while snoozed'
  return 'Waiting for a check'
}

/** The card's answer: the last value large (with a change's comparison), a silence alert's event age at its last check under that label (only once it has one: a pause or a snooze leaves none), or that it waits for one. */
function Value({ projectId, alert }: { projectId: number; alert: Alert }) {
  const comparison = useComparison(projectId, alert)
  if (alert.state === 'pending') return <p className="text-lg text-muted-foreground">Waiting for a check</p>
  if (alert.kind === 'silence') {
    if (unchecked(alert)) return <p className="text-lg text-muted-foreground">{uncheckedText(alert)}</p>
    return (
      <div className="flex min-w-0 flex-col gap-1">
        <p className="text-sm text-muted-foreground">Event age at last check</p>
        {alert.last_value === null ? (
          <p className="text-lg font-medium">No matching event seen</p>
        ) : (
          <p data-testid="alert-value" className="text-4xl leading-none font-semibold tracking-tight tabular-nums">
            {formatAge(alert.last_value)}
          </p>
        )}
      </div>
    )
  }
  if (alert.last_value === null) return null
  return (
    <p className="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1">
      <span data-testid="alert-value" className="text-4xl leading-none font-semibold tracking-tight tabular-nums">
        {alert.last_value_text}
      </span>
      {comparison && <span className="text-sm text-muted-foreground tabular-nums">{comparison}</span>}
    </p>
  )
}

interface Props {
  projectId: number
  alert: Alert
  actions: AlertActions
  projectArchived: boolean
  /** The time `Checked … ago` is said against, ticking with the page. */
  now: number
}

/**
 * The alert page's anchor: its state over its answer (the last value large;
 * a silence alert's event age at the last check, or `Not checked while
 * paused` when it has none; `Waiting for a check`)
 * beside a metric alert's recent values (none while it waits for a check,
 * whose readings may be of the rule before an edit), why it has no data or
 * is broken, and the rule in
 * one sentence close under it; then a footer with the UTC days the last
 * check read over when that was, and **Check now** at the right. An
 * archived alert says when it was archived instead, and has no Check now.
 */
export default function AlertStatus({ projectId, alert, actions, projectArchived, now }: Props) {
  const archived = alert.archived_at !== ''
  const reason = (alert.state === 'broken' || alert.state === 'no_data') && alert.reason
  const meta = [
    alert.kind !== 'silence' && alert.kind !== '' ? windowText(alert.last_day, alert.window_days) : '',
    alert.last_evaluated_at ? `Checked ${formatAgo(alert.last_evaluated_at, new Date(now))}` : alert.check_pending ? 'Checking…' : '',
    archived ? `Archived ${archivedFormat.format(new Date(alert.archived_at))}` : '',
  ].filter(Boolean)
  return (
    <section aria-label="Status" className="flex min-w-0 flex-col gap-5 rounded-xl border bg-card p-4 shadow-xs sm:p-6">
      <div className="flex min-w-0 flex-col items-start gap-3">
        {/* The state over the answer at the left, the recent values at the right (below them on a phone, when they do not fit), their bottoms lined up. */}
        <div className="flex w-full min-w-0 flex-wrap items-end justify-between gap-x-6 gap-y-3">
          <div className="flex min-w-0 flex-col items-start gap-2 sm:gap-3">
            <AlertStateBadge alert={alert} />
            <Value projectId={projectId} alert={alert} />
          </div>
          {alert.state !== 'pending' && <AlertTrend alert={alert} />}
        </div>
        {reason && (
          <p className={`text-sm [overflow-wrap:anywhere] ${alert.state === 'broken' ? 'text-amber-600 dark:text-amber-400' : 'text-muted-foreground'}`}>{alert.reason}</p>
        )}
        <AlertDefinition alert={alert} />
      </div>
      {(meta.length > 0 || !archived) && (
        <div className="flex min-w-0 items-center justify-between gap-4 border-t pt-4">
          {/* One fact a line, so the button keeps its place at the right on a phone. */}
          <p data-testid="alert-meta" className="flex min-w-0 flex-col text-sm text-muted-foreground tabular-nums">
            {meta.map((m, i) => (
              <span key={m}>
                {m}
                {i < meta.length - 1 && <span className="sr-only"> · </span>}
              </span>
            ))}
          </p>
          {!archived && (
            <div className="shrink-0">
              <CheckNow alert={alert} actions={actions} projectArchived={projectArchived} />
            </div>
          )}
        </div>
      )}
    </section>
  )
}
