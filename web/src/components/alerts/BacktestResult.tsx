import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react'
import { SparkTip } from '@/components/chart-parts'
import LoadError from '@/components/projects/LoadError'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { formatAlertValue, stateLabel, windowText } from '@/lib/alerts'
import type { Alert, AlertPreview } from '@/lib/api'

type Day = AlertPreview['days'][number]
type Outcome = Day['outcome']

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

/**
 * What the tooltip says of one backtest day: the value in the alert's unit
 * with the comparison value after it (`1,240 vs 1,500`, a change rule's),
 * the outcome (`Breached` in red, `OK`, `No data`) and the window the day
 * judged, ending on it (`Nov 22–28 UTC`; `Nov 28 UTC` for a one-day window).
 */
export function dayTip(day: Day, unit: Alert['unit'], windowDays: number): { value: string; note: string; alarm: boolean; when: string } {
  const vs = day.compare === null ? '' : ` vs ${formatAlertValue(unit, day.compare)}`
  return {
    value: `${formatAlertValue(unit, day.value)}${vs}`,
    note: stateLabel(day.outcome),
    alarm: day.outcome === 'breached',
    when: windowText(day.day, windowDays) || day.day,
  }
}

/** The strip's cells as a screen reader reads them, the day, its value and its outcome. */
function dayText(day: Day, unit: Alert['unit']): string {
  return `${day.day}: ${formatAlertValue(unit, day.value)} — ${stateLabel(day.outcome)}`
}

/**
 * One thin cell a day, coloured by outcome. Hovering (a mouse) or tapping
 * (a finger) the strip says the day under the pointer in a tooltip above it,
 * kept inside the strip's width; a tap elsewhere hides it. The cells are
 * not controls, so the strip reads the pointer itself, and says each day to
 * a screen reader in the cell's own text.
 */
function Strip({ days, unit, windowDays }: { days: Day[]; unit: Alert['unit']; windowDays: number }) {
  const box = useRef<HTMLDivElement>(null)
  const list = useRef<HTMLOListElement>(null)
  const tip = useRef<HTMLDivElement>(null)
  const [at, setAt] = useState<number | null>(null)
  const pick = (e: React.PointerEvent) => {
    const r = list.current!.getBoundingClientRect()
    if (r.width <= 0) return
    setAt(Math.min(days.length - 1, Math.max(0, Math.floor(((e.clientX - r.left) / r.width) * days.length))))
  }
  // Centred over its cell, then pulled back inside the strip at either end.
  useLayoutEffect(() => {
    const el = tip.current
    if (at === null || !el) return
    const width = list.current!.getBoundingClientRect().width
    const w = el.offsetWidth
    el.style.left = `${Math.min(Math.max(0, ((at + 0.5) / days.length) * width - w / 2), Math.max(0, width - w))}px`
  }, [at, days.length])
  // A tap outside the strip puts the tooltip away.
  useEffect(() => {
    if (at === null) return
    const away = (e: PointerEvent) => {
      if (!box.current?.contains(e.target as Node)) setAt(null)
    }
    document.addEventListener('pointerdown', away)
    return () => document.removeEventListener('pointerdown', away)
  }, [at])
  const shown = at === null ? null : days[at]
  return (
    <div ref={box} className="relative min-w-0">
      {shown && (
        <div ref={tip} aria-hidden data-testid="backtest-tip" className="pointer-events-none absolute bottom-full z-50 mb-1.5">
          <SparkTip {...dayTip(shown, unit, windowDays)} />
        </div>
      )}
      <ol
        ref={list}
        data-testid="backtest-strip"
        aria-label="Days"
        className="flex h-3.5 w-full min-w-0 gap-px"
        onPointerDown={pick}
        onPointerMove={(e) => e.pointerType !== 'touch' && pick(e)}
        onPointerLeave={(e) => e.pointerType !== 'touch' && setAt(null)}
      >
        {days.map((d, i) => (
          <li key={d.day} className={`h-full min-w-0 flex-1 rounded-[1px] ${OUTCOME_COLOURS[d.outcome]} ${i === at ? 'relative z-10 ring-2 ring-foreground/70' : ''}`}>
            <span className="sr-only">{dayText(d, unit)}</span>
          </li>
        ))}
      </ol>
    </div>
  )
}

/** A metric alert's backtest: the headline with the periods directly under it, then a thin strip of one cell a day (shrinking to fit a phone) with its first and last dates, and a key to the colours. */
function MetricResult({ unit, windowDays, preview }: { unit: Alert['unit']; windowDays: number; preview: AlertPreview }) {
  const { headline, detail } = metricSummary(preview)
  const days = preview.days
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <div className="flex min-w-0 flex-col gap-0.5">
        <p className="text-base font-semibold text-balance">{headline}</p>
        {detail && <p className="text-sm text-muted-foreground">{detail}</p>}
      </div>
      {days.length > 0 && (
        <div className="flex min-w-0 flex-col gap-1.5">
          <Strip days={days} unit={unit} windowDays={windowDays} />
          <div aria-hidden className="flex justify-between gap-2 text-xs text-muted-foreground tabular-nums">
            <span>{shortDay(days[0].day)}</span>
            <span>{shortDay(days[days.length - 1].day)}</span>
          </div>
          <ul aria-label="Key" className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted-foreground">
            {(['breached', 'ok', 'no_data'] as const).map((o) => (
              <li key={o} className="flex items-center gap-1.5">
                <span aria-hidden className={`size-2.5 rounded-[2px] ${OUTCOME_COLOURS[o]}`} />
                {stateLabel(o)}
              </li>
            ))}
          </ul>
        </div>
      )}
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
  return <MetricResult unit={alert.unit} windowDays={alert.window_days} preview={preview} />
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
      <Skeleton aria-hidden className="h-3.5 w-full" />
    </div>
  )
}
