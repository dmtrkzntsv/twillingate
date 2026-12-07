// The views (Inbox, Archived, Spam) and their URL, the toolbar per view,
// the confirmation before archiving spam, the pending rows' mark and the
// polling while a check waits, and where focus goes. The table is a stub,
// as in FormPage.view.test.tsx: these tests read what the page sends and
// shows around it.
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, useLocation } from 'react-router'
import { toast } from 'sonner'
import { endpoints, type DashboardsResponse, type Project } from '@/lib/api'
import { contactPage, form, submission } from '@/test/forms'
import { renderWithProviders } from '@/test/render'
import FormPage, { CHECK_POLL_MS } from './FormPage'

vi.mock('@/components/widgets/table', () => ({
  default: ({
    selection,
    checking,
    rowIds,
    onRow,
    reloading,
  }: {
    selection?: { onChange: (next: Set<number>) => void }
    checking?: ReadonlySet<number>
    rowIds?: readonly string[]
    onRow?: (i: number) => void
    reloading?: boolean
  }) => (
    <div role="table" aria-label="Stub table">
      {reloading && <span>Reloading</span>}
      <button type="button" onClick={() => selection?.onChange(new Set([0]))}>
        Check the first row
      </button>
      <button type="button" onClick={() => selection?.onChange(new Set([0, 1]))}>
        Check both rows
      </button>
      {rowIds?.map((sid, i) => (
        <button key={sid} type="button" data-row-id={sid} onClick={() => onRow?.(i)}>
          Open {sid}
        </button>
      ))}
      {[...(checking ?? [])].map((i) => (
        <span key={i}>Checking… row {i}</span>
      ))}
    </div>
  ),
}))

const project: Project = { project_id: 4, name: 'shop', allowed_origins: ['https://shop.example'] }

beforeEach(() => {
  vi.restoreAllMocks()
  localStorage.clear()
  vi.spyOn(endpoints, 'forms').mockResolvedValue({
    action_base: '',
    forms: [form('contact', { submissions: 2, archived_submissions: 1, spam_submissions: 3, last_submitted_at: '2026-10-05T10:00:00Z' })],
  })
  vi.spyOn(endpoints, 'dashboards').mockResolvedValue({
    dashboards: [],
    purge_after_days: 30,
    spam_purge_after_days: 14,
  } as unknown as DashboardsResponse)
  vi.spyOn(endpoints, 'submissions').mockResolvedValue(contactPage)
  vi.spyOn(endpoints, 'submission').mockResolvedValue(submission('s2'))
})

afterEach(() => {
  vi.useRealTimers()
})

let location = ''
function Where() {
  const l = useLocation()
  location = l.pathname + l.search
  return null
}

function renderPage(path = '/projects/4/forms/contact') {
  return renderWithProviders(
    <MemoryRouter initialEntries={[path]}>
      <FormPage project={project} name="contact" />
      <Where />
    </MemoryRouter>
  )
}

const group = () => screen.getByRole('group', { name: 'Selected submissions' })
const buttons = () => within(group()).getAllByRole('button').map((b) => b.textContent?.trim())

describe('FormPage views', () => {
  it('has Inbox, Archived and Spam with their counts, the choice in the URL', async () => {
    const user = userEvent.setup()
    renderPage('/projects/4/forms/contact?range=7d')
    const tabs = await screen.findByRole('tablist', { name: 'Submissions shown' })
    expect(within(tabs).getAllByRole('tab').map((t) => t.textContent)).toEqual(['Inbox 2', 'Archived 1', 'Spam 3'])
    expect(within(tabs).getByRole('tab', { name: /^Inbox/ })).toHaveAttribute('aria-selected', 'true')
    await user.click(within(tabs).getByRole('tab', { name: /^Spam/ }))
    await screen.findByRole('tab', { name: /^Spam/, selected: true })
    await waitFor(() => expect(endpoints.submissions).toHaveBeenLastCalledWith(4, 'contact', { view: 'spam' }))
    await waitFor(() => expect(location).toBe('/projects/4/forms/contact?range=7d&view=spam'))
    expect(screen.getByText(/Spam is deleted for good 14 days after being marked/)).toBeInTheDocument()
    // The new view's selector takes focus back from the one it replaced.
    expect(screen.getByRole('tab', { name: /^Spam/ })).toHaveFocus()
    await user.click(screen.getByRole('tab', { name: /^Inbox/ }))
    await waitFor(() => expect(location).toBe('/projects/4/forms/contact?range=7d'))
  })

  it('opens on the view the URL names, so a refresh keeps it', async () => {
    renderPage('/projects/4/forms/contact?view=spam')
    expect(await screen.findByRole('tab', { name: /^Spam/, selected: true })).toBeInTheDocument()
    await waitFor(() => expect(endpoints.submissions).toHaveBeenLastCalledWith(4, 'contact', { view: 'spam' }))
  })

  it('keeps the views on screen while rows are checked', async () => {
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByRole('button', { name: 'Check the first row' }))
    expect(group()).toBeInTheDocument()
    expect(screen.getByRole('tablist', { name: 'Submissions shown' })).toBeInTheDocument()
  })

  it('says each empty view by name', async () => {
    vi.mocked(endpoints.submissions).mockResolvedValue({ ...contactPage, rows: [], ids: [], matched: 0, total: 0 })
    renderPage('/projects/4/forms/contact?view=spam')
    expect(await screen.findByText('No submissions in Spam.')).toBeInTheDocument()
  })
})

