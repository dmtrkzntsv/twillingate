import { Line, LineChart, ResponsiveContainer, Tooltip, YAxis } from 'recharts'
import { SparkTip } from '@/components/chart-parts'
import { formatAlertValue, stateLabel } from '@/lib/alerts'
import type { Alert, AlertUnit } from '@/lib/api'
import { cn } from '@/lib/utils'

type Check = Alert['recent'][number]

interface Props {
  /** The alert's newest evaluations, newest first, as list_alerts answers them. */
  recent: Alert['recent']
  /** The alert's unit, which the tooltip says a value in. */
  unit: AlertUnit
  className?: string
}

/** When a check was made, in the browser's time: `Nov 28, 21:48`. */
const checkTime = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })

/**
 * What the tooltip says of one check: its value in the alert's unit (none
 * without one), its outcome unless OK (`Breached` and `Error` in red, `No
 * data`, `Broken`), and when it was made.
 */
export function checkTip(check: Check, unit: AlertUnit): { value: string; note: string; alarm: boolean; when: string } {
  return {
    value: check.value === null ? '' : formatAlertValue(unit, check.value),
    note: check.outcome === 'ok' ? '' : check.outcome === 'error' ? 'Error' : stateLabel(check.outcome),
    alarm: check.outcome === 'breached' || check.outcome === 'error',
    when: checkTime.format(new Date(check.at)),
  }
}

/** The tooltip's content: the hovered check, the row recharts hands it; nothing while no point is hovered. */
export function CheckTip({ active, payload, unit }: { active?: boolean; payload?: readonly { payload?: unknown }[]; unit: AlertUnit }) {
  const check = payload?.[0]?.payload as Check | undefined
  if (!active || !check) return null
  return <SparkTip {...checkTip(check, unit)} />
}

/**
 * An alert's recent values, oldest to newest, as a small line with no axes,
 * a red dot on each breached evaluation; hovering a point says its check
 * in a tooltip. Hidden from screen readers: the row says the last value
 * and the state. Draws nothing with fewer than two values to join.
 */
export default function AlertSparkline({ recent, unit, className }: Props) {
  // Reversed into a copy: `recent` is the query cache's.
  const data = [...recent].reverse().map((e) => ({ ...e, breached: e.outcome === 'breached' }))
  if (data.filter((d) => d.value !== null).length < 2) return null
  return (
    <div className={cn('h-8', className)} aria-hidden>
      <ResponsiveContainer>
        {/* The cursor of the row's link, not recharts' arrow. */}
        <LineChart data={data} margin={{ top: 4, right: 4, bottom: 4, left: 4 }} style={{ cursor: 'inherit' }}>
          {/* Its own range, not from zero: the sparkline is for the shape. */}
          <YAxis hide domain={['dataMin', 'dataMax']} />
          {/* Out of the small box, above the pointer; checks without a value (no data, an error) are hovered too. */}
          <Tooltip
            cursor={false}
            filterNull={false}
            isAnimationActive={false}
            allowEscapeViewBox={{ x: true, y: true }}
            reverseDirection={{ y: true }}
            wrapperStyle={{ zIndex: 20 }}
            content={({ active, payload }) => <CheckTip active={active} payload={payload} unit={unit} />}
          />
          <Line
            type="monotone"
            dataKey="value"
            stroke="var(--chart-1)"
            strokeWidth={1.5}
            connectNulls
            isAnimationActive={false}
            dot={(p: { index: number; cx?: number; cy?: number }) =>
              data[p.index]?.breached && data[p.index].value !== null && p.cx !== undefined && p.cy !== undefined ? (
                <circle key={p.index} data-breached cx={p.cx} cy={p.cy} r={2} fill="var(--destructive)" stroke="none" />
              ) : (
                <g key={p.index} />
              )
            }
            // The hovered check's dot, red when breached; none on a check without a value, which the line skips.
            activeDot={(p: { index?: number; cx?: number; cy?: number }) => {
              const point = p.index === undefined ? undefined : data[p.index]
              if (!point || point.value === null || p.cx === undefined || p.cy === undefined) return <g />
              return <circle cx={p.cx} cy={p.cy} r={2.5} fill={point.breached ? 'var(--destructive)' : 'var(--chart-1)'} stroke="var(--background)" strokeWidth={1} />
            }}
          />
        </LineChart>
      </ResponsiveContainer>
    </div>
  )
}
