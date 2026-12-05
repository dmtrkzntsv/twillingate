import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ArchiveIcon, ArchiveRestoreIcon, ShieldAlertIcon, ShieldCheckIcon } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from '@/components/ui/sheet'
import { Skeleton } from '@/components/ui/skeleton'
import LoadError from '@/components/projects/LoadError'
import { useFormActions } from '@/hooks/use-form-actions'
import type { SpamState, Submission } from '@/lib/api'
import { purgeDate } from '@/lib/arrange'
import { formatDayTime, formatSource } from '@/lib/forms'
import { submissionQuery } from '@/lib/queries'
import { formatPurgeDate } from '@/lib/time'

interface Props {
  projectId: number
  form: string
  /** The submission shown; undefined keeps the drawer closed. */
  id: string | undefined
  /** RETENTION_ARCHIVED_DAYS: null when never purged, undefined while unknown (no date shown either way). */
  purgeDays?: number | null
  /** RETENTION_SPAM_DAYS, read the same way. */
  spamPurgeDays?: number | null
  onClose: () => void
}

/** A name and its value, each wrapping anywhere: a long email or URL never widens the drawer. */
function Pairs({ rows, mono = false }: { rows: [string, ReactNode][]; mono?: boolean }) {
  return (
    <dl className="grid grid-cols-[minmax(0,2fr)_minmax(0,3fr)] gap-x-3 gap-y-1.5 text-sm">
      {rows.map(([k, v]) => (
        <div key={k} className="contents">
          <dt className={`break-all text-muted-foreground ${mono ? 'font-mono text-xs' : 'text-sm'}`}>{k}</dt>
          <dd className="break-words whitespace-pre-wrap [overflow-wrap:anywhere]">{v === '' ? <span className="text-muted-foreground">—</span> : v}</dd>
        </div>
      ))}
    </dl>
  )
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section aria-label={title} className="flex flex-col gap-2">
      <h3 className="text-sm font-medium">{title}</h3>
      {children}
    </section>
  )
}

/** When an archived submission was archived, and when the daily pass deletes it. */
function archivedLine(archivedAt: string, purgeDays?: number | null): ReactNode {
  const at = new Date(archivedAt)
  const date = purgeDate(archivedAt, purgeDays ?? undefined)
  const purge = date ? `; deleted for good on ${formatPurgeDate(date)} unless restored` : ''
  return (
    <>
      <time dateTime={archivedAt} title={archivedAt}>
        {formatDayTime(at)}
      </time>
      {purge}
    </>
  )
}

/** Who marked it as spam, the AI's confidence, and when the daily pass deletes it; or that its check has not answered. */
function spamLine(spam: SpamState, spamPurgeDays?: number | null): string | undefined {
  if (spam.check === 'pending') return 'Checking…'
  if (!spam.at) return undefined
  const by = spam.by === 'ai' ? `AI${spam.score === null ? '' : ` (${Math.round(spam.score * 100)}%)`}` : 'you'
  const date = purgeDate(spam.at, spamPurgeDays ?? undefined)
  return `Marked as spam by ${by}${date ? ` · deleted on ${formatPurgeDate(date)}` : ''}`
}

function Details({ s, purgeDays, spamPurgeDays }: { s: Submission; purgeDays?: number | null; spamPurgeDays?: number | null }) {
  const fields = Object.entries(s.fields).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
  const arrival: [string, ReactNode][] = [
    ['Received', <time dateTime={s.received_at} title={s.received_at}>{formatDayTime(new Date(s.received_at))}</time>],
    ['Source', formatSource(s.attribution)],
  ]
  if (s.archived_at) arrival.push(['Archived', archivedLine(s.archived_at, purgeDays)])
  const spam = s.spam && spamLine(s.spam, spamPurgeDays)
  if (spam) arrival.push(['Spam', spam])
  return (
    <>
      <Section title="Fields">
        {fields.length === 0 ? <p className="text-sm text-muted-foreground">No fields kept.</p> : <Pairs rows={fields} mono />}
      </Section>
      <Section title="Arrival">
        <Pairs rows={arrival} />
      </Section>
    </>
  )
}

/**
 * One submission (D12a): every stored field, the ones the form no longer
 * expects too, then when it arrived, where its visit came from and, once
 * archived, when; with **Archive** (reversible, so no confirm), or
 * **Restore** on an archived one. Either closes the drawer, since the row
 * leaves the table it was opened from.
 */
export default function SubmissionDrawer({ projectId, form, id, purgeDays, spamPurgeDays, onClose }: Props) {
  const q = useQuery({ ...submissionQuery(projectId, form, id ?? ''), enabled: id !== undefined })
  const actions = useFormActions()
  const spam = q.data?.spam?.at !== undefined
  // A spam row keeps its archived time but sits in the spam view: Archive, not Restore.
  const archived = q.data?.archived_at !== undefined && !spam


  // Each button acts on this submission alone, then closes: the row leaves the table it was opened from.
  const act = async (run: (body: { ids: string[] }) => Promise<number | undefined>) => {
    if (!id) return
    if ((await run({ ids: [id] })) !== undefined) onClose()
  }
  const toggle = () => act((body) => (archived ? actions.restoreSubmissions(projectId, body) : actions.archiveSubmissions(projectId, body)))
  const toggleSpam = () => act((body) => (spam ? actions.markNotSpam(projectId, body) : actions.markSpam(projectId, body)))

  return (
    <Sheet open={id !== undefined} onOpenChange={(o) => !o && onClose()}>
      <SheetContent className="w-full gap-0 overflow-y-auto sm:max-w-md">
        <SheetHeader>
          <SheetTitle>Submission</SheetTitle>
          <SheetDescription className="break-all">
            {form} · {id}
          </SheetDescription>
        </SheetHeader>
        <div className="flex flex-col gap-5 px-4 pb-4">
          {q.data ? (
            <Details s={q.data} purgeDays={purgeDays} spamPurgeDays={spamPurgeDays} />
          ) : q.error ? (
            <LoadError what="the submission" error={q.error} onRetry={() => void q.refetch()} />
          ) : (
            <Skeleton aria-hidden className="h-40 w-full" />
          )}
        </div>
        <SheetFooter className="mt-auto">
          {/* Archive is red, as the app's other destructive actions are; Restore stays outlined. */}
          {spam && (
            <Button type="button" variant="outline" disabled={actions.pending || !q.data} onClick={() => void toggleSpam()}>
              <ShieldCheckIcon />
              Not spam
            </Button>
          )}
          <Button type="button" variant={archived ? 'outline' : 'destructive'} disabled={actions.pending || !q.data} onClick={() => void toggle()}>
            {archived ? <ArchiveRestoreIcon /> : <ArchiveIcon />}
            {archived ? 'Restore' : 'Archive'}
          </Button>
          {!spam && (
            <Button type="button" variant="outline" disabled={actions.pending || !q.data} onClick={() => void toggleSpam()}>
              <ShieldAlertIcon />
              Mark as spam
            </Button>
          )}
        </SheetFooter>
      </SheetContent>
    </Sheet>
  )
}
