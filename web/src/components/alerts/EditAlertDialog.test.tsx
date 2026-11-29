import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useQuery } from '@tanstack/react-query'
import { MemoryRouter } from 'react-router'
import { toast } from 'sonner'
import { useAlertActions } from '@/hooks/use-alert-actions'
import { ApiError, endpoints, type Alert, type AlertPatch, type AlertPreview, type Project } from '@/lib/api'
import { alertsQuery } from '@/lib/queries'
import { alert, serveAlerts } from '@/test/alerts'
import { renderWithProviders } from '@/test/render'
import AlertPage from './AlertPage'
import EditAlertDialog from './EditAlertDialog'

vi.mock('sonner', () => ({ toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn() }) }))

const project: Project = { project_id: 1, name: 'shop', allowed_origins: [] }

/** A day of a metric backtest. */
const day = (outcome: AlertPreview['days'][number]['outcome']) => ({ day: '2026-11-24', value: 3, compare: null, volume: null, outcome })

beforeEach(() => {
  vi.restoreAllMocks()
  vi.mocked(toast).mockClear()
  vi.mocked(toast.success).mockClear()
  vi.mocked(toast.error).mockClear()
  vi.spyOn(endpoints, 'previewAlert').mockResolvedValue({ days: [day('ok')], gaps: [], fired: 0 })
  vi.spyOn(endpoints, 'alertHistory').mockResolvedValue({ evaluations: [] })
  vi.spyOn(endpoints, 'dashboards').mockResolvedValue({ timezone: 'UTC' } as Awaited<ReturnType<typeof endpoints.dashboards>>)
  vi.spyOn(endpoints, 'eventNames').mockResolvedValue({
    events: [
      { family: 'product', name: 'signup', events: 40 },
      { family: 'product', name: 'paid', events: 10 },
    ],
  })
})

function renderPage(alertId = '7') {
  return renderWithProviders(
    <MemoryRouter initialEntries={[`/projects/1/alerts/${alertId}`]}>
      <AlertPage project={project} alertId={alertId} />
    </MemoryRouter>
  )
}

type User = ReturnType<typeof userEvent.setup>

const dialog = () => screen.getByRole('dialog', { name: 'Edit alert' })

/** Opens Edit alert from the page's primary button. */
async function openEditor(user: User) {
  await user.click(await screen.findByRole('button', { name: 'Edit alert' }))
  return within(await screen.findByRole('dialog', { name: 'Edit alert' }))
}

/** Opens the rule's More options, where the window, the paths, the people and the minimum volume are. */
async function moreOptions(user: User, f: ReturnType<typeof within>) {
  const button = f.getByRole('button', { name: 'More options' })
  if (button.getAttribute('aria-expanded') !== 'true') await user.click(button)
}

/** Sets the threshold to `text`. */
async function threshold(user: User, f: ReturnType<typeof within>, text: string) {
  await user.clear(f.getByLabelText('Threshold'))
  await user.type(f.getByLabelText('Threshold'), text)
}

/** Moves to the preview screen and saves once the preview answered. */
async function previewAndSave(user: User, f: ReturnType<typeof within>) {
  await user.click(f.getByRole('button', { name: 'Preview changes' }))
  await vi.waitFor(() => expect(f.getByRole('button', { name: 'Save changes' })).toBeEnabled())
  await user.click(f.getByRole('button', { name: 'Save changes' }))
}

/** Answers updateAlert as the server would: the alert with the patch over it, put in the live list the refetch reads. */
function serveUpdates(a: Alert, lists: { live: Alert[] }, over: Partial<Alert> = {}) {
  return vi.spyOn(endpoints, 'updateAlert').mockImplementation(async (_p: number, _id: number, patch: AlertPatch) => {
    const next = alert({ ...a, ...patch, ...over } as Partial<Alert>)
    lists.live = [next]
    return next
  })
}