describe('FormPage spam actions', () => {
  it('has Archive and Mark as spam on a selection in the inbox, and marks the rows', async () => {
    const user = userEvent.setup()
    const mark = vi.spyOn(endpoints, 'markSpam').mockResolvedValue({ marked: 1 })
    renderPage()
    await user.click(await screen.findByRole('button', { name: 'Check the first row' }))
    expect(buttons()).toEqual(['Archive', 'Mark as spam', 'Export', 'Clear'])
    await user.click(within(group()).getByRole('button', { name: 'Mark as spam' }))
    await waitFor(() => expect(mark).toHaveBeenCalledWith(4, { ids: ['s1'] }))
    await waitFor(() => expect(screen.queryByRole('group', { name: 'Selected submissions' })).toBeNull())
  })

  it('has Restore and Mark as spam in the archived view', async () => {
    const user = userEvent.setup()
    renderPage('/projects/4/forms/contact?view=archived')
    await user.click(await screen.findByRole('button', { name: 'Check the first row' }))
    expect(buttons()).toEqual(['Restore', 'Mark as spam', 'Export', 'Clear'])
  })

  it('leads with Not spam in the spam view, and says where the rows went', async () => {
    const user = userEvent.setup()
    const success = vi.spyOn(toast, 'success')
    const back = vi.spyOn(endpoints, 'markNotSpam').mockResolvedValue({ unmarked: 1 })
    renderPage('/projects/4/forms/contact?view=spam')
    await user.click(await screen.findByRole('button', { name: 'Check the first row' }))
    expect(buttons()).toEqual(['Not spam', 'Archive', 'Export', 'Clear'])
    expect(within(group()).getByRole('button', { name: 'Not spam' })).toHaveAttribute('data-variant', 'default')
    await user.click(within(group()).getByRole('button', { name: 'Not spam' }))
    await waitFor(() => expect(back).toHaveBeenCalledWith(4, { ids: ['s1'] }))
    expect(success).toHaveBeenCalledWith('Moved to the form inbox.')
  })

  it('asks before archiving spam, naming what is discarded', async () => {
    const user = userEvent.setup()
    const archive = vi.spyOn(endpoints, 'archiveSubmissions').mockResolvedValue({ archived: 2 })
    renderPage('/projects/4/forms/contact?view=spam')
    await user.click(await screen.findByRole('button', { name: 'Check both rows' }))
    await user.click(within(group()).getByRole('button', { name: 'Archive' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Archive these 2 submissions?' })
    expect(dialog).toHaveTextContent('Any pending notifications and conversion events will be discarded.')
    expect(archive).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Archive' }))
    await waitFor(() => expect(archive).toHaveBeenCalledWith(4, { ids: ['s1', 's2'] }))
  })

  it('exports the spam view as its own CSV', async () => {
    const user = userEvent.setup()
    const exp = vi.spyOn(endpoints, 'exportSubmissions').mockResolvedValue(new Blob(['x']))
    renderPage('/projects/4/forms/contact?view=spam')
    await user.click(await screen.findByRole('button', { name: 'Export CSV' }))
    await waitFor(() => expect(exp).toHaveBeenCalledWith(4, 'contact', { view: 'spam' }))
  })
})

describe('FormPage checks', () => {
  it('marks the rows still being checked', async () => {
    vi.mocked(endpoints.submissions).mockResolvedValue({ ...contactPage, spam: { s2: { score: null, check: 'pending' } } })
    renderPage()
    expect(await screen.findByText('Checking… row 1')).toBeInTheDocument()
    expect(screen.queryByText('Checking… row 0')).toBeNull()
  })

  it('reads the rows and counts again while a check waits, and stops once it answered', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    vi.mocked(endpoints.submissions).mockResolvedValue({ ...contactPage, spam: { s2: { score: null, check: 'pending' } } })
    renderPage()
    expect(await screen.findByText('Checking… row 1')).toBeInTheDocument()
    const rows = vi.mocked(endpoints.submissions).mock.calls.length
    const counts = vi.mocked(endpoints.forms).mock.calls.length
    // The worker answers: the row moves to Spam.
    vi.mocked(endpoints.submissions).mockResolvedValue({ ...contactPage, rows: [contactPage.rows[0]], ids: ['s1'], matched: 1, total: 1 })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(CHECK_POLL_MS)
    })
    await waitFor(() => expect(screen.queryByText('Checking… row 1')).toBeNull())
    expect(vi.mocked(endpoints.submissions).mock.calls.length).toBeGreaterThan(rows)
    expect(vi.mocked(endpoints.forms).mock.calls.length).toBeGreaterThan(counts)
    // Nothing waits any more: no further reads.
    const settled = vi.mocked(endpoints.submissions).mock.calls.length
    await act(async () => {
      await vi.advanceTimersByTimeAsync(CHECK_POLL_MS * 3)
    })
    expect(vi.mocked(endpoints.submissions).mock.calls.length).toBe(settled)
  })

  it('does not dim the table for the reads the poll makes', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    vi.mocked(endpoints.submissions).mockResolvedValue({ ...contactPage, spam: { s2: { score: null, check: 'pending' } } })
    renderPage()
    expect(await screen.findByText('Checking… row 1')).toBeInTheDocument()
    let answer: (p: typeof contactPage) => void = () => {}
    vi.mocked(endpoints.submissions).mockImplementation(() => new Promise((r) => (answer = r)))
    const before = vi.mocked(endpoints.submissions).mock.calls.length
    await act(async () => {
      await vi.advanceTimersByTimeAsync(CHECK_POLL_MS)
    })
    await waitFor(() => expect(vi.mocked(endpoints.submissions).mock.calls.length).toBeGreaterThan(before))
    expect(screen.queryByText('Reloading')).toBeNull()
    await act(async () => answer({ ...contactPage, spam: { s2: { score: null, check: 'pending' } } }))
  })

  it('reads the open drawer again while its check waits', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime })
    vi.mocked(endpoints.submission).mockResolvedValue({ ...submission('s2'), spam: { score: null, check: 'pending' } })
    renderPage()
    await user.click(await screen.findByRole('button', { name: 'Open s2' }))
    const drawer = await screen.findByRole('dialog')
    expect(await within(drawer).findByText('Checking…')).toBeInTheDocument()
    vi.mocked(endpoints.submission).mockResolvedValue({ ...submission('s2'), spam: { score: 0.1, check: 'done' } })
    await act(async () => {
      await vi.advanceTimersByTimeAsync(CHECK_POLL_MS)
    })
    await waitFor(() => expect(within(drawer).queryByText('Checking…')).toBeNull())
  })
})

