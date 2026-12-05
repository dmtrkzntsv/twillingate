// The spam view, its toolbar per view and the pending rows' mark. The table
// is a stub, as in FormPage.view.test.tsx: these tests read what the page
// sends and shows around it.
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { endpoints, type DashboardsResponse, type Project } from '@/lib/api'
import { contactPage, form, submission } from '@/test/forms'
import { renderWithProviders } from '@/test/render'
import FormPage from './FormPage'

vi.mock('@/components/widgets/table', () => ({
  default: ({ selection, checking }: { selection?: { onChange: (next: Set<number>) => void }; checking?: ReadonlySet<number> }) => (
    <div role="table" aria-label="Stub table">
      <button type="button" onClick={() => selection?.onChange(new Set([0]))}>
        Check the first row
      </button>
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
    forms: [form('contact', { submissions: 2, archived_submissions: 1, spam_submissions: 3 })],
  })
  vi.spyOn(endpoints, 'dashboards').mockResolvedValue({
    dashboards: [],
    purge_after_days: 30,
    spam_purge_after_days: 14,
  } as unknown as DashboardsResponse)
  vi.spyOn(endpoints, 'submissions').mockResolvedValue(contactPage)
  vi.spyOn(endpoints, 'submission').mockResolvedValue(submission('s2'))
})

function renderPage() {
  return renderWithProviders(
    <MemoryRouter initialEntries={['/projects/4/forms/contact']}>
      <FormPage project={project} name="contact" />
    </MemoryRouter>
  )
}

const toolbar = () => screen.getByRole('toolbar', { name: 'Selected submissions' })
const buttons = () => within(toolbar()).getAllByRole('button').map((b) => b.textContent?.trim())

describe('FormPage spam', () => {
  it('opens the spam view from the N spam link, with a way back and the purge note', async () => {
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByRole('button', { name: '3 spam' }))
    expect(await screen.findByRole('heading', { name: /^Spam/ })).toBeInTheDocument()
    await waitFor(() => expect(endpoints.submissions).toHaveBeenLastCalledWith(4, 'contact', { view: 'spam' }))
    expect(screen.getByText(/Spam is deleted for good 14 days after being marked/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: '3 spam' })).toBeNull()
    await user.click(screen.getByRole('button', { name: 'Submissions' }))
    expect(await screen.findByRole('heading', { name: /^Submissions/ })).toBeInTheDocument()
  })

  it('has Archive and Mark as spam on a selection in the inbox, and marks the rows', async () => {
    const user = userEvent.setup()
    const mark = vi.spyOn(endpoints, 'markSpam').mockResolvedValue({ marked: 1 })
    renderPage()
    await user.click(await screen.findByRole('button', { name: 'Check the first row' }))
    expect(buttons()).toEqual(['Archive', 'Mark as spam', 'Export', 'Clear'])
    await user.click(within(toolbar()).getByRole('button', { name: 'Mark as spam' }))
    await waitFor(() => expect(mark).toHaveBeenCalledWith(4, { ids: ['s1'] }))
    await waitFor(() => expect(screen.queryByRole('toolbar', { name: 'Selected submissions' })).toBeNull())
  })

  it('has Restore and Mark as spam in the archived view', async () => {
    const user = userEvent.setup()
    renderPage()
    await user.click(await screen.findByRole('button', { name: '1 archived' }))
    await user.click(await screen.findByRole('button', { name: 'Check the first row' }))
    expect(buttons()).toEqual(['Restore', 'Mark as spam', 'Export', 'Clear'])
  })

  it('has Not spam and Archive in the spam view, and brings the rows back', async () => {
    const user = userEvent.setup()
    const back = vi.spyOn(endpoints, 'markNotSpam').mockResolvedValue({ unmarked: 1 })
    renderPage()
    await user.click(await screen.findByRole('button', { name: '3 spam' }))
    await user.click(await screen.findByRole('button', { name: 'Check the first row' }))
    expect(buttons()).toEqual(['Not spam', 'Archive', 'Export', 'Clear'])
    await user.click(within(toolbar()).getByRole('button', { name: 'Not spam' }))
    await waitFor(() => expect(back).toHaveBeenCalledWith(4, { ids: ['s1'] }))
  })

  it('exports the spam view as its own CSV', async () => {
    const user = userEvent.setup()
    const exp = vi.spyOn(endpoints, 'exportSubmissions').mockResolvedValue(new Blob(['x']))
    renderPage()
    await user.click(await screen.findByRole('button', { name: '3 spam' }))
    await user.click(await screen.findByRole('button', { name: 'Export CSV' }))
    await waitFor(() => expect(exp).toHaveBeenCalledWith(4, 'contact', { view: 'spam' }))
  })

  it('marks the rows still being checked', async () => {
    vi.mocked(endpoints.submissions).mockResolvedValue({ ...contactPage, spam: { s2: { score: null, check: 'pending' } } })
    renderPage()
    expect(await screen.findByText('Checking… row 1')).toBeInTheDocument()
    expect(screen.queryByText('Checking… row 0')).toBeNull()
  })
})
