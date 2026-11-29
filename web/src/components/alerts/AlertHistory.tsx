import { useEffect, useId, useRef, useState } from 'react'
import { useInfiniteQuery, useQueryClient } from '@tanstack/react-query'
import LoadError from '@/components/projects/LoadError'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { formatAlertValue, stateLabel } from '@/lib/alerts'
import type { Alert, AlertEvaluation } from '@/lib/api'
import { alertHistoryQuery } from '@/lib/queries'

const whenFormat = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })

/** The checks shown before Show all checks. */
const RECENT = 3

/** The columns a 360px phone has no room for: their values fold under the value instead. */
const WIDE = 'hidden sm:table-cell'

/** A column heading: small and muted, so the readings carry the weight. */
const HEAD = 'h-9 text-xs font-medium text-muted-foreground'

/** A figure's column, heading and cells: right-aligned, so the digits line up. */
const FIGURE = 'text-right tabular-nums'

/** An outcome's text colour: red breached, amber broken, green ok, muted without data, as the state badge. */
const OUTCOME_COLOURS: Record<AlertEvaluation['outcome'], string> = {
  ok: 'text-emerald-600 dark:text-emerald-400',
  breached: 'text-destructive',
  broken: 'text-amber-600 dark:text-amber-400',
  no_data: 'text-muted-foreground',
  error: 'text-destructive',
}

/** The days an evaluation read, `<from> to <to>`; a dash for none (a silence check's). */
function days(e: AlertEvaluation): string {
  return e.from && e.to ? e.from + ' to ' + e.to : '—'
}

/** The extra columns the loaded checks have anything in: the days read (not a silence alert's), what was compared with (a change's), the volume. */
function columnsOf(rows: AlertEvaluation[]) {
  return {
    days: rows.some((e) => e.from !== ''),
    compare: rows.some((e) => e.compare !== null),
    volume: rows.some((e) => e.volume !== null),
  }
}

/**
 * **Recent checks**: the alert's latest three evaluations, newest first,
 * when each was made (the browser's time, which the heading says), its
 * value (a silence alert's event age) and its outcome, with the error
 * under a failed one. A quiet toggle beside the heading shows every loaded
 * one, with **Load more** while there are older, and the days read, what
 * was compared with and the volume where the checks have them: as columns
 * from `sm`, under the value on a phone. It says **Show all checks** while
 * there are more checks than the three, **Show check details** when only
 * those columns would appear. A check served later (the alert's
 * `last_evaluated_at` moves) is read in.
 */
