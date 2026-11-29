import { BellOffIcon, BellRingIcon, PauseIcon, TriangleAlertIcon } from 'lucide-react'
import { Badge } from '@/components/ui/badge'
import { breachedSince, stateLabel } from '@/lib/alerts'
import type { Alert } from '@/lib/api'

const sinceFormat = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric' })
const untilFormat = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })

/**
 * When an alert's state began or ends, as the badge follows its name with
 * it: `since Nov 28` (the day a breach began), `until Nov 29, 21:48` (when
 * a snooze wakes, in the browser's own time); empty for any other state,
 * or when the time is not known.
 */
export function stateDetail(alert: Alert): string {
  if (alert.state === 'snoozed') return alert.snoozed_until ? `until ${untilFormat.format(new Date(alert.snoozed_until))}` : ''
  if (alert.state === 'breached') {
    const since = breachedSince(alert)
    return since ? `since ${sinceFormat.format(new Date(since))}` : ''
  }
  return ''
}

/** A label and its detail (`Snoozed until …`): one text, or with `compact` the detail shown only from `sm`. */
function Labelled({ label, detail, compact }: { label: string; detail: string; compact: boolean }) {
  if (!detail) return label
  if (!compact) return `${label} ${detail}`
  return (
    <>
      {label}
      <span className="hidden sm:inline">{` ${detail}`}</span>
    </>
  )
}

/**
 * Where an alert stands, as a badge: Pending, OK, Breached (since the day
 * its current breach began), No data, Broken, Paused, or Snoozed until when
 * it wakes, in the browser's own time. Breached is red, OK green and Broken
 * amber, as the Inbox colours an alert's notifications. `compact` says only
 * Breached or Snoozed below `sm`, where the list says when on a line of its
 * own (`stateDetail`).
 */
export default function AlertStateBadge({ alert, compact = false }: { alert: Alert; compact?: boolean }) {
  switch (alert.state) {
    case 'ok':
      return (
        <Badge variant="outline" className="text-emerald-600 dark:text-emerald-400">
          {stateLabel('ok')}
        </Badge>
      )
    case 'breached':
      return (
        <Badge variant="outline" className="border-destructive/40 text-destructive">
          <BellRingIcon aria-hidden />
          <Labelled label={stateLabel('breached')} detail={stateDetail(alert)} compact={compact} />
        </Badge>
      )
    case 'no_data':
      return (
        <Badge variant="outline" className="text-muted-foreground">
          {stateLabel('no_data')}
        </Badge>
      )
    case 'broken':
      return (
        <Badge variant="outline" className="border-amber-600/40 text-amber-600 dark:text-amber-400">
          <TriangleAlertIcon aria-hidden />
          {stateLabel('broken')}
        </Badge>
      )
    case 'paused':
      return (
        <Badge variant="outline">
          <PauseIcon aria-hidden />
          {stateLabel('paused')}
        </Badge>
      )
    case 'snoozed':
      return (
        <Badge variant="outline">
          <BellOffIcon aria-hidden />
          <Labelled label={stateLabel('snoozed')} detail={stateDetail(alert)} compact={compact} />
        </Badge>
      )
    case 'pending':
      return <Badge variant="outline">{stateLabel('pending')}</Badge>
    default:
      // A state this console does not know yet (a newer server's) still shows, as it is named.
      return <Badge variant="outline">{stateLabel(alert.state)}</Badge>
  }
}
