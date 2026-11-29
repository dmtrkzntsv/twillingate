import { useId, useState } from 'react'
import LoadError from '@/components/projects/LoadError'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { formatAlertValue, stateLabel } from '@/lib/alerts'
import type { Alert, AlertPreview } from '@/lib/api'

type Outcome = AlertPreview['days'][number]['outcome']

const OUTCOME_COLOURS: Record<Outcome, string> = {
  breached: 'bg-destructive',
  ok: 'bg-emerald-500/40',
  no_data: 'bg-muted-foreground/25',
}

/** The days a silence alert's backtest reads (the server's `backtestSilenceDays`). */
const SILENCE_DAYS = 30

function plural(n: number, word: string): string {
  return `${n} ${word}${n === 1 ? '' : 's'}`
}

/** A time as this browser's clock reads it: `Nov 20, 2026, 3:00 PM`. */
function local(iso: string): string {
  return new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
}

/** A UTC calendar day (`2026-11-28`) as a short date, `Nov 28`, read in UTC so it is the same day west of Greenwich. */
function shortDay(day: string): string {
  return new Date(`${day}T00:00:00Z`).toLocaleDateString(undefined, { month: 'short', day: 'numeric', timeZone: 'UTC' })
}

/** The headline of a metric backtest and the line under it: the days breached of those returned (or none had data), then the breach periods (the server's `fired`: an ok day ends one, a day without data leaves it open) and the days without data. */
function metricSummary(preview: AlertPreview): { headline: string; detail: string } {
  const total = preview.days.length
  const breached = preview.days.filter((d) => d.outcome === 'breached').length
  const empty = preview.days.filter((d) => d.outcome === 'no_data').length
  if (total === 0) return { headline: 'No days to preview', detail: '' }
  if (empty === total) return { headline: `No data for any of the last ${total} days`, detail: '' }
  const periods = preview.fired === 0 ? 'No breach periods' : plural(preview.fired, 'breach period')
  return {
    headline: `Breached on ${breached} of ${total} days`,
    detail: empty > 0 ? `${periods} · ${plural(empty, 'day')} without data` : periods,
  }
}

/** A metric alert's backtest: the headline, a strip of one cell a day (shrinking to fit a phone) with its first and last dates, then the periods and a key to the colours. */
function MetricResult({ unit, preview }: { unit: Alert['unit']; preview: AlertPreview }) {
  const { headline, detail } = metricSummary(preview)
  const days = preview.days
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <p className="text-base font-semibold">{headline}</p>
      {days.length > 0 && (
        <div className="flex min-w-0 flex-col gap-1">
          <ol data-testid="backtest-strip" aria-label="Days" className="flex h-6 w-full min-w-0 gap-px">
            {days.map((d) => {
              const text = `${d.day}: ${formatAlertValue(unit, d.value)} — ${stateLabel(d.outcome)}`
              return (
                <li key={d.day} title={text} className={`h-full min-w-0 flex-1 rounded-[1px] ${OUTCOME_COLOURS[d.outcome]}`}>
                  <span className="sr-only">{text}</span>
                </li>
              )
            })}
          </ol>
          <div aria-hidden className="flex justify-between gap-2 text-xs text-muted-foreground tabular-nums">
            <span>{shortDay(days[0].day)}</span>
            <span>{shortDay(days[days.length - 1].day)}</span>
          </div>
        </div>
      )}
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-4 gap-y-1">
        {detail && <p className="text-sm text-muted-foreground">{detail}</p>}
        {days.length > 0 && (
          <ul aria-label="Key" className="ml-auto flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted-foreground">
            {(['breached', 'ok', 'no_data'] as const).map((o) => (
              <li key={o} className="flex items-center gap-1.5">
                <span aria-hidden className={`size-2.5 rounded-[2px] ${OUTCOME_COLOURS[o]}`} />
                {stateLabel(o)}
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  )
}

/** A silence alert's backtest: how many gaps longer than its hours the last 30 days had, the longest, and the whole list (newest first) on request. */
function SilenceResult({ hours, preview }: { hours: number | null; preview: AlertPreview }) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const gaps = preview.gaps
  const limit = hours === null ? '' : ` longer than ${plural(hours, 'hour')}`
  if (gaps.length === 0) return <p className="text-base font-semibold">{`No gaps${limit} in the last ${SILENCE_DAYS} days.`}</p>
  const longest = gaps.reduce((a, g) => (g.hours > a.hours ? g : a))
  // The server sends them oldest first; a copy, since the answer is the query cache's.
  const newest = [...gaps].reverse()
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-0.5">
        <p className="text-base font-semibold">{`${plural(gaps.length, 'gap')}${limit} in the last ${SILENCE_DAYS} days`}</p>
        <p className="text-sm text-muted-foreground">Estimated from past events. Live checks run hourly.</p>
      </div>
      <p className="text-sm break-words">
        <span className="text-muted-foreground">Longest: </span>
        {`${formatAlertValue('hours', longest.hours)}, ${local(longest.from)} – ${local(longest.to)}`}
      </p>
      <Button type="button" variant="outline" size="sm" className="self-start" aria-expanded={open} aria-controls={`${id}-gaps`} onClick={() => setOpen(!open)}>
        {open ? 'Hide gaps' : `Show ${plural(gaps.length, 'gap')}`}
      </Button>
      {open && (
        <ul id={`${id}-gaps`} aria-label="Gaps" className="flex flex-col gap-1 text-sm break-words text-muted-foreground tabular-nums">
          {newest.map((g) => (
            <li key={g.from}>{`${local(g.from)} – ${local(g.to)} · ${formatAlertValue('hours', g.hours)}`}</li>
          ))}
        </ul>
      )}
    </div>
  )
}

/** One backtest's answer: a metric alert's days, or a silence alert's gaps longer than the hours of its condition (pass the condition being previewed, not the saved one). */
export function BacktestResult({ alert, preview }: { alert: Alert; preview: AlertPreview }) {
  if (alert.kind === 'silence') return <SilenceResult hours={alert.condition.type === 'silence' ? alert.condition.hours : null} preview={preview} />
  return <MetricResult unit={alert.unit} preview={preview} />
}

/** A backtest being read (`Running preview…`), failed (`Couldn't load <what>` with Retry), or answered. */
export function BacktestAnswer({
  alert,
  query,
  what = 'the preview',
}: {
  alert: Alert
  query: { data?: AlertPreview; error: Error | null; refetch: () => unknown }
  what?: string
}) {
  if (query.data) return <BacktestResult alert={alert} preview={query.data} />
  if (query.error) return <LoadError what={what} error={query.error} onRetry={() => void query.refetch()} />
  return (
    <div role="status" className="flex min-w-0 flex-col gap-2">
      <p className="text-sm text-muted-foreground">Running preview…</p>
      <Skeleton aria-hidden className="h-6 w-full" />
    </div>
  )
}