describe('EditAlertDialog', () => {
  it('opens on the rule, Name at the top, the source said as text, the saved values in place', async () => {
    serveAlerts([alert({ id: 7 })])
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    expect(f.getByRole('heading', { name: 'Set the rule' })).toBeInTheDocument()
    expect(f.getByLabelText('Name')).toHaveValue('Signups')
    expect(f.queryByLabelText('Watch')).toBeNull()
    expect(f.getByRole('heading', { name: 'Stat query rule' })).toBeInTheDocument()
    expect(f.getByRole('group', { name: 'Rule' })).toHaveTextContent('Alert me when the count of a stat query')
    expect(f.getByLabelText('Threshold')).toHaveValue('50')
    expect(f.getByText('Checked daily using complete UTC days through yesterday.')).toBeInTheDocument()
    // Nothing changed: nothing to preview yet, and the button says what a rule change leads to.
    expect(f.getByRole('button', { name: 'Preview changes' })).toBeDisabled()
    expect(f.queryByRole('button', { name: 'Save changes' })).toBeNull()
    expect(f.getByRole('button', { name: 'View query' })).toBeInTheDocument()
  })

  it('offers a silence alert only its hours: no condition, window, minimum volume or More options', async () => {
    serveAlerts([alert({ id: 7, kind: 'silence', unit: 'hours', condition: { type: 'silence', hours: 6 }, where: [] })])
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    expect(f.getByLabelText('Hours without an event')).toHaveValue('6')
    expect(f.getByRole('group', { name: 'Rule' })).toHaveTextContent('Alert me when more than hours pass without any event.')
    expect(f.getByText('Checked hourly using the time events reach the server.')).toBeInTheDocument()
    expect(f.queryByLabelText('Condition')).toBeNull()
    expect(f.queryByRole('button', { name: 'More options' })).toBeNull()
  })

  it('hides the minimum volume of a stat count threshold, and shows it for a change', async () => {
    serveAlerts([alert({ id: 7 })])
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    expect(f.getByLabelText('Condition')).toHaveValue('below')
    await moreOptions(user, f)
    expect(f.getByLabelText('Window')).toHaveValue('1')
    expect(f.queryByLabelText('Minimum volume')).toBeNull()
    await user.selectOptions(f.getByLabelText('Condition'), 'drop')
    expect(f.getByLabelText('Minimum volume')).toBeInTheDocument()
    expect(f.getByText('Applies to the comparison period. 0 turns this off.')).toBeInTheDocument()
    expect(f.getByLabelText('Percent')).toHaveValue('30')
    expect(f.getByLabelText('Compared with')).toHaveDisplayValue('the previous day')
  })

  it('previews a changed definition before saving it, then saves only what changed and closes', async () => {
    const a = alert({ id: 7 })
    const { lists } = serveAlerts([a])
    const update = serveUpdates(a, lists)
    const preview = vi.mocked(endpoints.previewAlert).mockResolvedValue({ days: [day('breached')], gaps: [], fired: 1 })
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await threshold(user, f, '40')
    await user.click(f.getByRole('button', { name: 'Preview changes' }))
    expect(f.getByRole('heading', { name: 'Historical preview' })).toHaveFocus()
    expect(f.getByText('Alert when the count of a stat query is below 40 a day.')).toBeInTheDocument()
    expect(await f.findByText('Breached on 1 of 1 days')).toBeInTheDocument()
    expect(preview).toHaveBeenCalledWith(1, { query: a.query, read: a.read, condition: { type: 'threshold', op: 'below', value: 40 }, window_days: 1 })
    await user.click(f.getByRole('button', { name: 'Save changes' }))
    expect(update).toHaveBeenCalledWith(1, 7, { condition: { type: 'threshold', op: 'below', value: 40 } })
    expect(toast.success).toHaveBeenCalledWith('Saved')
    await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('keeps Save changes off until the preview of the definition being saved answered, Back keeping every value', async () => {
    serveAlerts([alert({ id: 7 })])
    let answer: (p: AlertPreview) => void = () => {}
    vi.mocked(endpoints.previewAlert).mockReturnValue(new Promise<AlertPreview>((r) => (answer = r)))
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await threshold(user, f, '40')
    await user.click(f.getByRole('button', { name: 'Preview changes' }))
    expect(f.getByRole('status')).toHaveTextContent('Running preview…')
    expect(f.getByRole('button', { name: 'Save changes' })).toBeDisabled()
    await user.click(f.getByRole('button', { name: 'Back' }))
    expect(f.getByLabelText('Threshold')).toHaveValue('40')
    expect(f.getByRole('heading', { name: 'Set the rule' })).toHaveFocus()
    await user.click(f.getByRole('button', { name: 'Preview changes' }))
    answer({ days: [day('ok')], gaps: [], fired: 0 })
    await vi.waitFor(() => expect(f.getByRole('button', { name: 'Save changes' })).toBeEnabled())
  })

  it('saves a change of the name alone from the first screen, without a preview', async () => {
    const a = alert({ id: 7 })
    const { lists } = serveAlerts([a])
    const update = serveUpdates(a, lists)
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await user.clear(f.getByLabelText('Name'))
    await user.type(f.getByLabelText('Name'), 'Sign-ups')
    expect(f.queryByRole('button', { name: 'Preview changes' })).toBeNull()
    await user.click(f.getByRole('button', { name: 'Save changes' }))
    expect(update).toHaveBeenCalledWith(1, 7, { name: 'Sign-ups' })
    expect(endpoints.previewAlert).not.toHaveBeenCalled()
    expect(await screen.findByRole('heading', { level: 2, name: 'Sign-ups' })).toBeInTheDocument()
  })

  it('checks the name: none, said only once the save is asked for, or more than 100 characters, once it is left', async () => {
    serveAlerts([alert({ id: 7 })])
    const update = vi.spyOn(endpoints, 'updateAlert')
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    const name = f.getByLabelText('Name')
    await user.clear(name)
    await user.tab()
    expect(f.queryByText('Enter a name')).toBeNull()
    expect(name).not.toHaveAttribute('aria-invalid')
    const save = f.getByRole('button', { name: 'Save changes' })
    expect(save).toBeEnabled()
    await user.click(save)
    expect(update).not.toHaveBeenCalled()
    expect(f.getByText('Enter a name')).toBeInTheDocument()
    expect(name).toHaveAttribute('aria-invalid', 'true')
    expect(name).toHaveFocus()

    fireEvent.change(name, { target: { value: 'x'.repeat(101) } })
    expect(f.getByText('At most 100 characters')).toBeInTheDocument()
    await user.click(save)
    expect(update).not.toHaveBeenCalled()
    fireEvent.change(name, { target: { value: 'x'.repeat(100) } })
    expect(name).not.toHaveAttribute('aria-invalid')
    expect(f.queryByText('At most 100 characters')).toBeNull()
  })

  it('says a name past 100 characters once Name is left, before any save', async () => {
    serveAlerts([alert({ id: 7 })])
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    const name = f.getByLabelText('Name')
    fireEvent.change(name, { target: { value: 'x'.repeat(101) } })
    expect(f.queryByText('At most 100 characters')).toBeNull()
    await user.click(name)
    await user.tab()
    expect(f.getByText('At most 100 characters')).toBeInTheDocument()
    expect(name).toHaveAttribute('aria-invalid', 'true')
  })

  it('discards what was typed on Cancel', async () => {
    serveAlerts([alert({ id: 7 })])
    const user = userEvent.setup()
    renderPage()
    let f = await openEditor(user)
    await threshold(user, f, '40')
    await user.click(f.getByRole('button', { name: 'Cancel' }))
    await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    f = await openEditor(user)
    expect(f.getByLabelText('Threshold')).toHaveValue('50')
  })

  it('sends one save while one is on its way, however often it is submitted', async () => {
    serveAlerts([alert({ id: 7 })])
    const update = vi.spyOn(endpoints, 'updateAlert').mockReturnValue(new Promise(() => {}))
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await threshold(user, f, '40')
    await user.click(f.getByRole('button', { name: 'Preview changes' }))
    await vi.waitFor(() => expect(f.getByRole('button', { name: 'Save changes' })).toBeEnabled())
    const form = f.getByRole('button', { name: 'Save changes' }).getAttribute('form')!
    const save = document.getElementById(form)!
    fireEvent.submit(save)
    fireEvent.submit(save)
    fireEvent.submit(save)
    await new Promise((r) => setTimeout(r, 20))
    expect(update).toHaveBeenCalledTimes(1)
  })

  it('holds the inputs and stays open while a save is on its way, and closes once it answered', async () => {
    const a = alert({ id: 7 })
    serveAlerts([a])
    let answer: (x: Alert) => void = () => {}
    vi.spyOn(endpoints, 'updateAlert').mockReturnValue(new Promise<Alert>((r) => (answer = r)))
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await user.type(f.getByLabelText('Name'), ' new')
    await user.click(f.getByRole('button', { name: 'Save changes' }))
    await vi.waitFor(() => expect(f.getByLabelText('Name')).toBeDisabled())
    expect(f.getByLabelText('Threshold')).toBeDisabled()
    expect(f.getByRole('button', { name: 'Cancel' })).toBeDisabled()
    expect(f.queryByRole('button', { name: 'Close' })).toBeNull()
    await user.keyboard('{Escape}')
    expect(dialog()).toBeInTheDocument()
    answer({ ...a, name: 'Signups new' })
    await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('shows the saved backtest from the preview it saved, without running it again', async () => {
    const a = alert({ id: 7 })
    const { lists } = serveAlerts([a])
    serveUpdates(a, lists)
    const preview = vi.mocked(endpoints.previewAlert).mockImplementation(async (_p, body) =>
      'id' in body ? { days: [day('ok')], gaps: [], fired: 0 } : { days: [day('breached')], gaps: [], fired: 1 }
    )
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await threshold(user, f, '40')
    await previewAndSave(user, f)
    await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await user.click(screen.getByRole('button', { name: 'Backtest' }))
    expect(await screen.findByText('Breached on 1 of 1 days')).toBeInTheDocument()
    expect(preview.mock.calls.filter(([, body]) => 'id' in body)).toHaveLength(0)
  })

  it('runs the saved backtest again when another edit landed before the save, its definition not the one previewed', async () => {
    const a = alert({ id: 7 })
    const { lists } = serveAlerts([a])
    // update_alert merged the patch over a week's window another client saved meanwhile.
    serveUpdates(a, lists, { window_days: 7 })
    const preview = vi.mocked(endpoints.previewAlert)
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await threshold(user, f, '40')
    await previewAndSave(user, f)
    await vi.waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    await user.click(screen.getByRole('button', { name: 'Backtest' }))
    await vi.waitFor(() => expect(preview).toHaveBeenCalledWith(1, { id: 7 }))
  })

  it('stays on the preview it saved while it closes, though the saved alert reached the list first', async () => {
    const a = alert({ id: 7 })
    const { lists } = serveAlerts([a])
    serveUpdates(a, lists)
    vi.mocked(endpoints.previewAlert).mockResolvedValue({ days: [day('breached')], gaps: [], fired: 1 })
    const onOpenChange = vi.fn()
    // Held open, as the dialog is through its close animation: the page's list holds the saved alert by then.
    function Held() {
      const actions = useAlertActions(1)
      const live = useQuery(alertsQuery(1)).data?.alerts.find((x) => x.id === 7)
      return live ? <EditAlertDialog open onOpenChange={onOpenChange} projectId={1} alert={live} actions={actions} /> : null
    }
    const user = userEvent.setup()
    renderWithProviders(<Held />)
    const f = within(await screen.findByRole('dialog', { name: 'Edit alert' }))
    await threshold(user, f, '40')
    await previewAndSave(user, f)
    await vi.waitFor(() => expect(onOpenChange).toHaveBeenCalledWith(false))
    expect(f.getByRole('heading', { name: 'Historical preview' })).toBeInTheDocument()
    expect(f.getByText('Breached on 1 of 1 days')).toBeInTheDocument()
    expect(f.queryByRole('button', { name: 'Preview changes' })).toBeNull()
  })

  it('reports the check a definition save asked for once it is served', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const a = alert({ id: 7 })
      const { lists } = serveAlerts([a])
      serveUpdates(a, lists, { check_pending: true, check_requested_at: '2026-11-26T10:00:00Z', last_evaluated_at: '' })
      const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTimeAsync })
      renderPage()
      const f = await openEditor(user)
      await threshold(user, f, '40')
      await previewAndSave(user, f)
      expect(await screen.findByRole('button', { name: 'Checking…' })).toBeInTheDocument()
      lists.live = [alert({ ...lists.live[0], check_pending: false, state: 'breached', last_evaluated_at: '2026-11-26T10:01:00Z' })]
      await vi.advanceTimersByTimeAsync(2_100)
      await vi.waitFor(() => expect(toast).toHaveBeenCalledWith('Checked: Breached'))
    } finally {
      vi.useRealTimers()
    }
  })

  it('says a wrong window under its field once it is left, and Preview changes then sends nothing and focuses it', async () => {
    serveAlerts([alert({ id: 7 })])
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await moreOptions(user, f)
    await user.clear(f.getByLabelText('Window'))
    await user.type(f.getByLabelText('Window'), '31')
    expect(f.queryByText('Enter a whole number of days from 1 to 30.')).toBeNull()
    await user.tab()
    expect(f.getByText('Enter a whole number of days from 1 to 30.')).toBeInTheDocument()
    expect(f.getByLabelText('Window')).toHaveAttribute('aria-invalid', 'true')
    const preview = f.getByRole('button', { name: 'Preview changes' })
    expect(preview).toBeEnabled()
    await user.click(preview)
    expect(endpoints.previewAlert).not.toHaveBeenCalled()
    expect(f.getByRole('heading', { name: 'Set the rule' })).toBeInTheDocument()
    expect(f.getByLabelText('Window')).toHaveFocus()
  })

  it('says an emptied threshold only once Preview changes is clicked, in one line under the rule, focusing it', async () => {
    serveAlerts([alert({ id: 7 })])
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    const value = f.getByLabelText('Threshold')
    await user.clear(value)
    await user.tab()
    expect(value).not.toHaveAttribute('aria-invalid')
    expect(f.queryByText(/to preview\.$/)).toBeNull()
    await user.click(f.getByRole('button', { name: 'Preview changes' }))
    expect(endpoints.previewAlert).not.toHaveBeenCalled()
    const line = f.getByText('Enter a threshold to preview.')
    expect(value).toHaveAttribute('aria-invalid', 'true')
    expect(value).toHaveAttribute('aria-describedby', line.id)
    expect(value).toHaveFocus()
    await user.type(value, '7')
    expect(f.queryByText('Enter a threshold to preview.')).toBeNull()
    expect(value).not.toHaveAttribute('aria-invalid')
  })

  it("saves a fraction threshold's untouched value as it was, sending only what changed", async () => {
    const a = alert({ id: 7, unit: 'fraction', read: { metric: 'rate', volume: 'count' }, condition: { type: 'threshold', op: 'below', value: 0.03 }, window_days: 7 })
    const { lists } = serveAlerts([a])
    const update = serveUpdates(a, lists)
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    expect(f.getByLabelText('Threshold')).toHaveValue('3')
    await moreOptions(user, f)
    await user.clear(f.getByLabelText('Window'))
    await user.type(f.getByLabelText('Window'), '14')
    await previewAndSave(user, f)
    expect(update).toHaveBeenCalledWith(1, 7, { window_days: 14 })
  })

  it('toasts what was never sent, from the answer to a save', async () => {
    const a = alert({ id: 7 })
    serveAlerts([a])
    vi.spyOn(endpoints, 'updateAlert').mockResolvedValue(
      alert({ ...a, condition: { type: 'threshold', op: 'below', value: 40 }, warnings: ['`signup` has never been sent by this project; the alert reads no_data until it is'] })
    )
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await threshold(user, f, '40')
    await previewAndSave(user, f)
    await vi.waitFor(() => expect(toast).toHaveBeenCalledWith('Never sent yet: signup'))
  })

  it("says a taken name under Name, keeps the edit over what another saved, and reads the alerts again", async () => {
    const { spy, lists } = serveAlerts([alert({ id: 7 })])
    vi.spyOn(endpoints, 'updateAlert').mockRejectedValue(new ApiError(409, 'a live alert is already named Paid'))
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await user.clear(f.getByLabelText('Name'))
    await user.type(f.getByLabelText('Name'), 'Paid')
    const reads = spy.mock.calls.length
    // Another edit landed meanwhile: a week's window.
    lists.live = [alert({ id: 7, window_days: 7 })]
    await user.click(f.getByRole('button', { name: 'Save changes' }))
    expect(await f.findByText('a live alert is already named Paid')).toBeInTheDocument()
    expect(f.getByLabelText('Name')).toHaveAttribute('aria-invalid', 'true')
    expect(toast.error).not.toHaveBeenCalled()
    expect(spy.mock.calls.length).toBeGreaterThan(reads)
    // The edit stays, to try again; the input left alone shows the other edit.
    expect(f.getByLabelText('Name')).toHaveValue('Paid')
    await moreOptions(user, f)
    await vi.waitFor(() => expect(f.getByLabelText('Window')).toHaveValue('7'))
  })

  it('says a 409 to a new name with a new definition under the screen, as the server says it, the focus left alone', async () => {
    serveAlerts([alert({ id: 7 })])
    // A 409 may be the name or an edit that landed first: with more than the name in the save, it is not said to be the name.
    vi.spyOn(endpoints, 'updateAlert').mockRejectedValue(new ApiError(409, 'a live alert is already named Paid'))
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await user.clear(f.getByLabelText('Name'))
    await user.type(f.getByLabelText('Name'), 'Paid')
    await threshold(user, f, '40')
    await previewAndSave(user, f)
    expect(await f.findByRole('alert')).toHaveTextContent('a live alert is already named Paid')
    expect(f.getByRole('heading', { name: 'Historical preview' })).toBeInTheDocument()
    expect(f.getByRole('button', { name: 'Save changes' })).toHaveFocus()
    await user.click(f.getByRole('button', { name: 'Back' }))
    expect(f.getByLabelText('Name')).not.toHaveAttribute('aria-invalid')
    expect(f.getByLabelText('Name')).toHaveValue('Paid')
    expect(f.getByLabelText('Threshold')).toHaveValue('40')
  })

  it('says a refusal of another kind (an edit that landed first) under the screen, not under Name', async () => {
    serveAlerts([alert({ id: 7 })])
    vi.spyOn(endpoints, 'updateAlert').mockRejectedValue(new ApiError(409, 'the alert changed meanwhile'))
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await threshold(user, f, '40')
    await previewAndSave(user, f)
    expect(await f.findByRole('alert')).toHaveTextContent('the alert changed meanwhile')
    // It stays on the preview, the edit kept to try again.
    expect(f.getByRole('heading', { name: 'Historical preview' })).toBeInTheDocument()
    await user.click(f.getByRole('button', { name: 'Back' }))
    expect(f.getByLabelText('Name')).not.toHaveAttribute('aria-invalid')
    expect(f.getByLabelText('Threshold')).toHaveValue('40')
  })

  it('edits only the name of a broken alert, with Save name', async () => {
    const broken = alert({ id: 7, kind: '', unit: '', query: null, read: {}, condition: { type: '' } as unknown as Alert['condition'], window_days: 0, state: 'broken' })
    const { lists } = serveAlerts([broken])
    const update = serveUpdates(broken, lists)
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    expect(f.queryByLabelText('Condition')).toBeNull()
    expect(f.queryByLabelText('Threshold')).toBeNull()
    expect(f.queryByLabelText('Window')).toBeNull()
    await user.type(f.getByLabelText('Name'), ' 2')
    await user.click(f.getByRole('button', { name: 'Save name' }))
    expect(update).toHaveBeenCalledWith(1, 7, { name: 'Signups 2' })
  })

  it("previews a silence draft's gaps against the hours typed, not the saved ones", async () => {
    serveAlerts([alert({ id: 7, kind: 'silence', unit: 'hours', query: null, read: {}, where: [], condition: { type: 'silence', hours: 6 } })])
    vi.mocked(endpoints.previewAlert).mockResolvedValue({ days: [], gaps: [{ from: '2026-11-10T02:00:00Z', to: '2026-11-11T02:00:00Z', hours: 24 }], fired: 1 })
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await user.clear(f.getByLabelText('Hours without an event'))
    await user.type(f.getByLabelText('Hours without an event'), '12')
    await user.click(f.getByRole('button', { name: 'Preview changes' }))
    expect(await f.findByText('1 gap longer than 12 hours in the last 30 days')).toBeInTheDocument()
  })
})

