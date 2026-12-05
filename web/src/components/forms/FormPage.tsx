import { useEffect, useRef, useState } from 'react'
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArchiveIcon, ArchiveRestoreIcon, ChevronDownIcon, DownloadIcon, InboxIcon, ShieldAlertIcon, ShieldCheckIcon, XIcon } from 'lucide-react'
import { useNavigate, useSearchParams } from 'react-router'
import { toast } from 'sonner'
import ConfirmDialog from '@/components/ConfirmDialog'
import WidgetFrame from '@/components/WidgetFrame'
import LoadError from '@/components/projects/LoadError'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import Table from '@/components/widgets/table'
import { useFormActions } from '@/hooks/use-form-actions'
import { useMarkFormSeen } from '@/hooks/use-mark-seen'
import { useStoredState } from '@/hooks/use-stored-state'
import { ApiError, endpoints, type Form, type Project, type SubmissionsPage, type SubmissionsQuery } from '@/lib/api'
import { downloadBlob } from '@/lib/capture'
import { archiveSpamDescription, archiveSpamTitle, closingDone, formatDay, formStatus, purgeDays as purgeDaysOf, purgeNote as purgeNoteFor, spamPurgeDays as spamPurgeDaysOf, spamPurgeNote, toCSV, type PurgeDays } from '@/lib/forms'
import { writeLastForm } from '@/lib/last-form'
import { FORMS_ID, rangeParams, tabPath } from '@/lib/project-tabs'
import { dashboardsQuery, formsQuery, submissionQuery, submissionsQuery } from '@/lib/queries'
import { liveFilters, parseView, remoteArgs, valueOptions, viewChanged, type Filter, type TableView } from '@/lib/table-view'
import ApproveDialog from './ApproveDialog'
import FormMenu from './FormMenu'
import FormSnippets from './FormSnippets'
import SettingsDialog from './SettingsDialog'
import SubmissionDrawer from './SubmissionDrawer'

/** The stored part of a form's view: the sort alone, read with parseView's rules. */
function parseSort(stored: unknown): Pick<TableView, 'sort'> | null {
  const sort = parseView(stored)?.sort
  return sort ? { sort } : null
}

/**
 * The submissions table's view. Only the sort is kept in this browser, per
 * form, under `twillingate:forms:<project>:<name>` (`…:archived` for the
 * archived table); the filters and the page
 * live in memory only, since a filter value is usually a person's email.
 * A change of filters or sort returns to the first page.
 */
function useFormView(key: string): [TableView, (next: TableView) => void] {
  const [stored, setStored] = useStoredState(key, parseSort)
  const [filters, setFilters] = useState<Filter[]>([])
  const [offset, setOffset] = useState(0)
  const view: TableView = { filters, sort: stored?.sort ?? null, offset }
  const setView = (next: TableView) => {
    const changed = viewChanged(view, next)
    if (JSON.stringify(next.sort) !== JSON.stringify(view.sort)) setStored(next.sort === null ? null : { sort: next.sort })
    setFilters(next.filters)
    setOffset(changed ? 0 : next.offset)
  }
  return [view, setView]
}

/** Which submissions the table shows: the inbox, the archived ones waiting for the purge, or the spam. */
export type Shown = 'active' | 'archived' | 'spam'

/** The view the URL names (`?view=archived` or `?view=spam`); the inbox otherwise. */
export function parseShown(v: string | null): Shown {
  return v === 'archived' || v === 'spam' ? v : 'active'
}

/** How often the page reads the rows, counts and drawer again while a spam check has not answered. */
export const CHECK_POLL_MS = 3_000

const VIEWS: { value: Shown; label: string; count: (f: Form) => number }[] = [
  { value: 'active', label: 'Inbox', count: (f) => f.submissions },
  { value: 'archived', label: 'Archived', count: (f) => f.archived_submissions },
  { value: 'spam', label: 'Spam', count: (f) => f.spam_submissions },
]

