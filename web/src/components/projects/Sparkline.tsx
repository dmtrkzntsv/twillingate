import { Area, AreaChart, ResponsiveContainer, Tooltip } from 'recharts'
import { SparkTip } from '@/components/chart-parts'
import type { UsageDay } from '@/lib/api'
import { formatTick } from '@/lib/chart'
import { formatExact } from '@/lib/format'
import { eventCount } from '@/lib/units'

interface Point {
  day: string
  n: number
}

/** What the tooltip says of one day: its events in full (`1,240 events`) and the day (`Nov 28`). */
export function dayTip({ day, n }: Point): { value: string; when: string } {
  const count = Math.round(n)
  return { value: `${formatExact(count)} ${count === 1 ? 'event' : 'events'}`, when: formatTick(day) }
}

/** The tooltip's content: the hovered day, the row recharts hands it; nothing while no day is hovered. */
export function DayTip({ active, payload }: { active?: boolean; payload?: readonly { payload?: unknown }[] }) {
  const point = payload?.[0]?.payload as Point | undefined
  if (!active || !point) return null
  return <SparkTip {...dayTip(point)} />
}

/**
 * Events per day (`eventCount`), as a small area with no axes; hovering a
 * day says its count in a tooltip. Hidden from screen readers: the card
 * says the total.
 */
export default function Sparkline({ series }: { series: UsageDay[] }) {
  const data: Point[] = series.map((d) => ({ day: d.day, n: eventCount(d) }))
  return (
    <div className="h-10 w-full" aria-hidden>
      <ResponsiveContainer>
        {/* The cursor of the link it sits in, not recharts' arrow. */}
        <AreaChart data={data} margin={{ top: 4, right: 3, bottom: 3, left: 3 }} style={{ cursor: 'inherit' }}>
          {/* Above the pointer (under it the card's forms link would cover it), and kept inside the chart's width, so a phone's page does not scroll sideways. */}
          <Tooltip
            cursor={false}
            isAnimationActive={false}
            allowEscapeViewBox={{ x: false, y: true }}
            reverseDirection={{ y: true }}
            wrapperStyle={{ zIndex: 20 }}
            content={({ active, payload }) => <DayTip active={active} payload={payload} />}
          />
          <Area
            type="monotone"
            dataKey="n"
            stroke="var(--chart-1)"
            fill="var(--chart-1)"
            fillOpacity={0.15}
            strokeWidth={1.5}
            isAnimationActive={false}
            activeDot={{ r: 2.5, fill: 'var(--chart-1)', stroke: 'var(--card)', strokeWidth: 1 }}
          />
        </AreaChart>
      </ResponsiveContainer>
    </div>
  )
}