describe('the rule of a template alert', () => {
  it('keeps a saved event the event list lacks', async () => {
    serveAlerts([alert({ id: 7, template: 'event_count', fields: { event: 'legacy_signup' } })])
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    const event = f.getByLabelText('Event')
    expect(event).toHaveValue('legacy_signup')
    await vi.waitFor(() => expect(within(event).getByRole('option', { name: 'paid' })).toBeInTheDocument())
    expect(event).toHaveValue('legacy_signup')
    expect(f.getByRole('button', { name: 'Preview changes' })).toBeDisabled()
  })

  it('says the event names did not load, with Retry, and keeps the saved event and $page_view to choose', async () => {
    vi.mocked(endpoints.eventNames).mockRejectedValueOnce(new ApiError(500, 'the event files could not be read', 'internal'))
    serveAlerts([alert({ id: 7, template: 'event_count', fields: { event: 'legacy_signup' } })])
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    expect(await f.findByRole('alert')).toHaveTextContent("Couldn't load the event names. the event files could not be read")
    const event = f.getByLabelText('Event')
    expect(event).toHaveValue('legacy_signup')
    expect(within(event).getAllByRole('option').map((o) => o.textContent)).toEqual(['$page_view', 'legacy_signup'])
    await user.click(f.getByRole('button', { name: 'Retry' }))
    await vi.waitFor(() => expect(within(event).getByRole('option', { name: 'paid' })).toBeInTheDocument())
    expect(f.queryByRole('alert')).toBeNull()
    expect(event).toHaveValue('legacy_signup')
  })

  it('offers a path only for $page_view, and drops it when the event changes', async () => {
    const a = alert({ id: 7, template: 'event_count', fields: { event: 'signup' } })
    const { lists } = serveAlerts([a])
    const update = serveUpdates(a, lists)
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    expect(f.queryByRole('button', { name: 'View query' })).toBeNull()
    await moreOptions(user, f)
    expect(f.queryByLabelText('Page path')).toBeNull()
    await user.selectOptions(f.getByLabelText('Event'), '$page_view')
    await user.type(f.getByLabelText('Page path'), '/pricing')
    await user.click(f.getByRole('button', { name: 'More options' }))
    expect(f.getByText('/pricing')).toBeInTheDocument()
    await user.selectOptions(f.getByLabelText('Event'), 'paid')
    await moreOptions(user, f)
    expect(f.queryByLabelText('Page path')).toBeNull()
    await previewAndSave(user, f)
    expect(update).toHaveBeenCalledWith(1, 7, { fields: { event: 'paid' } })
  })

  it("offers unique_people's any event and its people, saying signed-in users beside the closed options", async () => {
    serveAlerts([alert({ id: 7, template: 'unique_people', fields: { who: 'users' } })])
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    expect(f.getByRole('heading', { name: 'Unique people rule' })).toBeInTheDocument()
    expect(f.getByLabelText('Event')).toHaveValue('')
    expect(within(f.getByLabelText('Event')).getByRole('option', { name: 'Any event' })).toBeInTheDocument()
    expect(f.getByRole('group', { name: 'Rule' })).toHaveTextContent('Alert me when the number of signed-in users doing')
    expect(f.getByText('Signed-in users')).toBeInTheDocument()
    await moreOptions(user, f)
    expect(f.getByLabelText('People')).toHaveValue('users')
  })

  it("offers a conversion step's path on any event, and keeps it when the event changes", async () => {
    const a = alert({
      id: 7,
      kind: 'funnel',
      unit: 'fraction',
      template: 'conversion',
      fields: { from_event: '$form_submit', from_path: '/contact', to_event: 'signup' },
    })
    const { lists } = serveAlerts([a])
    const update = serveUpdates(a, lists)
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    expect(f.getByText('from /contact')).toBeInTheDocument()
    await moreOptions(user, f)
    expect(f.getByLabelText('From event')).toHaveValue('$form_submit')
    expect(f.getByLabelText('From page path')).toHaveValue('/contact')
    expect(f.getByLabelText('People')).toHaveValue('actor')
    await vi.waitFor(() => expect(within(f.getByLabelText('From event')).getByRole('option', { name: 'paid' })).toBeInTheDocument())
    await user.selectOptions(f.getByLabelText('From event'), 'paid')
    expect(f.getByLabelText('From page path')).toHaveValue('/contact')
    await user.type(f.getByLabelText('To page path'), '/welcome')
    await previewAndSave(user, f)
    expect(update).toHaveBeenCalledWith(1, 7, { fields: { from_event: 'paid', from_path: '/contact', to_event: 'signup', to_path: '/welcome' } })
  })

  it('sends a field another client changed meanwhile as it now is, beside the one edited here', async () => {
    const a = alert({ id: 7, kind: 'funnel', unit: 'fraction', template: 'conversion', fields: { from_event: '$page_view', to_event: 'signup' } })
    const { lists } = serveAlerts([a])
    const update = vi.spyOn(endpoints, 'updateAlert').mockResolvedValue(a)
    const user = userEvent.setup()
    const { client } = renderPage()
    const f = await openEditor(user)
    await vi.waitFor(() => expect(within(f.getByLabelText('To event')).getByRole('option', { name: 'paid' })).toBeInTheDocument())
    await user.selectOptions(f.getByLabelText('To event'), 'paid')
    // Another client changed the first step, and the list is read again.
    lists.live = [{ ...a, fields: { from_event: 'signup', to_event: 'signup' } }]
    await client.invalidateQueries({ queryKey: ['alerts', 1] })
    await vi.waitFor(() => expect(f.getByLabelText('From event')).toHaveValue('signup'))
    expect(f.getByLabelText('To event')).toHaveValue('paid')
    await previewAndSave(user, f)
    expect(update).toHaveBeenCalledWith(1, 7, { fields: { from_event: 'signup', to_event: 'paid' } })
  })

  it('has nothing to save when the people chosen are the default the alert already counts', async () => {
    serveAlerts([alert({ id: 7, template: 'unique_people', fields: { event: 'signup' } })])
    const user = userEvent.setup()
    renderPage()
    const f = await openEditor(user)
    await moreOptions(user, f)
    await user.selectOptions(f.getByLabelText('People'), 'users')
    expect(f.getByRole('button', { name: 'Preview changes' })).toBeEnabled()
    await user.selectOptions(f.getByLabelText('People'), 'actors')
    expect(f.getByRole('button', { name: 'Preview changes' })).toBeDisabled()
  })
})