/** The empty table's line: per view, and "yet" only for a form nothing ever reached. */
function emptyText(shown: Shown, form: Form): string {
  if (shown === 'archived') return 'No archived submissions.'
  if (shown === 'spam') return 'No submissions in Spam.'
  const never = !form.last_submitted_at && form.submissions + form.archived_submissions + form.spam_submissions === 0
  return never ? 'No submissions yet.' : 'No submissions in the inbox.'
}

interface SubmissionsProps {
  projectId: number
  form: Form
  shown: Shown
  /** Switches the view, from its selector: the new table's selector takes focus. */
  onShown: (shown: Shown) => void
  /** Set when this table replaced another from the selector: its selector takes focus on mount. */
  refocus: { current: boolean }
  /** RETENTION_ARCHIVED_DAYS: null when never purged, undefined while unknown. */
  purgeDays: PurgeDays
  /** RETENTION_SPAM_DAYS, read the same way. */
  spamPurgeDays: PurgeDays
}

/**
 * A form's submissions (D12a): the dashboards' table in remote mode, its
 * rows from list_submissions, a row opening the drawer, with **Export CSV**
 * of what the filters match. A view selector (Inbox, Archived, Spam, each
 * with its count, the choice in the URL) stays on screen throughout.
 * Checking rows swaps Export CSV for the actions on just those: Archive
 * (Restore in the archive) and Mark as spam; in the spam view Not spam
 * first and an Archive that asks, since it discards what the rows held.
 * While a shown row or the open drawer waits for its spam check, the rows,
 * the counts and the drawer are read again together every few seconds.
 * Focus returns to the row a drawer was opened from; after a move, to the
 * next row, or the heading once none is left.
 */
