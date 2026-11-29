import { useId, useState } from 'react'
import { ChevronDownIcon } from 'lucide-react'
import { describeSource, ruleSentenceParts, volumeFloorText } from '@/lib/alerts'
import type { Alert } from '@/lib/api'

/** Whether an alert's query is worth showing: one no template made (an agent's), or a broken one's, whatever made it, since its template line would describe what no longer holds. */
export function showsQuery(alert: Alert): boolean {
  return !alert.template || alert.kind === ''
}

/**
 * **View query**, a closed disclosure holding an alert's stored query as
 * JSON (a silence alert's event filters), read-only; a long line wraps,
 * so nothing scrolls sideways, and a long query scrolls down in its box.
 */
export function ViewQuery({ alert }: { alert: Alert }) {
  const id = useId()
  const [open, setOpen] = useState(false)
  const query = alert.kind === 'silence' ? (alert.where ?? []) : alert.query
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <button
        type="button"
        aria-expanded={open}
        aria-controls={`${id}-query`}
        onClick={() => setOpen(!open)}
        className="-mx-1 flex w-fit items-center gap-1 rounded-md px-1 py-0.5 text-sm text-muted-foreground hover:text-foreground focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none"
      >
        <ChevronDownIcon aria-hidden className={`size-4 transition-transform ${open ? '' : '-rotate-90'}`} />
        View query
      </button>
      {open && (
        <pre id={`${id}-query`} className="max-h-80 max-w-full overflow-y-auto rounded-md bg-muted p-3 font-mono text-xs whitespace-pre-wrap [overflow-wrap:anywhere]">
          {JSON.stringify(query, null, 2)}
        </pre>
      )}
    </div>
  )
}

/**
 * The **Rule** of an alert, read-only: one sentence, its condition in bold
 * (`Alert when visitor conversion from signup to activated is **below
 * 50%** over 7 days.`), or for a broken alert that its definition no
 * longer holds; what its minimum volume does, when it has one; then, for
 * an alert no template made or a broken one, **View query**.
 */
export default function AlertDefinition({ alert }: { alert: Alert }) {
  const parts = ruleSentenceParts(alert)
  const floor = volumeFloorText(alert)
  return (
    <section aria-label="Rule" className="flex w-full min-w-0 flex-col gap-2">
      <p className="text-base [overflow-wrap:anywhere] text-foreground">
        {parts ? (
          <>
            {parts[0]}
            <strong className="font-semibold">{parts[1]}</strong>
            {parts[2]}
          </>
        ) : (
          describeSource(alert)
        )}
      </p>
      {floor && <p className="text-sm text-muted-foreground">{floor}</p>}
      {showsQuery(alert) && <ViewQuery alert={alert} />}
    </section>
  )
}
