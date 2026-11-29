import { useInfiniteQuery } from '@tanstack/react-query'
import type { AlertActions } from '@/hooks/use-alert-actions'
import { formatAlertValue, silenceAgeText, windowText } from '@/lib/alerts'
import type { Alert } from '@/lib/api'
import { alertHistoryQuery } from '@/lib/queries'
import { formatAgo } from '@/lib/units'
import { CheckNow } from './AlertActions'
import AlertDefinition from './AlertDefinition'
import AlertStateBadge from './AlertStateBadge'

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
 * which leaves the last value as it was); none otherwise.
 */
function useComparison(projectId: number, a: Alert): string {
  const history = useInfiniteQuery({ ...alertHistoryQuery(projectId, a.id), enabled: a.condition.type === 'change' })
  if (a.condition.type !== 'change' || !a.last_evaluated_at) return ''
  const row = history.data?.pages[0]?.evaluations.find((e) => e.at === a.last_evaluated_at)
  if (!row || row.outcome === 'error' || row.value !== a.last_value || row.compare === null) return ''
  return againstText(a, row.compare)
}

/** The card's answer: the last value large (with a change's comparison), a silence alert's age at its last check, or that it waits for one. */
function Value({ projectId, alert }: { projectId: number; alert: Alert }) {
  const comparison = useComparison(projectId, alert)
  if (alert.state === 'pending') return <p className="text-lg text-muted-foreground">Waiting for a check</p>
  if (alert.kind === 'silence') return <p className="text-lg font-medium [overflow-wrap:anywhere]">{silenceAgeText(alert.last_value)}</p>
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
 * The alert page's anchor: its state, its answer (the last value large; a
 * silence alert's event age at the last check; `Waiting for a check`), why
 * it has no data or is broken, the rule in one sentence, then the UTC days
 * the last check read, when that was, and **Check now**. An archived
 * alert says when it was archived instead, and has no Check now.
 */
export default function AlertStatus({ projectId, alert, actions, projectArchived, now }: Props) {
  const archived = alert.archived_at !== ''
  const reason = (alert.state === 'broken' || alert.state === 'no_data') && alert.reason
  const meta = [
    alert.kind !== 'silence' && alert.kind !== '' ? windowText(alert.last_day, alert.window_days) : '',
    alert.last_evaluated_at ? `Checked ${formatAgo(alert.last_evaluated_at, new Date(now))}` : '',
    archived ? `Archived ${archivedFormat.format(new Date(alert.archived_at))}` : '',
  ].filter(Boolean)
  return (
    <section aria-label="Status" className="flex min-w-0 flex-col gap-5 rounded-xl border bg-card p-4 shadow-xs sm:p-6">
      <div className="flex min-w-0 flex-col items-start gap-3">
        <AlertStateBadge alert={alert} />
        <Value projectId={projectId} alert={alert} />
        {reason && (
          <p className={`text-sm [overflow-wrap:anywhere] ${alert.state === 'broken' ? 'text-amber-600 dark:text-amber-400' : 'text-muted-foreground'}`}>{alert.reason}</p>
        )}
      </div>
      <AlertDefinition alert={alert} />
      {(meta.length > 0 || !archived) && (
        <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-3 border-t pt-4">
          <p data-testid="alert-meta" className="min-w-0 text-sm text-muted-foreground tabular-nums">
            {meta.join(' · ')}
          </p>
          {!archived && <CheckNow alert={alert} actions={actions} projectArchived={projectArchived} />}
        </div>
      )}
    </section>
  )
}