function Submissions({ projectId, form, shown, onShown, refocus, purgeDays, spamPurgeDays }: SubmissionsProps) {
  const name = form.name
  const archived = shown === 'archived'
  const spam = shown === 'spam'
  const [view, setView] = useFormView(`twillingate:forms:${projectId}:${name}${shown === 'active' ? '' : `:${shown}`}`)
  // The table's own view: the archived one keeps `archived`, the spam one says `view`.
  const tableArgs: SubmissionsQuery = archived ? { archived: true } : spam ? { view: 'spam' } : {}
  // The last answer: its columns decide which filters are sent, and its
  // rows stay on screen while a new view loads or is refused.
  const [last, setLast] = useState<SubmissionsPage>()
  // The stored view was refused before any answer named the columns: ask
  // once without it, to learn them.
  const [blind, setBlind] = useState(false)
  const args: SubmissionsQuery = { ...tableArgs, ...remoteArgs(view, last?.columns ?? (blind ? [] : undefined)) }
  const q = useQuery({ ...submissionsQuery(projectId, name, args), placeholderData: keepPreviousData })
  const settled = q.isPlaceholderData ? undefined : q.data
  useEffect(() => {
    if (settled) setLast(settled)
  }, [settled])
  const answer = q.data ?? last
  const refused = q.error instanceof ApiError && q.error.status === 400 ? q.error : undefined
  const sentView = Object.keys(args).some((k) => !(k in tableArgs))
  useEffect(() => {
    if (refused && !last && sentView) setBlind(true)
  }, [refused, last, sentView])
  const viewError = refused && answer ? refused.message : undefined

  const actions = useFormActions()
  const [opened, setOpened] = useState<string>()
  const [downloading, setDownloading] = useState(false)
  // The Archive confirmation, and how many rows it is about (kept while it closes).
  const [confirming, setConfirming] = useState({ open: false, n: 1 })
  const columns = answer?.columns ?? []
  const live = liveFilters(view, columns)
  // The rows checked, by submission id; only those on the page shown count,
  // so a row a filter hides is never archived unseen.
  const [checked, setChecked] = useState<ReadonlySet<string>>(new Set())
  const pageIds = answer?.ids ?? []
  const selected = pageIds.filter((sid) => checked.has(sid))
  const selectedRows = new Set(pageIds.flatMap((sid, i) => (checked.has(sid) ? [i] : [])))
  // The rows whose spam check is still waiting for the AI.
  const checking = new Set(pageIds.flatMap((sid, i) => (answer?.spam?.[sid]?.check === 'pending' ? [i] : [])))

  // While a check waits (a shown row, or the open drawer, which shares the
  // drawer's query), read the rows, the counts and the drawer again
  // together, and once more when one answers, so all three agree.
  const client = useQueryClient()
  const openedQ = useQuery({ ...submissionQuery(projectId, name, opened ?? ''), enabled: opened !== undefined })
  const waiting = [...pageIds.filter((sid) => answer?.spam?.[sid]?.check === 'pending'), ...(openedQ.data?.spam?.check === 'pending' && opened ? [`drawer:${opened}`] : [])]
  const waitingKey = waiting.join(' ')
  const refresh = useRef(() => {})
  // A read the poll started: the table is not dimmed for it, as it is for a new view.
  const polled = useRef(false)
  useEffect(() => {
    if (!q.isFetching) polled.current = false
  }, [q.isFetching])
  refresh.current = () => {
    polled.current = true
    for (const key of [['submissions', projectId, name], ['submission', projectId, name], ['forms', projectId]]) void client.invalidateQueries({ queryKey: key })
  }
  const lastWaiting = useRef<string[]>([])
  useEffect(() => {
    const now = waitingKey ? waitingKey.split(' ') : []
    const answered = lastWaiting.current.some((k) => !now.includes(k))
    lastWaiting.current = now
    if (answered) refresh.current()
    if (now.length === 0) return
    const timer = setInterval(() => refresh.current(), CHECK_POLL_MS)
    return () => clearInterval(timer)
  }, [waitingKey])

  // Focus: the section holds the row openers (data-row-id) and the heading.
  const sectionRef = useRef<HTMLElement>(null)
  const headingRef = useRef<HTMLHeadingElement>(null)
  // Each view is a table of its own (keyed), so the selector is new too: hand focus to it.
  const tabsRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!refocus.current) return
    refocus.current = false
    tabsRef.current?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')?.focus()
  }, [refocus])
  const rowOpener = (sid: string) => sectionRef.current?.querySelector<HTMLElement>(`[data-row-id="${CSS.escape(sid)}"]`) ?? null
  // After a move (the actions resolve once the rows are read again): the
  // ids that left and the index the first of them had. Focus goes to the
  // row now at that place, else the one before, else the heading.
  const [moved, setMoved] = useState<{ ids: string[]; index: number }>()
  useEffect(() => {
    if (!moved) return
    const ids = answer?.ids ?? []
    const left = (sid: string) => !moved.ids.includes(sid)
    const next = ids.slice(moved.index).find(left) ?? ids.slice(0, moved.index).reverse().find(left)
    const target = next !== undefined ? rowOpener(next) : null
    ;(target ?? headingRef.current)?.focus()
    setMoved(undefined)
  }, [moved, answer])
  const movedFrom = (ids: string[]) => ({ ids, index: Math.max(pageIds.findIndex((sid) => ids.includes(sid)), 0) })
  // A move from the drawer waits for the drawer to close, so its focus trap is gone.
  const drawerMoved = useRef<{ ids: string[]; index: number }>(undefined)
  const lastOpened = useRef<string>(undefined)
  if (opened) lastOpened.current = opened

  const fetchDistinct = async (column: string, filters: Filter[]) => {
    const others = liveFilters({ ...view, filters }, columns)
    const res = await endpoints.submissions(projectId, name, {
      ...tableArgs,
      ...(others.length > 0 ? { filters: JSON.stringify(others) } : {}),
      distinct: column,
    })
    return valueOptions(res.rows, res)
  }

  // Each toolbar button acts on the rows checked; the toast says how many.
  const act = async (run: (body: { ids: string[] }) => Promise<number | undefined>) => {
    const sent = selected
    const n = await run({ ids: sent })
    // Only the rows sent: ones checked while it ran stay checked.
    if (n !== undefined) {
      setChecked((now) => new Set([...now].filter((sid) => !sent.includes(sid))))
      setMoved(movedFrom(sent))
    }
  }
  const moveSelected = () =>
    act((body) => (archived ? actions.restoreSubmissions(projectId, body) : actions.archiveSubmissions(projectId, body)))
  const spamSelected = () => act((body) => (spam ? actions.markNotSpam(projectId, body) : actions.markSpam(projectId, body)))
  const clearSelection = () => {
    setChecked(new Set())
    headingRef.current?.focus()
  }

  // The checked rows as the table shows them, in its order.
  const exportSelected = () => {
    if (!answer) return
    const rows = answer.rows.filter((_, i) => selectedRows.has(i))
    downloadBlob(new Blob([toCSV(answer.columns, rows)], { type: 'text/csv' }), `${name}-selected-submissions.csv`)
  }

  const csv = async () => {
    setDownloading(true)
    try {
      const { filters, sort } = remoteArgs({ ...view, offset: 0 }, answer?.columns)
      const blob = await endpoints.exportSubmissions(projectId, name, {
        ...tableArgs,
        ...(filters ? { filters } : {}),
        ...(sort ? { sort } : {}),
      })
      downloadBlob(blob, `${name}-${shown === 'active' ? '' : `${shown}-`}submissions.csv`)
    } catch (err) {
      toast.error(err instanceof Error ? `Couldn't download the CSV: ${err.message}` : "Couldn't download the CSV")
    } finally {
      setDownloading(false)
    }
  }

  // The drawer closing hands focus back to the row it was opened from; a
  // move from the drawer hands it to the next row (the effect above).
  const drawerClosed = (e: Event) => {
    e.preventDefault()
    if (drawerMoved.current) {
      setMoved(drawerMoved.current)
      drawerMoved.current = undefined
      return
    }
    const target = lastOpened.current ? rowOpener(lastOpened.current) : null
    ;(target ?? headingRef.current)?.focus()
  }

  const purgeNote = spam ? spamPurgeNote(spamPurgeDays) : purgeNoteFor(purgeDays)
  // Beside the heading, with filters on: the rows they match, of all of the view's.
  const count = answer && live.length > 0 && answer.total > 0 && (
    <span className="ml-1 text-sm font-normal text-muted-foreground">
      {' '}
      {`${answer.matched.toLocaleString('en-US')} of ${answer.total.toLocaleString('en-US')}`}
    </span>
  )

  return (
    <section ref={sectionRef} aria-label="Submissions" className="flex min-w-0 flex-col gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
          <h3 ref={headingRef} tabIndex={-1} className="text-base font-semibold outline-none">
            Submissions
            {count}
          </h3>
          <Tabs value={shown} onValueChange={(v) => onShown(parseShown(v))}>
            <TabsList ref={tabsRef} aria-label="Submissions shown" className="max-w-full">
              {VIEWS.map((v) => (
                <TabsTrigger key={v.value} value={v.value}>
                  {v.label}{' '}
                  <span className="text-xs text-muted-foreground tabular-nums">{v.count(form).toLocaleString('en-US')}</span>
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
        </div>
        {selected.length > 0 ? (
          <div role="group" aria-label="Selected submissions" className="flex flex-wrap items-center gap-2">
            <span className="text-sm text-muted-foreground">{selected.length.toLocaleString('en-US')} selected</span>
            {spam ? (
              <>
                {/* Not spam is the way back for genuine rows, so it leads; Archive discards what they held, so it asks. */}
                <Button type="button" size="sm" disabled={actions.pending} onClick={() => void spamSelected()}>
                  <ShieldCheckIcon />
                  Not spam
                </Button>
                <Button type="button" variant="outline" size="sm" disabled={actions.pending} onClick={() => setConfirming({ open: true, n: selected.length })}>
                  <ArchiveIcon />
                  Archive
                </Button>
              </>
            ) : (
              <>
                <Button type="button" variant="outline" size="sm" disabled={actions.pending} onClick={() => void moveSelected()}>
                  {archived ? <ArchiveRestoreIcon /> : <ArchiveIcon />}
                  {archived ? 'Restore' : 'Archive'}
                </Button>
                <Button type="button" variant="outline" size="sm" disabled={actions.pending} onClick={() => void spamSelected()}>
                  <ShieldAlertIcon />
                  Mark as spam
                </Button>
              </>
            )}
            <Button type="button" variant="outline" size="sm" onClick={exportSelected}>
              <DownloadIcon />
              Export
            </Button>
            <Button type="button" variant="ghost" size="sm" aria-label="Clear selection" onClick={clearSelection}>
              <XIcon />
              <span className="max-sm:sr-only">Clear</span>
            </Button>
          </div>
        ) : (
          <Button type="button" variant="outline" size="sm" disabled={downloading || !answer} onClick={() => void csv()}>
            <DownloadIcon />
            Export CSV
          </Button>
        )}
      </div>
      {shown !== 'active' && <p className="text-xs text-muted-foreground">{purgeNote}</p>}
      {!answer ? (
        q.error ? (
          <LoadError what="the submissions" error={q.error} onRetry={() => void q.refetch()} />
        ) : (
          <Skeleton aria-hidden className="h-40 w-full" />
        )
      ) : answer.total === 0 ? (
        <div className="flex flex-col items-center gap-1.5 rounded-lg border p-6 text-center text-muted-foreground [&>svg]:size-5">
          {archived ? <ArchiveIcon /> : spam ? <ShieldAlertIcon /> : <InboxIcon />}
          <p className="text-sm">{emptyText(shown, form)}</p>
        </div>
      ) : (
        <div className="flex max-h-[75vh] min-h-0 flex-col">
          <WidgetFrame>
            <Table
              data={{ columns: answer.columns, rows: answer.rows, truncated: false }}
              props={{ mode: 'remote' }}
              view={view}
              onView={setView}
              fetchDistinct={fetchDistinct}
              page={{ offset: answer.offset, limit: answer.limit, matched: answer.matched, total: answer.total }}
              viewError={viewError}
              reloading={q.isPlaceholderData || (q.isFetching && q.data !== undefined && !polled.current)}
              onRow={(i) => setOpened(answer.ids[i])}
              selection={{ selected: selectedRows, onChange: (rows) => setChecked(new Set([...rows].map((i) => answer.ids[i]))) }}
              checking={checking}
              rowIds={answer.ids}
            />
          </WidgetFrame>
        </div>
      )}
      <SubmissionDrawer
        projectId={projectId}
        form={name}
        id={opened}
        purgeDays={purgeDays}
        spamPurgeDays={spamPurgeDays}
        onClose={() => setOpened(undefined)}
        onMoved={(sid) => (drawerMoved.current = movedFrom([sid]))}
        onCloseAutoFocus={drawerClosed}
      />
      <ConfirmDialog
        open={confirming.open}
        onOpenChange={(open) => setConfirming((c) => ({ ...c, open }))}
        title={archiveSpamTitle(confirming.n)}
        description={archiveSpamDescription(confirming.n)}
        action="Archive"
        onAction={() => void moveSelected()}
      />
    </section>
  )
}

/**
 * How a page sends to the form: open until its first submission, folded
 * from then on, even once every submission is purged.
 */
function Setup({ projectId, form, actionBase }: { projectId: number; form: Form; actionBase: string }) {
  const fresh = !form.last_submitted_at
  return (
    <Collapsible defaultOpen={fresh} asChild>
      <section aria-label="Setup" className="group/setup flex min-w-0 flex-col rounded-lg border">
        <CollapsibleTrigger asChild>
          <button type="button" className="flex items-center justify-between gap-2 rounded-lg p-3 text-left text-base font-semibold">
            Setup
            <ChevronDownIcon aria-hidden className="size-4 text-muted-foreground transition-transform group-data-[state=open]/setup:rotate-180" />
          </button>
        </CollapsibleTrigger>
        <CollapsibleContent className="px-3 pb-3">
          <FormSnippets projectId={projectId} actionBase={actionBase} name={form.name} fields={form.expected_fields ?? form.fields} />
        </CollapsibleContent>
      </section>
    </Collapsible>
  )
}

/**
 * `/projects/:id/forms/:name` (D12), a tab of the Forms page: the name,
 * status and menu (whose **Settings…** opens the settings dialog), a
 * draft's banner with **Approve**, the submissions table, then Setup.
 * Opening a form remembers it as the project's last (`/forms` lands there).
 */
export default function FormPage({ project, name }: { project: Project; name: string }) {
  const id = project.project_id
  const q = useQuery(formsQuery(id))
  // The view is in the URL (`?view=spam`), so a refresh keeps it; the range and the rest stay.
  const [url, setParams] = useSearchParams()
  const back = tabPath(id, FORMS_ID, rangeParams(url).toString())
  const actions = useFormActions()
  const [approving, setApproving] = useState(false)
  const [setting, setSetting] = useState(false)
  const navigate = useNavigate()
  // An archived form leaves its tab: `/forms` lands on another, or says there are none.
  const archive = async () => {
    if (await actions.archive(id, name)) void navigate(back)
  }
  const shown = parseShown(url.get('view'))
  const refocus = useRef(false)
  const setShown = (next: Shown) => {
    refocus.current = true
    setParams((now) => {
      const p = new URLSearchParams(now)
      if (next === 'active') p.delete('view')
      else p.set('view', next)
      return p
    })
  }
  const dash = useQuery(dashboardsQuery).data
  const purgeDays = purgeDaysOf(dash)
  const spamPurgeDays = spamPurgeDaysOf(dash)
  const form = q.data?.forms.find((f) => f.name === name)
  const found = form !== undefined
  useEffect(() => {
    if (found) writeLastForm(id, name)
  }, [found, id, name])

  // Opening a form's inbox reads it: up to the last submission the list
  // showed, so one that arrives meanwhile stays new. Once per value, not per
  // refetch. Opening the Spam or Archived view marks nothing.
  const markSeen = useMarkFormSeen()
  const inbox = shown === 'active'
  const until = form?.last_submitted_at
  const unseen = form !== undefined && form.new_submissions > 0
  useEffect(() => {
    if (inbox && until && unseen) markSeen(id, name, until)
  }, [id, name, inbox, until, unseen, markSeen])

  return (
    <div className="flex min-w-0 flex-col gap-4">
      {q.error && !q.data ? (
        <LoadError what="the form" error={q.error} onRetry={() => void q.refetch()} />
      ) : !q.data ? (
        <Skeleton aria-hidden className="h-24 w-full" />
      ) : !form ? (
        <p className="text-sm break-words text-muted-foreground">No form {name} among this project's active forms; an archived one is on the Archive page.</p>
      ) : (
        <>
          <header className="flex min-w-0 flex-wrap items-center gap-2">
            <h2 className="font-mono text-lg font-semibold break-all">{form.name}</h2>
            <Badge variant={form.status === 'draft' ? 'outline' : 'secondary'}>{formStatus(form)}</Badge>
            <div className="ml-auto">
              <FormMenu
                form={form}
                pending={actions.pending}
                onSettings={() => setSetting(true)}
                onApprove={() => setApproving(true)}
                onClosing={(closes_at) => actions.update(id, name, { closes_at }, closingDone(name, closes_at))}
                onArchive={() => void archive()}
              />
            </div>
          </header>
          {form.status === 'draft' && (
            <div role="status" className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-dashed p-3">
              <p className="text-sm">
                Draft: accepting until {formatDay(new Date(form.draft_until ?? form.created_at))}, then archived
              </p>
              <Button type="button" size="sm" disabled={actions.pending} onClick={() => setApproving(true)}>
                Approve
              </Button>
            </div>
          )}
          {/* Keyed by what it shows: each table keeps its own view and last answer. */}
          <Submissions key={shown} projectId={id} form={form} shown={shown} onShown={setShown} refocus={refocus} purgeDays={purgeDays} spamPurgeDays={spamPurgeDays} />
          <Setup projectId={id} form={form} actionBase={q.data.action_base} />
          <SettingsDialog
            open={setting}
            onOpenChange={setSetting}
            form={form}
            pending={actions.pending}
            onSave={(body) => actions.update(id, name, body)}
          />
          <ApproveDialog
            open={approving}
            onOpenChange={setApproving}
            name={name}
            fields={form.fields}
            pending={actions.pending}
            onApprove={(fields) => actions.approve(id, name, fields)}
          />
        </>
      )}
    </div>
  )
}
