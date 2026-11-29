import { useRef } from 'react'
import { ArchiveRestoreIcon, BellIcon, MoreHorizontalIcon, PencilIcon, PlayIcon, RefreshCwIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu'
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip'
import type { AlertActions as Actions } from '@/hooks/use-alert-actions'
import { checkBlocked } from '@/lib/alerts'
import type { Alert } from '@/lib/api'

const SNOOZES = [
  { choice: '1h', label: 'Snooze for 1 hour' },
  { choice: '1d', label: 'Snooze for 1 day' },
  { choice: '1w', label: 'Snooze for 1 week' },
] as const

/**
 * **Check now**, secondary: `Checking…` while a check is pending; kept from
 * a paused or snoozed alert, or one of an archived project, which the
 * server would refuse, with a tooltip saying why. Not for an archived
 * alert, which the page shows it for not at all.
 */
export function CheckNow({ alert, actions, projectArchived = false }: { alert: Alert; actions: Actions; projectArchived?: boolean }) {
  const blocked = checkBlocked(alert, projectArchived)
  const checking = alert.check_pending
  const idle = blocked !== null || checking || actions.pending
  const button = (
    // aria-disabled rather than disabled, so it keeps its focus and its tooltip.
    <Button
      type="button"
      variant="outline"
      size="sm"
      className="aria-disabled:cursor-not-allowed aria-disabled:opacity-50"
      aria-disabled={idle || undefined}
      onClick={idle ? undefined : () => void actions.check(alert.id)}
    >
      <RefreshCwIcon className={checking ? 'animate-spin motion-reduce:animate-none' : undefined} />
      {checking ? 'Checking…' : 'Check now'}
    </Button>
  )
  if (!blocked) return button
  return (
    <Tooltip>
      <TooltipTrigger asChild>{button}</TooltipTrigger>
      <TooltipContent>{blocked}</TooltipContent>
    </Tooltip>
  )
}

/**
 * The alert page's actions, one of them primary: **Edit alert**, or
 * **Resume** while paused, or **Wake** while snoozed, with **Edit alert**
 * then in the menu. **More actions** (…) holds the rest, flat: the three
 * snoozes (not while paused or snoozed), **Pause** (not while paused), and
 * after a separator **Archive**. An archived alert has **Restore** alone.
 * Archive and Restore ask nothing first: each undoes the other.
 */
export default function AlertActions({ alert, actions, onEdit }: { alert: Alert; actions: Actions; onEdit: () => void }) {
  const { id } = alert
  // Set by the menu's Edit alert until the menu has closed.
  const editing = useRef(false)
  if (alert.archived_at !== '') {
    return (
      <Button type="button" size="sm" disabled={actions.pending} onClick={() => void actions.restore(id)}>
        <ArchiveRestoreIcon />
        Restore
      </Button>
    )
  }
  const snoozed = alert.state === 'snoozed'
  const paused = alert.paused
  let primary
  if (paused)
    primary = (
      <Button type="button" size="sm" disabled={actions.pending} onClick={() => void actions.resume(id)}>
        <PlayIcon />
        Resume
      </Button>
    )
  else if (snoozed)
    primary = (
      <Button type="button" size="sm" disabled={actions.pending} onClick={() => void actions.wake(id)}>
        <BellIcon />
        Wake
      </Button>
    )
  else
    primary = (
      <Button type="button" size="sm" disabled={actions.pending} onClick={onEdit}>
        <PencilIcon />
        Edit alert
      </Button>
    )
  return (
    <div className="flex min-w-0 items-center justify-between gap-2 sm:justify-end">
      {primary}
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button type="button" variant="outline" size="icon-sm" aria-label="More actions" disabled={actions.pending}>
            <MoreHorizontalIcon />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent
          align="end"
          className="min-w-44"
          // Edit alert opens its dialog once the menu has closed, so the menu's focus return and pointer lock never fight the dialog's.
          onCloseAutoFocus={(e) => {
            if (!editing.current) return
            editing.current = false
            e.preventDefault()
            onEdit()
          }}
        >
          {(paused || snoozed) && <DropdownMenuItem onSelect={() => (editing.current = true)}>Edit alert</DropdownMenuItem>}
          {!paused &&
            !snoozed &&
            SNOOZES.map((s) => (
              <DropdownMenuItem key={s.choice} onSelect={() => void actions.snooze(id, s.choice)}>
                {s.label}
              </DropdownMenuItem>
            ))}
          {!paused && <DropdownMenuItem onSelect={() => void actions.pause(id)}>Pause</DropdownMenuItem>}
          <DropdownMenuSeparator />
          <DropdownMenuItem onSelect={() => void actions.archive(id)}>Archive</DropdownMenuItem>
        </DropdownMenuContent>
      </DropdownMenu>
    </div>
  )
}
