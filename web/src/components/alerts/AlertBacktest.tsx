import { useId, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ChevronDownIcon } from 'lucide-react'
import { definitionKey } from '@/lib/alerts'
import type { Alert } from '@/lib/api'
import { alertPreviewQuery } from '@/lib/queries'
import { BacktestAnswer } from './BacktestResult'

/**
 * **Backtest**, a closed disclosure: once opened, how the saved alert would
 * have fired over the past (`preview_alert` with its id), read again once
 * its definition changes (an edit here, elsewhere or by an agent; not a
 * rename, a pause or a snooze), from the cache for five minutes otherwise.
 * Not for an archived or a broken alert, which the page does not show it for.
 */
export default function AlertBacktest({ projectId, alert }: { projectId: number; alert: Alert }) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const runnable = alert.archived_at === '' && alert.kind !== ''
  const saved = useQuery({ ...alertPreviewQuery(projectId, alert.id, definitionKey(alert)), enabled: runnable && open })
  if (!runnable) return null
  return (
    <section aria-labelledby={`${id}-title`} className="flex min-w-0 flex-col rounded-lg border">
      <h3 id={`${id}-title`} className="text-base font-semibold">
        <button
          type="button"
          aria-expanded={open}
          aria-controls={`${id}-body`}
          onClick={() => setOpen(!open)}
          className="flex w-full items-center justify-between gap-2 rounded-lg p-4 text-left focus-visible:ring-[3px] focus-visible:ring-inset focus-visible:ring-ring/50 focus-visible:outline-none"
        >
          Backtest
          <ChevronDownIcon aria-hidden className={`size-4 text-muted-foreground transition-transform ${open ? 'rotate-180' : ''}`} />
        </button>
      </h3>
      {open && (
        <div id={`${id}-body`} className="flex min-w-0 flex-col gap-2 px-4 pb-4">
          <p className="text-sm text-muted-foreground">How the saved rule would have fired over the past.</p>
          <BacktestAnswer alert={alert} query={saved} what="the backtest" />
        </div>
      )}
    </section>
  )
}