describe('FormPage focus', () => {
  it('returns focus to the row the drawer was opened from', async () => {
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByRole('button', { name: 'Open s2' }))
    await screen.findByRole('dialog')
    await user.keyboard('{Escape}')
    await waitFor(() => expect(screen.getByRole('button', { name: 'Open s2' })).toHaveFocus())
  })

  it('moves focus to the next row after a move from the drawer', async () => {
    const user = userEvent.setup()
    vi.spyOn(endpoints, 'archiveSubmissions').mockResolvedValue({ archived: 1 })
    vi.mocked(endpoints.submission).mockResolvedValue(submission('s1'))
    renderPage()
    await user.click(await screen.findByRole('button', { name: 'Open s1' }))
    const drawer = await screen.findByRole('dialog')
    vi.mocked(endpoints.submissions).mockResolvedValue({ ...contactPage, rows: [contactPage.rows[1]], ids: ['s2'], matched: 1, total: 1 })
    await user.click(await within(drawer).findByRole('button', { name: 'Archive' }))
    await waitFor(() => expect(screen.getByRole('button', { name: 'Open s2' })).toHaveFocus())
  })

  it('moves focus to the heading when a move empties the view', async () => {
    const user = userEvent.setup()
    vi.spyOn(endpoints, 'markSpam').mockResolvedValue({ marked: 2 })
    renderPage()
    await user.click(await screen.findByRole('button', { name: 'Check both rows' }))
    vi.mocked(endpoints.submissions).mockResolvedValue({ ...contactPage, rows: [], ids: [], matched: 0, total: 0 })
    await user.click(within(group()).getByRole('button', { name: 'Mark as spam' }))
    await waitFor(() => expect(screen.getByRole('heading', { name: /^Submissions/ })).toHaveFocus())
  })
})
