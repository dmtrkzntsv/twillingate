import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { endpoints } from '@/lib/api'
import { submission } from '@/test/forms'
import { renderWithProviders } from '@/test/render'
import SubmissionDrawer from './SubmissionDrawer'

beforeEach(() => vi.restoreAllMocks())

describe('SubmissionDrawer', () => {
  it('shows every stored field, then when it arrived and where from', async () => {
    const get = vi.spyOn(endpoints, 'submission').mockResolvedValue(submission('s2'))
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" onClose={() => {}} />)
    const drawer = await screen.findByRole('dialog', { name: 'Submission' })
    expect(get).toHaveBeenCalledWith(4, 'contact', 's2')
    const fields = await within(drawer).findByRole('region', { name: 'Fields' })
    // phone is stored though no longer expected: the drawer shows it too.
    for (const v of ['bob@example.com', 'Hi there', '555-0100']) expect(within(fields).getByText(v)).toBeInTheDocument()
    const arrival = within(drawer).getByRole('region', { name: 'Arrival' })
    expect(within(arrival).getByText('news / email / fall · google.com')).toBeInTheDocument()
    expect(arrival.querySelector('time[datetime="2026-10-04T09:00:00Z"]')).not.toBeNull()
  })

  it('shows the parts of the source it has, a dash with none', async () => {
    vi.spyOn(endpoints, 'submission').mockResolvedValue(submission('s2', { attribution: { utm_source: 'news' } }))
    const { unmount } = renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" onClose={() => {}} />)
    expect(await screen.findByText('news')).toBeInTheDocument()
    unmount()
    vi.spyOn(endpoints, 'submission').mockResolvedValue(
      submission('s3', { attribution: {} }),
    )
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s3" onClose={() => {}} />)
    const arrival = await screen.findByRole('region', { name: 'Arrival' })
    expect(within(arrival).getByText('—')).toBeInTheDocument()
  })

  it('archives the submission at once, then closes', async () => {
    const user = userEvent.setup()
    vi.spyOn(endpoints, 'submission').mockResolvedValue(submission('s2'))
    const archive = vi.spyOn(endpoints, 'archiveSubmissions').mockResolvedValue({ archived: 1 })
    const onClose = vi.fn()
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" onClose={onClose} />)
    const drawer = await screen.findByRole('dialog', { name: 'Submission' })
    await within(drawer).findByText('bob@example.com')
    expect(within(drawer).queryByRole('button', { name: 'Restore' })).toBeNull()
    // Red, as the app's other destructive actions are.
    expect(within(drawer).getByRole('button', { name: 'Archive' })).toHaveAttribute('data-variant', 'destructive')
    await user.click(within(drawer).getByRole('button', { name: 'Archive' }))
    await waitFor(() => expect(archive).toHaveBeenCalledWith(4, { ids: ['s2'] }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
  })

  it('shows when an archived submission is purged, and restores it', async () => {
    const user = userEvent.setup()
    vi.spyOn(endpoints, 'submission').mockResolvedValue(submission('s2', { archived_at: '2026-10-05T12:00:00Z' }))
    const restore = vi.spyOn(endpoints, 'restoreSubmissions').mockResolvedValue({ restored: 1 })
    const onClose = vi.fn()
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" purgeDays={30} onClose={onClose} />)
    const arrival = await screen.findByRole('region', { name: 'Arrival' })
    expect(within(arrival).getByText(/deleted for good on 4 Nov unless restored/)).toBeInTheDocument()
    const drawer = screen.getByRole('dialog', { name: 'Submission' })
    expect(within(drawer).getByRole('button', { name: 'Restore' })).toHaveAttribute('data-variant', 'outline')
    await user.click(within(drawer).getByRole('button', { name: 'Restore' }))
    await waitFor(() => expect(restore).toHaveBeenCalledWith(4, { ids: ['s2'] }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
  })

  it("says the AI's estimate and the deletion date, leading with Not spam", async () => {
    const user = userEvent.setup()
    vi.spyOn(endpoints, 'submission').mockResolvedValue(
      submission('s2', { spam: { at: '2026-10-05T12:00:00Z', by: 'ai', score: 0.92, check: 'done' } })
    )
    const back = vi.spyOn(endpoints, 'markNotSpam').mockResolvedValue({ unmarked: 1 })
    const onClose = vi.fn()
    const onMoved = vi.fn()
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" spamPurgeDays={30} purgeDays={30} onClose={onClose} onMoved={onMoved} />)
    const drawer = await screen.findByRole('dialog', { name: 'Submission' })
    expect(await within(drawer).findByText('AI estimated a 92% chance of spam')).toBeInTheDocument()
    expect(within(drawer).getByText('Eligible for permanent deletion on 4 Nov')).toBeInTheDocument()
    expect(within(drawer).queryByRole('button', { name: 'Mark as spam' })).toBeNull()
    expect(within(drawer).getByRole('button', { name: 'Not spam' })).toHaveAttribute('data-variant', 'default')
    expect(within(drawer).getByRole('button', { name: 'Archive' })).toHaveAttribute('data-variant', 'outline')
    await user.click(within(drawer).getByRole('button', { name: 'Not spam' }))
    await waitFor(() => expect(back).toHaveBeenCalledWith(4, { ids: ['s2'] }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    expect(onMoved).toHaveBeenCalledWith('s2')
  })

  it('says the AI marked it, without a percentage when it gave no score', async () => {
    vi.spyOn(endpoints, 'submission').mockResolvedValue(
      submission('s2', { spam: { at: '2026-10-05T12:00:00Z', by: 'ai', score: null, check: 'done' } })
    )
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" spamPurgeDays={30} onClose={() => {}} />)
    expect(await screen.findByText('Marked as spam by AI')).toBeInTheDocument()
    expect(screen.queryByText(/%/)).toBeNull()
  })

  it('says a person marked it, and dates it by the earlier deadline once archived', async () => {
    vi.spyOn(endpoints, 'submission').mockResolvedValue(
      submission('s2', { archived_at: '2026-09-20T12:00:00Z', spam: { at: '2026-10-05T12:00:00Z', by: 'user', score: null, check: null } })
    )
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" spamPurgeDays={30} purgeDays={30} onClose={() => {}} />)
    expect(await screen.findByText('Marked as spam manually')).toBeInTheDocument()
    // Archived 20 Sep + 30 days comes before marked 5 Oct + 30 days; the Archived line carries no date of its own.
    expect(screen.getByText('Eligible for permanent deletion on 20 Oct')).toBeInTheDocument()
    expect(screen.queryByText(/deleted for good/)).toBeNull()
  })

  it('says the schedule is unavailable while retention is unknown, and nothing when spam is kept', async () => {
    vi.spyOn(endpoints, 'submission').mockResolvedValue(
      submission('s2', { spam: { at: '2026-10-05T12:00:00Z', by: 'user', score: null, check: null } })
    )
    const { unmount } = renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" onClose={() => {}} />)
    expect(await screen.findByText('Deletion schedule unavailable')).toBeInTheDocument()
    unmount()
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" spamPurgeDays={null} onClose={() => {}} />)
    expect(await screen.findByText('Marked as spam manually')).toBeInTheDocument()
    expect(screen.queryByText(/deletion/i)).toBeNull()
  })

  it('asks before archiving spam, naming what is discarded', async () => {
    const user = userEvent.setup()
    vi.spyOn(endpoints, 'submission').mockResolvedValue(
      submission('s2', { spam: { at: '2026-10-05T12:00:00Z', by: 'ai', score: 0.9, check: 'done' } })
    )
    const archive = vi.spyOn(endpoints, 'archiveSubmissions').mockResolvedValue({ archived: 1 })
    const onClose = vi.fn()
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" onClose={onClose} />)
    const drawer = await screen.findByRole('dialog', { name: 'Submission' })
    await within(drawer).findByText('AI estimated a 90% chance of spam')
    await user.click(within(drawer).getByRole('button', { name: 'Archive' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Archive this submission?' })
    expect(dialog).toHaveTextContent('Any pending notification and conversion event will be discarded.')
    expect(archive).not.toHaveBeenCalled()
    await user.click(within(dialog).getByRole('button', { name: 'Archive' }))
    await waitFor(() => expect(archive).toHaveBeenCalledWith(4, { ids: ['s2'] }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
  })

  it('says a failed check left the submission in the inbox', async () => {
    vi.spyOn(endpoints, 'submission').mockResolvedValue(submission('s2', { spam: { score: null, check: 'failed' } }))
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" onClose={() => {}} />)
    expect(await screen.findByText('Spam check failed. This submission stayed in the inbox.')).toBeInTheDocument()
  })

  it('shows Checking… while the AI has not answered', async () => {
    vi.spyOn(endpoints, 'submission').mockResolvedValue(submission('s2', { spam: { score: null, check: 'pending' } }))
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" onClose={() => {}} />)
    expect(await screen.findByText('Checking…')).toBeInTheDocument()
  })

  it('marks an inbox or archived submission as spam, beside Archive or Restore', async () => {
    const user = userEvent.setup()
    vi.spyOn(endpoints, 'submission').mockResolvedValue(submission('s2'))
    const mark = vi.spyOn(endpoints, 'markSpam').mockResolvedValue({ marked: 1 })
    const onClose = vi.fn()
    const { unmount } = renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s2" onClose={onClose} />)
    const drawer = await screen.findByRole('dialog', { name: 'Submission' })
    await within(drawer).findByText('bob@example.com')
    expect(within(drawer).queryByRole('button', { name: 'Not spam' })).toBeNull()
    await user.click(within(drawer).getByRole('button', { name: 'Mark as spam' }))
    await waitFor(() => expect(mark).toHaveBeenCalledWith(4, { ids: ['s2'] }))
    await waitFor(() => expect(onClose).toHaveBeenCalled())
    unmount()
    vi.spyOn(endpoints, 'submission').mockResolvedValue(submission('s3', { archived_at: '2026-10-05T12:00:00Z' }))
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id="s3" onClose={() => {}} />)
    const again = await screen.findByRole('dialog', { name: 'Submission' })
    expect(await within(again).findByRole('button', { name: 'Restore' })).toBeInTheDocument()
    expect(within(again).getByRole('button', { name: 'Mark as spam' })).toBeInTheDocument()
  })

  it('is closed without an id', () => {
    renderWithProviders(<SubmissionDrawer projectId={4} form="contact" id={undefined} onClose={() => {}} />)
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})
