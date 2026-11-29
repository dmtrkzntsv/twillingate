import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { PlusIcon } from 'lucide-react'
import { Link, useSearchParams } from 'react-router'
import LoadError from '@/components/projects/LoadError'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import { listValueText, shortCondition } from '@/lib/alerts'
import type { Alert } from '@/lib/api'
import { alertPath, rangeParams } from '@/lib/project-tabs'
import { alertsQuery } from '@/lib/queries'
import AlertSparkline from './AlertSparkline'
import AlertStateBadge, { stateDetail } from './AlertStateBadge'
import NewAlertDialog from './NewAlertDialog'

/** The list's three right-hand columns from `lg` (last value, recent checks, state) and the room between them, shared by the header and every row so they line up. */
const LG_COLUMNS = 'lg:grid-cols-[7rem_5.5rem_9rem] lg:gap-x-8'

/** The room between the name's column and the figures from `lg`, the same in the header and every row. */
const LG_LEAD = 'lg:gap-x-10'

/**
 * One alert's row, a link to its page. Below `sm` a grid: the name (up to
 * two lines) beside the last value, then what it watches (in short) beside a compact
 * state (a breach's start or a snooze's end on a muted line right under the badge). From `sm` the name
 * and condition stack at the left, the value, recent values and state in a
 * row at the right; from `lg` those three sit in the header's columns.
 * A broken alert says why under its name.
 */
function Row({ alert, to }: { alert: Alert; to: string }) {
  const condition = shortCondition(alert)
  // A breach's start or a snooze's end, on a muted line under the state.
  const detail = stateDetail(alert)
  return (
    <li className="border-b last:border-b-0">
      <Link
        to={to}
        className={`grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-3 gap-y-1 rounded-md px-1 py-3 hover:bg-accent/50 sm:flex sm:items-center sm:gap-x-6 ${LG_LEAD}`}
      >
        {/* Its children are the grid's cells below sm (display: contents), a column from sm. */}
        <span className="contents sm:flex sm:min-w-0 sm:flex-1 sm:flex-col sm:gap-0.5">
          <span className="col-start-1 row-start-1 line-clamp-2 font-medium [overflow-wrap:anywhere] sm:line-clamp-1">{alert.name}</span>
          {condition && (
            <span data-condition className="col-start-1 row-start-2 truncate text-sm text-muted-foreground">
              {condition}
            </span>
          )}
          {alert.state === 'broken' && alert.reason && <span className="col-span-2 text-sm break-words text-amber-600 dark:text-amber-400">{alert.reason}</span>}
          {detail && <span className="col-start-2 row-start-3 justify-self-end text-right text-xs text-muted-foreground tabular-nums first-letter:uppercase sm:hidden">{detail}</span>}
        </span>
        <span className={`contents sm:flex sm:shrink-0 sm:items-center sm:gap-5 lg:grid ${LG_COLUMNS}`}>
          <span className="col-start-2 row-start-1 justify-self-end text-sm whitespace-nowrap tabular-nums sm:col-start-auto sm:row-start-auto lg:text-right lg:whitespace-normal">
            {listValueText(alert)}
          </span>
          {/* Its own cell, held even when there is no line to draw, so the state stays in the third column. */}
          <span data-sparkline className="hidden w-24 sm:block lg:w-full">
            <AlertSparkline recent={alert.recent} unit={alert.unit} className="w-full" />
          </span>
          {/* The state alone in its badge; from sm a breach's start or a snooze's end on a muted line under it (below sm that line is the grid's third row). */}
          <span className="col-start-2 row-start-2 flex min-w-0 flex-col items-end gap-0.5 justify-self-end sm:col-start-auto sm:row-start-auto sm:w-36 lg:w-auto lg:items-start lg:justify-self-start">
            <AlertStateBadge alert={alert} compact />
            {detail && <span className="hidden text-xs text-muted-foreground tabular-nums first-letter:uppercase sm:block">{detail}</span>}
          </span>
        </span>
      </Link>
    </li>
  )
}