export default function AlertHistory({ projectId, alert }: { projectId: number; alert: Alert }) {
  const id = useId()
  const client = useQueryClient()
  const query = alertHistoryQuery(projectId, alert.id)
  const history = useInfiniteQuery(query)
  const [all, setAll] = useState(false)
  // A served check changes `last_evaluated_at`; the first value is what the page opened with.
  const seen = useRef(alert.last_evaluated_at)
  useEffect(() => {
    if (seen.current === alert.last_evaluated_at) return
    seen.current = alert.last_evaluated_at
    void client.invalidateQueries({ queryKey: query.queryKey })
  }, [alert.last_evaluated_at, client, query.queryKey])

  const loaded = history.data?.pages.flatMap((p) => p.evaluations)
  const rows = loaded && (all ? loaded : loaded.slice(0, RECENT))
  // More checks than the recent ones (loaded or not), or only more to say of them (the days, the comparison, the volume).
  const moreChecks = loaded !== undefined && (loaded.length > RECENT || history.hasNextPage)
  const more = loaded !== undefined && (moreChecks || Object.values(columnsOf(loaded)).some(Boolean))
  const cols = all && rows ? columnsOf(rows) : { days: false, compare: false, volume: false }
  const toggle = moreChecks ? (all ? 'Show fewer checks' : 'Show all checks') : all ? 'Hide check details' : 'Show check details'
  return (
    <section aria-labelledby={id + '-title'} className="flex min-w-0 flex-col gap-3">
      <div className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h3 id={id + '-title'} className="text-base font-semibold">
          Recent checks
        </h3>
        {more && rows && rows.length > 0 && (
          <button
            type="button"
            aria-expanded={all}
            aria-controls={id + '-table'}
            onClick={() => setAll(!all)}
            className="-mx-1 rounded-md px-1 py-0.5 text-sm text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
          >
            {toggle}
          </button>
        )}
      </div>
      {history.error && !history.data ? (
        <LoadError what="the checks" error={history.error} onRetry={() => void history.refetch()} />
      ) : !rows ? (
        <Skeleton aria-hidden className="h-24 w-full" />
      ) : rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">Not checked yet</p>
      ) : (
        <>
          {history.isRefetchError && <LoadError what="the latest checks" error={history.error!} onRetry={() => void history.refetch()} />}
          <Table id={id + '-table'}>
            <TableHeader>
              <TableRow>
                <TableHead className={HEAD}>When (local)</TableHead>
                {cols.days && <TableHead className={HEAD + ' ' + WIDE}>Days</TableHead>}
                <TableHead className={HEAD + ' ' + FIGURE}>{alert.unit === 'hours' ? 'Event age' : 'Value'}</TableHead>
                {cols.compare && <TableHead className={HEAD + ' ' + FIGURE + ' ' + WIDE}>Compared with</TableHead>}
                {cols.volume && <TableHead className={HEAD + ' ' + FIGURE + ' ' + WIDE}>Volume</TableHead>}
                <TableHead className={HEAD}>Outcome</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((e) => {
                const folded = [
                  cols.days && e.from ? days(e) : '',
                  cols.compare && e.compare !== null ? 'vs ' + formatAlertValue(alert.unit, e.compare) : '',
                  cols.volume && e.volume !== null ? 'volume ' + formatAlertValue('count', e.volume) : '',
                ].filter(Boolean)
                return (
                  <TableRow key={e.id}>
                    <TableCell className="whitespace-nowrap tabular-nums">{whenFormat.format(new Date(e.at))}</TableCell>
                    {cols.days && <TableCell className={WIDE + ' whitespace-nowrap tabular-nums'}>{days(e)}</TableCell>}
                    <TableCell className={FIGURE + ' whitespace-normal'}>
                      {formatAlertValue(alert.unit, e.value)}
                      {folded.length > 0 && (
                        // One fact a line, so a narrow cell never breaks one in two; the separator is for screen readers.
                        <span data-folded className="block text-xs text-muted-foreground sm:hidden">
                          {folded.map((f, i) => (
                            <span key={f} className="block">
                              {i > 0 && <span className="sr-only"> · </span>}
                              {f}
                            </span>
                          ))}
                        </span>
                      )}
                    </TableCell>
                    {cols.compare && <TableCell className={WIDE + ' ' + FIGURE}>{formatAlertValue(alert.unit, e.compare)}</TableCell>}
                    {cols.volume && <TableCell className={WIDE + ' ' + FIGURE}>{formatAlertValue('count', e.volume)}</TableCell>}
                    <TableCell className="whitespace-normal">
                      <span className={OUTCOME_COLOURS[e.outcome]}>{e.outcome === 'error' ? 'Error' : stateLabel(e.outcome)}</span>
                      {e.error && <p className="text-xs [overflow-wrap:anywhere] text-muted-foreground">{e.error}</p>}
                    </TableCell>
                  </TableRow>
                )
              })}
            </TableBody>
          </Table>
          {all && history.isFetchNextPageError && (
            <LoadError what="more of the checks" error={history.error!} onRetry={() => void history.fetchNextPage()} />
          )}
          {all && history.hasNextPage && !history.isFetchNextPageError && (
            <Button type="button" variant="outline" size="sm" className="self-start" disabled={history.isFetchingNextPage} onClick={() => void history.fetchNextPage()}>
              Load more
            </Button>
          )}
        </>
      )}
    </section>
  )
}
