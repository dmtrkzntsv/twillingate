import { Line, LineChart, ReferenceLine, ResponsiveContainer, YAxis } from 'recharts'
import { recentSeries } from '@/lib/alerts'
import type { Alert } from '@/lib/api'

/**
 * A metric alert's recent values beside its value on the status card,
 * oldest to newest: a 2px line broken at checks with no value (failed or
 * broken ones too), the newest reading marked (red when breached), and for
 * a threshold rule the threshold as a thin dashed line in the same scale,
 * labelled `50% threshold`. A change rule draws its values alone, its
 * percent being of a comparison. Captioned `Last 14 checks` with the count
 * there is. About 128×48 on a phone, 208×64 from `sm`. Hidden from screen
 * readers, since Recent checks under the card lists the same checks.
 * Nothing for a silence alert, or with fewer than two readings.
 */
export default function AlertTrend({ alert }: { alert: Alert }) {
  const s = recentSeries(alert)
  if (!s) return null
  const n = s.points.length
  const last = s.points[s.latest].value!
  // Above the readings, the label goes under the line, into the plot; below them, over it.
  const labelBelow = s.threshold !== null && s.threshold >= last
  return (
    <figure aria-hidden data-trend className="flex shrink-0 flex-col items-end gap-1">
      <div className="h-12 w-32 sm:h-16 sm:w-52">
        <ResponsiveContainer>
          <LineChart data={s.points} margin={{ top: 4, right: 4, bottom: 4, left: 4 }}>
            <YAxis hide domain={s.domain} />
            {s.threshold !== null && (
              <ReferenceLine
                y={s.threshold}
                stroke="var(--muted-foreground)"
                strokeOpacity={0.7}
                strokeDasharray="3 3"
                strokeWidth={1}
                label={{ value: s.thresholdLabel, position: labelBelow ? 'insideBottomLeft' : 'insideTopLeft', fontSize: 10, fill: 'var(--muted-foreground)' }}
              />
            )}
            <Line
              type="linear"
              dataKey="value"
              stroke="var(--chart-1)"
              strokeWidth={2}
              connectNulls={false}
              isAnimationActive={false}
              activeDot={false}
              dot={(p: { index: number; cx?: number; cy?: number }) =>
                p.index === s.latest && p.cx !== undefined && p.cy !== undefined ? (
                  <circle
                    key={p.index}
                    data-latest
                    data-breached={s.points[p.index].breached || undefined}
                    cx={p.cx}
                    cy={p.cy}
                    r={3.5}
                    fill={s.points[p.index].breached ? 'var(--destructive)' : 'var(--chart-1)'}
                    stroke="var(--card)"
                    strokeWidth={1.5}
                  />
                ) : (
                  <g key={p.index} />
                )
              }
            />
          </LineChart>
        </ResponsiveContainer>
      </div>
      <figcaption className="text-xs text-muted-foreground tabular-nums">{`Last ${n} checks`}</figcaption>
    </figure>
  )
}