/** The list's column headings, from `lg` only, where the rows' figures sit in columns; hidden from screen readers, as each row's link says what its figures are. */
function Header() {
  return (
    <div aria-hidden className={`hidden items-end border-b px-1 pb-2 text-xs font-medium text-muted-foreground lg:flex ${LG_LEAD}`}>
      <span className="min-w-0 flex-1">Alert</span>
      <span className={`grid shrink-0 ${LG_COLUMNS}`}>
        <span className="text-right">Last value</span>
        <span>Recent checks</span>
        <span>Status</span>
      </span>
    </div>
  )
}

/** The New alert button; at the project's live-alert limit it is kept from opening the wizard, with a tooltip saying why. */
function NewAlertButton({ maxLive, full, onClick }: { maxLive: number; full: boolean; onClick: () => void }) {
  const button = (
    // aria-disabled rather than disabled, so it keeps its focus and its tooltip.
    <Button
      type="button"
      size="sm"
      className="aria-disabled:cursor-not-allowed aria-disabled:opacity-50"
      aria-disabled={full || undefined}
      onClick={full ? undefined : onClick}
    >
      <PlusIcon />
      New alert
    </Button>
  )
  if (!full) return button
  return (
    <Tooltip>
      <TooltipTrigger asChild>{button}</TooltipTrigger>
      <TooltipContent>{`A project holds at most ${maxLive} live alerts`}</TooltipContent>
    </Tooltip>
  )
}

/**
 * The Alerts page's list (`/projects/:id/alerts`): the project's live
 * alerts, or its archived ones with `?show=archived`, in the server's
 * order (by name), each row a link to the alert's page keeping the range.
 * The live list (empty or not) has a New alert button, which opens the
 * wizard (NewAlertDialog); the empty list says what an alert is for. An
 * archived project, which the server keeps from new alerts, has no
 * button, and its empty list says to restore it.
 */
export default function AlertsList({ projectId, projectArchived = false }: { projectId: number; projectArchived?: boolean }) {
  const [url] = useSearchParams()
  const archived = url.get('show') === 'archived'
  const q = useQuery(alertsQuery(projectId, archived))
  const [creating, setCreating] = useState(false)
  const search = rangeParams(url).toString()
  const alerts = q.data?.alerts
  const canCreate = !archived && !projectArchived
  // Leaving the Live view (or the project being archived) closes the wizard, so it doesn't reopen on coming back.
  if (!canCreate && creating) setCreating(false)
  const newAlert = q.data && canCreate && (
    <NewAlertButton maxLive={q.data.max_live} full={q.data.alerts.length >= q.data.max_live} onClick={() => setCreating(true)} />
  )

  let body
  if (q.error && !alerts) body = <LoadError what="the alerts" error={q.error} onRetry={() => void q.refetch()} />
  else if (!alerts) body = <Skeleton aria-hidden className="h-24 w-full max-w-4xl" />
  else if (alerts.length === 0 && archived) body = <p className="text-sm text-muted-foreground">Nothing archived</p>
  else if (alerts.length === 0) {
    body = (
      <section aria-label="No alerts yet" className="flex max-w-4xl min-w-0 flex-col items-start gap-2 rounded-lg border p-4">
        <h3 className="text-base font-semibold">No alerts yet</h3>
        <p className="max-w-prose text-sm text-muted-foreground">
          {canCreate
            ? 'Get notified when conversion drops or an expected event stops arriving.'
            : 'An archived project takes no new alerts: restore it to create one.'}
        </p>
        {newAlert}
      </section>
    )
  } else {
    body = (
      <div className="flex max-w-4xl min-w-0 flex-col">
        <Header />
        <ul aria-label="Alerts" className="flex min-w-0 flex-col">
          {alerts.map((a) => (
            <Row key={a.id} alert={a} to={alertPath(projectId, a.id, search)} />
          ))}
        </ul>
      </div>
    )
  }
  return (
    <>
      <div className="flex max-w-4xl min-w-0 flex-col gap-3">
        <div className="flex min-h-8 min-w-0 flex-wrap items-center justify-between gap-2">
          <h2 className="text-lg font-semibold">{archived ? 'Archived alerts' : 'Alerts'}</h2>
          {alerts && alerts.length > 0 && newAlert}
        </div>
        {body}
      </div>
      {/* Outside the branches, so a refetch that turns the empty list into a list leaves an open wizard as it is. */}
      {canCreate && <NewAlertDialog open={creating} onOpenChange={setCreating} projectId={projectId} />}
    </>
  )
}
