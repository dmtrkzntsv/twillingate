import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { toast } from 'sonner'
import { ApiError, endpoints, type Alert, type AlertPreview, type AlertsResponse } from '@/lib/api'
import { definitionKey } from '@/lib/alerts'
import { alertPreviewQuery, alertsQuery } from '@/lib/queries'
import { alert } from '@/test/alerts'
import { renderWithProviders } from '@/test/render'
import AlertsList from './AlertsList'

vi.mock('sonner', () => ({ toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn() }) }))

const PREVIEW: AlertPreview = {
  days: [
    { day: '2026-11-24', value: 7, compare: null, volume: null, outcome: 'ok' },
    { day: '2026-11-25', value: 3, compare: null, volume: null, outcome: 'breached' },
    { day: '2026-11-26', value: 9, compare: null, volume: null, outcome: 'ok' },
  ],
  gaps: [],
  fired: 1,
}

/** The alert create_alert answers for the event_count walk-through. */
const MADE = alert({ id: 42, name: 'Count of signup below 5 a day', template: 'event_count', fields: { event: 'signup' }, condition: { type: 'threshold', op: 'below', value: 5 } })

let events: string[]
/** The live alerts `endpoints.alerts` answers, which a create adds to, as the server would. */
let live: Alert[]

beforeEach(() => {
  vi.restoreAllMocks()
  vi.mocked(toast).mockClear()
  vi.mocked(toast.success).mockClear()
  vi.mocked(toast.error).mockClear()
  events = ['signup', 'paid']
  live = []
  vi.spyOn(endpoints, 'alerts').mockImplementation(async () => ({ max_live: 100, alerts: live }))
  vi.spyOn(endpoints, 'previewAlert').mockResolvedValue(PREVIEW)
  vi.spyOn(endpoints, 'dashboards').mockResolvedValue({ timezone: 'UTC' } as Awaited<ReturnType<typeof endpoints.dashboards>>)
  vi.spyOn(endpoints, 'eventNames').mockImplementation(async () => ({ events: events.map((name) => ({ family: 'product', name, events: 10 })) }))
})

/** Where the router is, for a test to read after a navigation. */
function Where() {
  const loc = useLocation()
  return <p data-testid="where">{loc.pathname + loc.search}</p>
}

function renderList(opts: { path?: string; projectArchived?: boolean } = {}) {
  return renderWithProviders(
    <MemoryRouter initialEntries={[opts.path ?? '/projects/1/alerts?range=7d']}>
      <Routes>
        <Route path="/projects/:id/alerts" element={<AlertsList projectId={1} projectArchived={opts.projectArchived} />} />
        <Route path="/projects/:id/alerts/:alertId" element={<Where />} />
      </Routes>
    </MemoryRouter>
  )
}

type User = ReturnType<typeof userEvent.setup>
type Dialog = ReturnType<typeof within>

async function open(user: User) {
  await user.click(await screen.findByRole('button', { name: 'New alert' }))
  return within(await screen.findByRole('dialog', { name: 'New alert' }))
}

/** Fills an event_count rule on `event`, below `value`, and opens its preview. */
async function toPreview(user: User, event = 'signup', value = '5') {
  const d = await open(user)
  await d.findByRole('option', { name: event })
  await user.selectOptions(d.getByLabelText('Event'), event)
  await user.type(d.getByLabelText('Threshold'), value)
  await user.click(d.getByRole('button', { name: 'Preview alert' }))
  await d.findByRole('heading', { name: 'Historical preview' })
  return d
}

/** The name the preview screen shows as text, the whole width under its label and Edit name. */
function shownName(d: Dialog) {
  const name = d.getByRole('definition')
  expect(d.getByRole('term')).toContainElement(d.getByRole('button', { name: 'Edit name' }))
  return name.textContent
}

async function editName(user: User, d: Dialog) {
  await user.click(d.getByRole('button', { name: 'Edit name' }))
  return d.getByLabelText('Name')
}

describe('NewAlertDialog', () => {
  it('opens on a ready-to-fill event count rule', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    expect(d.getByRole('heading', { name: 'Set the rule' })).toBeInTheDocument()
    const watch = d.getByLabelText('Watch')
    expect(watch).toHaveValue('event_count')
    expect(within(watch).getAllByRole('option').map((o) => o.textContent)).toEqual(['Event count', 'Unique people', 'Conversion', 'No events'])
    expect(d.getByRole('group', { name: 'Rule' })).toHaveTextContent('Alert me when the count of')
    expect(d.getByRole('group', { name: 'Rule' })).toHaveTextContent('a day.')
    expect(d.getByLabelText('Condition')).toHaveValue('below')
    expect(d.getByLabelText('Threshold')).toHaveValue('')
    expect(d.getByLabelText('Threshold')).toHaveAttribute('placeholder', '10')
    expect(d.getByText('Checked daily using complete UTC days through yesterday.')).toBeInTheDocument()
    expect(d.getByRole('button', { name: 'More options' })).toHaveAttribute('aria-expanded', 'false')
    // On, with nothing said yet of what the rule lacks.
    expect(d.getByRole('button', { name: 'Preview alert' })).toBeEnabled()
    expect(d.queryByText(/to preview\.$/)).toBeNull()
    expect(d.getByLabelText('Event')).not.toHaveAttribute('aria-invalid')
    expect(d.getByLabelText('Threshold')).not.toHaveAttribute('aria-invalid')
    expect(d.getByRole('button', { name: 'Cancel' })).toBeInTheDocument()
  })

  it('opens beside a list of alerts too', async () => {
    vi.mocked(endpoints.alerts).mockResolvedValue({ max_live: 100, alerts: [alert({ id: 3 })] })
    const user = userEvent.setup()
    renderList()
    await screen.findByRole('list', { name: 'Alerts' })
    const d = await open(user)
    expect(d.getByRole('heading', { name: 'Set the rule' })).toBeInTheDocument()
  })

  it('creates an event_count alert: previews it, suggests its name, creates it once on a double click and opens its page', async () => {
    let answer!: (a: Alert) => void
    const create = vi.spyOn(endpoints, 'createAlert').mockImplementation(() => new Promise((resolve) => (answer = resolve)))
    const user = userEvent.setup()
    const { client } = renderList()
    const d = await open(user)
    const preview = d.getByRole('button', { name: 'Preview alert' })
    await d.findByRole('option', { name: 'signup' })
    await user.selectOptions(d.getByLabelText('Event'), 'signup')
    await user.type(d.getByLabelText('Threshold'), '5')
    expect(endpoints.previewAlert).not.toHaveBeenCalled()
    await user.click(preview)

    const heading = d.getByRole('heading', { name: 'Historical preview' })
    expect(heading).toHaveFocus()
    expect(endpoints.previewAlert).toHaveBeenCalledWith(1, {
      template: 'event_count',
      fields: { event: 'signup' },
      condition: { type: 'threshold', op: 'below', value: 5 },
      window_days: 1,
    })
    expect(await d.findByText('Breached on 1 of 3 days')).toBeInTheDocument()
    expect(d.getByText('1 breach period')).toBeInTheDocument()
    expect(shownName(d)).toBe('Count of signup below 5 a day')
    expect(d.queryByLabelText('Name')).toBeNull()

    await user.dblClick(d.getByRole('button', { name: 'Create alert' }))
    expect(d.getByRole('button', { name: 'Create alert' })).toBeDisabled()
    expect(d.getByRole('button', { name: 'Edit name' })).toBeDisabled()
    expect(d.getByRole('button', { name: 'Back' })).toBeDisabled()

    live = [MADE]
    answer(MADE)
    await waitFor(() => expect(screen.getByTestId('where')).toHaveTextContent('/projects/1/alerts/42?range=7d'))
    expect(create).toHaveBeenCalledTimes(1)
    expect(create).toHaveBeenCalledWith(1, {
      name: 'Count of signup below 5 a day',
      template: 'event_count',
      fields: { event: 'signup' },
      condition: { type: 'threshold', op: 'below', value: 5 },
      window_days: 1,
    })
    expect(toast.success).toHaveBeenCalledWith('Alert created')
    expect(toast).not.toHaveBeenCalled()
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(client.getQueryData<AlertsResponse>(alertsQuery(1, false).queryKey)?.alerts).toEqual([MADE])
    // Its page reads the backtest the preview ran rather than running it again.
    expect(client.getQueryData(alertPreviewQuery(1, 42, definitionKey(MADE)).queryKey)).toEqual(PREVIEW)
    expect(endpoints.previewAlert).toHaveBeenCalledTimes(1)
  })

  it('keeps Create alert off until the preview of the rule has answered, and announces it running', async () => {
    let answer!: (p: AlertPreview) => void
    vi.mocked(endpoints.previewAlert).mockImplementation(() => new Promise((resolve) => (answer = resolve)))
    const create = vi.spyOn(endpoints, 'createAlert').mockResolvedValue(MADE)
    const user = userEvent.setup()
    renderList()
    const d = await toPreview(user)
    expect(d.getByRole('status')).toHaveTextContent('Running preview…')
    const button = d.getByRole('button', { name: 'Create alert' })
    expect(button).toBeDisabled()
    // Enter in the name sends nothing either.
    await user.type(await editName(user, d), '{Enter}')
    expect(create).not.toHaveBeenCalled()
    // A preview with no data at all still lets it be created.
    answer({ days: PREVIEW.days.map((x) => ({ ...x, value: null, outcome: 'no_data' })), gaps: [], fired: 0 })
    expect(await d.findByText('No data for any of the last 3 days')).toBeInTheDocument()
    expect(button).toBeEnabled()
  })

  it('says a failed preview, with Retry, and creates nothing until it answers', async () => {
    vi.mocked(endpoints.previewAlert).mockRejectedValueOnce(new ApiError(504, 'the query took too long'))
    const user = userEvent.setup()
    renderList()
    const d = await toPreview(user)
    expect(await d.findByText("Couldn't load the preview. the query took too long")).toBeInTheDocument()
    expect(d.getByRole('button', { name: 'Create alert' })).toBeDisabled()
    await user.click(d.getByRole('button', { name: 'Retry' }))
    expect(await d.findByText('Breached on 1 of 3 days')).toBeInTheDocument()
    expect(d.getByRole('button', { name: 'Create alert' })).toBeEnabled()
  })

  it('stays open while the create runs, then closes on its answer', async () => {
    let answer!: (a: Alert) => void
    vi.spyOn(endpoints, 'createAlert').mockImplementation(() => new Promise((resolve) => (answer = resolve)))
    const user = userEvent.setup()
    renderList()
    const d = await toPreview(user)
    await d.findByText('Breached on 1 of 3 days')
    expect(d.getByRole('button', { name: 'Close' })).toBeInTheDocument()
    await user.click(d.getByRole('button', { name: 'Create alert' }))
    expect(d.queryByRole('button', { name: 'Close' })).toBeNull()
    await user.keyboard('{Escape}')
    expect(screen.getByRole('dialog', { name: 'New alert' })).toBeInTheDocument()
    expect(d.getByRole('heading', { name: 'Historical preview' })).toBeInTheDocument()

    live = [MADE]
    answer(MADE)
    await waitFor(() => expect(screen.getByTestId('where')).toHaveTextContent('/projects/1/alerts/42?range=7d'))
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('says nothing of the empty inputs after a Watch change, though they are visited and left', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    await user.selectOptions(d.getByLabelText('Watch'), 'conversion')
    await d.findAllByRole('option', { name: 'signup' })
    // Tab through the sentence as a keyboard user would, to More options.
    d.getByLabelText('Watch').focus()
    for (let i = 0; i < 5; i++) await user.tab()
    expect(d.getByRole('button', { name: 'More options' })).toHaveFocus()
    expect(screen.getByRole('dialog', { name: 'New alert' }).querySelector('[aria-invalid="true"]')).toBeNull()
    expect(d.queryByText(/to preview\.$/)).toBeNull()
    expect(d.getByRole('button', { name: 'Preview alert' })).toBeEnabled()
  })

  it('says what the rule lacks in one line only once Preview alert is clicked, sending nothing, and clears it as it is filled', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    await user.selectOptions(d.getByLabelText('Watch'), 'conversion')
    await d.findAllByRole('option', { name: 'signup' })
    await user.click(d.getByRole('button', { name: 'Preview alert' }))

    expect(endpoints.previewAlert).not.toHaveBeenCalled()
    expect(d.getByRole('heading', { name: 'Set the rule' })).toBeInTheDocument()
    const line = d.getByText('Pick both events and a threshold to preview.')
    expect(d.getAllByText(/to preview\.$/)).toHaveLength(1)
    const [from, to, value] = [d.getByLabelText('From event'), d.getByLabelText('To event'), d.getByLabelText('Threshold')]
    for (const c of [from, to, value]) {
      expect(c).toHaveAttribute('aria-invalid', 'true')
      expect(c).toHaveAttribute('aria-describedby', line.id)
    }
    // The first input missing takes the focus.
    expect(from).toHaveFocus()

    await user.selectOptions(from, 'signup')
    expect(from).not.toHaveAttribute('aria-invalid')
    expect(d.getByText('Pick an event and a threshold to preview.')).toBeInTheDocument()
    await user.selectOptions(to, 'paid')
    expect(d.getByText('Enter a threshold to preview.')).toBeInTheDocument()
    await user.type(value, '20')
    expect(value).not.toHaveAttribute('aria-invalid')
    expect(d.queryByText(/to preview\.$/)).toBeNull()

    // Enter previews it, as the button does.
    await user.type(value, '{Enter}')
    expect(await d.findByRole('heading', { name: 'Historical preview' })).toHaveFocus()
    expect(endpoints.previewAlert).toHaveBeenCalledTimes(1)
  })

  it('focuses the first input missing on each click, and starts another template clean', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    await d.findByRole('option', { name: 'signup' })
    await user.selectOptions(d.getByLabelText('Event'), 'signup')
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    expect(d.getByText('Enter a threshold to preview.')).toBeInTheDocument()
    expect(d.getByLabelText('Threshold')).toHaveFocus()
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    expect(d.getByLabelText('Threshold')).toHaveFocus()

    await user.selectOptions(d.getByLabelText('Watch'), 'no_events')
    expect(d.queryByText(/to preview\.$/)).toBeNull()
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    expect(d.getByText('Pick an event to preview.')).toBeInTheDocument()
    expect(d.getByLabelText('Event')).toHaveFocus()
    await user.clear(d.getByLabelText('Hours without an event'))
    expect(d.getByText('Pick an event and the hours to preview.')).toBeInTheDocument()
  })

  it('says a typed value that is no number once it is left, in one line, until it is one', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    const value = d.getByLabelText('Threshold')
    await user.type(value, 'abc')
    expect(d.queryByText('Enter the threshold as a number.')).toBeNull()
    expect(value).not.toHaveAttribute('aria-invalid')
    await user.tab()
    const line = d.getByText('Enter the threshold as a number.')
    expect(value).toHaveAttribute('aria-invalid', 'true')
    expect(value).toHaveAttribute('aria-describedby', line.id)
    // The event, left empty, still says nothing.
    expect(d.getByLabelText('Event')).not.toHaveAttribute('aria-invalid')
    await user.clear(value)
    await user.type(value, '5')
    expect(d.queryByText('Enter the threshold as a number.')).toBeNull()
    expect(value).not.toHaveAttribute('aria-invalid')
  })

  it('previews the new definition after Back, a change and Preview alert, reusing an unchanged one', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await toPreview(user)
    await d.findByText('Breached on 1 of 3 days')
    expect(endpoints.previewAlert).toHaveBeenCalledTimes(1)

    await user.click(d.getByRole('button', { name: 'Back' }))
    expect(d.getByRole('heading', { name: 'Set the rule' })).toHaveFocus()
    expect(d.getByLabelText('Event')).toHaveValue('signup')
    expect(d.getByLabelText('Threshold')).toHaveValue('5')
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    await d.findByText('Breached on 1 of 3 days')
    expect(d.getByRole('button', { name: 'Create alert' })).toBeEnabled()
    expect(endpoints.previewAlert).toHaveBeenCalledTimes(1)

    await user.click(d.getByRole('button', { name: 'Back' }))
    await user.selectOptions(d.getByLabelText('Event'), 'paid')
    let answer!: (p: AlertPreview) => void
    vi.mocked(endpoints.previewAlert).mockImplementation(() => new Promise((resolve) => (answer = resolve)))
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    await waitFor(() => expect(endpoints.previewAlert).toHaveBeenCalledTimes(2))
    expect(endpoints.previewAlert).toHaveBeenLastCalledWith(1, {
      template: 'event_count',
      fields: { event: 'paid' },
      condition: { type: 'threshold', op: 'below', value: 5 },
      window_days: 1,
    })
    // The old definition's answer does not let the new one be created.
    expect(d.getByRole('button', { name: 'Create alert' })).toBeDisabled()
    answer({ ...PREVIEW, fired: 0, days: PREVIEW.days.map((x) => ({ ...x, outcome: 'ok' })) })
    expect(await d.findByText('Breached on 0 of 3 days')).toBeInTheDocument()
    expect(d.getByRole('button', { name: 'Create alert' })).toBeEnabled()
    // Still the suggestion, so it follows the new definition.
    expect(shownName(d)).toBe('Count of paid below 5 a day')
  })

  it('keeps a typed name across Back and a change, showing the rule beside it', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await toPreview(user)
    const name = await editName(user, d)
    expect(name).toHaveFocus()
    expect(name).toHaveValue('Count of signup below 5 a day')
    await user.clear(name)
    await user.type(name, 'Signups')
    await user.click(d.getByRole('button', { name: 'Back' }))
    await user.selectOptions(d.getByLabelText('Event'), 'paid')
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    expect(d.getByLabelText('Name')).toHaveValue('Signups')
    expect(d.getByText('Count of paid below 5 a day')).toBeInTheDocument()
  })

  it('follows the rule in the name while Edit name is open but nothing was typed', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await toPreview(user)
    await editName(user, d)
    await user.click(d.getByRole('button', { name: 'Back' }))
    await user.clear(d.getByLabelText('Threshold'))
    await user.type(d.getByLabelText('Threshold'), '7')
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    expect(d.getByLabelText('Name')).toHaveValue('Count of signup below 7 a day')
  })

  it('opens a refused name with the message under it and keeps every value', async () => {
    vi.spyOn(endpoints, 'createAlert').mockRejectedValue(new ApiError(409, 'a live alert named Count of signup below 5 a day exists', 'conflict'))
    const user = userEvent.setup()
    renderList()
    const d = await toPreview(user)
    await d.findByText('Breached on 1 of 3 days')
    await user.click(d.getByRole('button', { name: 'Create alert' }))
    const msg = await d.findByText('a live alert named Count of signup below 5 a day exists')
    const name = d.getByLabelText('Name')
    expect(name).toHaveFocus()
    expect(name).toHaveAttribute('aria-invalid', 'true')
    expect(name.getAttribute('aria-describedby')).toBe(msg.id)
    expect(name).toHaveValue('Count of signup below 5 a day')
    expect(d.getByRole('heading', { name: 'Historical preview' })).toBeInTheDocument()
    expect(d.getByText('Breached on 1 of 3 days')).toBeInTheDocument()
    expect(toast.error).not.toHaveBeenCalled()
    expect(d.getByRole('button', { name: 'Create alert' })).toBeEnabled()

    // A new name clears it.
    await user.type(name, ' 2')
    expect(d.queryByText('a live alert named Count of signup below 5 a day exists')).toBeNull()

    await user.click(d.getByRole('button', { name: 'Back' }))
    expect(d.getByLabelText('Watch')).toHaveValue('event_count')
    expect(d.getByLabelText('Event')).toHaveValue('signup')
    expect(d.getByLabelText('Threshold')).toHaveValue('5')
  })

  it('drops a refused name once Back and a change give the new definition its own suggested name', async () => {
    vi.spyOn(endpoints, 'createAlert').mockRejectedValue(new ApiError(409, 'a live alert named Count of signup below 5 a day exists', 'conflict'))
    const user = userEvent.setup()
    renderList()
    const d = await toPreview(user)
    await d.findByText('Breached on 1 of 3 days')
    await user.click(d.getByRole('button', { name: 'Create alert' }))
    await d.findByText('a live alert named Count of signup below 5 a day exists')

    await user.click(d.getByRole('button', { name: 'Back' }))
    await user.selectOptions(d.getByLabelText('Event'), 'paid')
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    const name = d.getByLabelText('Name')
    expect(name).toHaveValue('Count of paid below 5 a day')
    expect(d.queryByText(/a live alert named/)).toBeNull()
    expect(name).not.toHaveAttribute('aria-invalid', 'true')
  })

  it('says any other refusal under the preview, until the name changes', async () => {
    vi.spyOn(endpoints, 'createAlert').mockRejectedValue(new ApiError(400, 'the event files could not be read', 'invalid'))
    const user = userEvent.setup()
    renderList()
    const d = await toPreview(user)
    await d.findByText('Breached on 1 of 3 days')
    await user.click(d.getByRole('button', { name: 'Create alert' }))
    expect(await d.findByRole('alert')).toHaveTextContent('the event files could not be read')
    expect(d.getByRole('heading', { name: 'Historical preview' })).toBeInTheDocument()
    await user.type(await editName(user, d), ' 2')
    expect(d.queryByRole('alert')).toBeNull()
  })

  it('refuses a name past 100 characters before sending it', async () => {
    const create = vi.spyOn(endpoints, 'createAlert').mockResolvedValue(MADE)
    const user = userEvent.setup()
    renderList()
    const d = await toPreview(user)
    await d.findByText('Breached on 1 of 3 days')
    const name = await editName(user, d)
    await user.clear(name)
    await user.paste('a'.repeat(101))
    const msg = d.getByText('At most 100 characters')
    expect(name).toHaveAttribute('aria-invalid', 'true')
    expect(name.getAttribute('aria-describedby')).toBe(msg.id)
    const button = d.getByRole('button', { name: 'Create alert' })
    expect(button).toBeDisabled()
    // Enter sends nothing either.
    await user.type(name, '{Enter}')
    expect(create).not.toHaveBeenCalled()

    await user.type(name, '{Backspace}')
    expect(d.queryByText('At most 100 characters')).toBeNull()
    expect(button).toBeEnabled()
  })

  it('toasts the events the project never sent', async () => {
    vi.spyOn(endpoints, 'createAlert').mockResolvedValue({
      ...MADE,
      warnings: ['`signup` has never been sent by this project; the alert reads no_data until it is'],
    })
    const user = userEvent.setup()
    renderList()
    const d = await toPreview(user)
    await d.findByText('Breached on 1 of 3 days')
    await user.click(d.getByRole('button', { name: 'Create alert' }))
    await waitFor(() => expect(toast).toHaveBeenCalledWith('Never sent yet: signup'))
    expect(toast.success).toHaveBeenCalledWith('Alert created')
  })

  it('creates an event_count alert on page views of a path when the project sent no product event', async () => {
    events = []
    const create = vi.spyOn(endpoints, 'createAlert').mockResolvedValue(MADE)
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    // Page path is offered only for page views.
    await user.click(d.getByRole('button', { name: 'More options' }))
    expect(d.queryByLabelText('Page path')).toBeNull()
    await user.selectOptions(d.getByLabelText('Event'), '$page_view')
    await user.type(d.getByLabelText('Page path'), '/pricing')
    await user.type(d.getByLabelText('Threshold'), '1')
    await user.click(d.getByRole('button', { name: 'More options' }))
    expect(d.getByText('/pricing')).toBeInTheDocument()
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    const body = { template: 'event_count', fields: { event: '$page_view', path: '/pricing' }, condition: { type: 'threshold', op: 'below', value: 1 }, window_days: 1 }
    expect(endpoints.previewAlert).toHaveBeenCalledWith(1, body)
    expect(shownName(d)).toBe('Count of $page_view on /pricing below 1 a day')
    await d.findByText('Breached on 1 of 3 days')
    await user.click(d.getByRole('button', { name: 'Create alert' }))
    await waitFor(() => expect(create).toHaveBeenCalledWith(1, { name: 'Count of $page_view on /pricing below 1 a day', ...body }))
  })

  it('sends a conversion threshold typed as 20 percent as 0.2, with its people and minimum volume', async () => {
    const create = vi.spyOn(endpoints, 'createAlert').mockResolvedValue(MADE)
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    await user.selectOptions(d.getByLabelText('Watch'), 'conversion')
    await d.findAllByRole('option', { name: 'signup' })
    await user.selectOptions(d.getByLabelText('From event'), 'signup')
    await user.selectOptions(d.getByLabelText('To event'), 'paid')
    await user.type(d.getByLabelText('Threshold'), '20')
    expect(d.getByRole('group', { name: 'Rule' })).toHaveTextContent('% over 7 days.')
    await user.click(d.getByRole('button', { name: 'More options' }))
    await user.selectOptions(d.getByLabelText('People'), 'user')
    expect(d.getByText('Skip checks with fewer than this many people at the first step. 0 turns this off.')).toBeInTheDocument()
    await user.clear(d.getByLabelText('Minimum volume'))
    await user.type(d.getByLabelText('Minimum volume'), '25')
    await user.click(d.getByRole('button', { name: 'More options' }))
    expect(d.getByText('Signed-in users · minimum 25')).toBeInTheDocument()
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    const body = {
      template: 'conversion',
      fields: { from_event: 'signup', to_event: 'paid', people: 'user' },
      condition: { type: 'threshold', op: 'below', value: 0.2 },
      window_days: 7,
      min_volume: 25,
    }
    expect(endpoints.previewAlert).toHaveBeenCalledWith(1, body)
    await d.findByText('Breached on 1 of 3 days')
    await user.click(d.getByRole('button', { name: 'Create alert' }))
    await waitFor(() =>
      expect(create).toHaveBeenCalledWith(1, { name: 'Conversion from signup to paid (signed-in users) below 20% over 7 days', ...body })
    )
  })

  it('makes a change rule from the one condition selector, compared with the days before', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    await d.findByRole('option', { name: 'signup' })
    await user.selectOptions(d.getByLabelText('Event'), 'signup')
    await user.selectOptions(d.getByLabelText('Condition'), 'drop')
    expect(d.queryByLabelText('Threshold')).toBeNull()
    expect(d.getByLabelText('Percent')).toHaveValue('30')
    expect(d.getByLabelText('Compared with')).toHaveDisplayValue('the previous day')
    await user.selectOptions(d.getByLabelText('Compared with'), 'week_ago')
    await user.click(d.getByRole('button', { name: 'More options' }))
    await user.clear(d.getByLabelText('Window'))
    await user.type(d.getByLabelText('Window'), '7')
    expect(d.getByLabelText('Compared with')).toHaveDisplayValue('the same 7 days a week earlier')
    expect(d.getByText('Applies to the comparison period. 0 turns this off.')).toBeInTheDocument()
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    expect(endpoints.previewAlert).toHaveBeenCalledWith(1, {
      template: 'event_count',
      fields: { event: 'signup' },
      condition: { type: 'change', direction: 'drop', percent: 30, against: 'week_ago' },
      window_days: 7,
      min_volume: 0,
    })
  })

  it('says a wrong window under it once it is left, and keeps More options open while it is wrong', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    await user.click(d.getByRole('button', { name: 'More options' }))
    await user.clear(d.getByLabelText('Window'))
    await user.type(d.getByLabelText('Window'), '31')
    expect(d.queryByText('Enter a whole number of days from 1 to 30.')).toBeNull()
    // Leaving it for the toggle says why, and the close is ignored.
    await user.click(d.getByRole('button', { name: 'More options' }))
    expect(d.getByText('Enter a whole number of days from 1 to 30.')).toBeInTheDocument()
    expect(d.getByRole('button', { name: 'More options' })).toHaveAttribute('aria-expanded', 'true')
    expect(d.getByLabelText('Window')).toHaveAttribute('aria-invalid', 'true')
  })

  it('opens More options when Preview alert finds an error inside, saying it under its field and focusing it', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    await d.findByRole('option', { name: 'signup' })
    await user.selectOptions(d.getByLabelText('Event'), 'signup')
    await user.type(d.getByLabelText('Threshold'), '5')
    const toggle = d.getByRole('button', { name: 'More options' })
    await user.click(toggle)
    // Emptied and left, which says nothing yet, so More options closes.
    await user.clear(d.getByLabelText('Window'))
    await user.tab()
    expect(d.getByLabelText('Window')).not.toHaveAttribute('aria-invalid')
    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'false')

    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    expect(endpoints.previewAlert).not.toHaveBeenCalled()
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    const window = d.getByLabelText('Window')
    expect(window).toHaveFocus()
    expect(document.getElementById(window.getAttribute('aria-describedby')!)).toHaveTextContent('Enter a whole number of days from 1 to 30.')
    // Nothing under the sentence: its inputs are fine.
    expect(d.queryByText(/to preview\.$/)).toBeNull()
  })

  it('asks no_events for hours and an event alone, with no condition, window or More options', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    await user.selectOptions(d.getByLabelText('Watch'), 'no_events')
    expect(d.getByRole('group', { name: 'Rule' })).toHaveTextContent('Alert me when more than hours pass without a')
    expect(d.getByLabelText('Hours without an event')).toHaveValue('6')
    expect(d.getByText('Checked hourly using the time events reach the server.')).toBeInTheDocument()
    expect(d.queryByLabelText('Condition')).toBeNull()
    expect(d.queryByLabelText('Threshold')).toBeNull()
    expect(d.queryByRole('button', { name: 'More options' })).toBeNull()
    await d.findByRole('option', { name: 'signup' })
    await user.selectOptions(d.getByLabelText('Event'), 'signup')
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    expect(endpoints.previewAlert).toHaveBeenCalledWith(1, { template: 'no_events', fields: { event: 'signup' }, condition: { type: 'silence', hours: 6 } })
    expect(shownName(d)).toBe('No signup for 6 hours')
  })

  it("says a silence preview's gaps against the hours typed", async () => {
    vi.mocked(endpoints.previewAlert).mockResolvedValue({ days: [], gaps: [{ from: '2026-11-10T02:00:00Z', to: '2026-11-11T02:00:00Z', hours: 24 }], fired: 1 })
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    await user.selectOptions(d.getByLabelText('Watch'), 'no_events')
    await d.findByRole('option', { name: 'signup' })
    await user.selectOptions(d.getByLabelText('Event'), 'signup')
    await user.clear(d.getByLabelText('Hours without an event'))
    await user.type(d.getByLabelText('Hours without an event'), '12')
    await user.click(d.getByRole('button', { name: 'Preview alert' }))
    expect(await d.findByText('1 gap longer than 12 hours in the last 30 days')).toBeInTheDocument()
  })

  it('starts another template from its blank when Watch changes', async () => {
    const user = userEvent.setup()
    renderList()
    const d = await open(user)
    await d.findByRole('option', { name: 'signup' })
    await user.selectOptions(d.getByLabelText('Event'), 'signup')
    await user.type(d.getByLabelText('Threshold'), '5')
    await user.selectOptions(d.getByLabelText('Watch'), 'conversion')
    expect(d.getByLabelText('From event')).toHaveValue('')
    expect(d.getByLabelText('Threshold')).toHaveValue('')
    expect(d.getByLabelText('Threshold')).toHaveAttribute('placeholder', '20')
    await user.click(d.getByRole('button', { name: 'More options' }))
    expect(d.getByLabelText('Window')).toHaveValue('7')
    await user.selectOptions(d.getByLabelText('Watch'), 'event_count')
    expect(d.getByLabelText('Event')).toHaveValue('')
  })

  it('discards what was entered when closed', async () => {
    const user = userEvent.setup()
    renderList()
    let d = await open(user)
    await user.selectOptions(d.getByLabelText('Watch'), 'conversion')
    await user.click(d.getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    d = await open(user)
    expect(d.getByLabelText('Watch')).toHaveValue('event_count')
  })

  it('keeps New alert from a project at its live-alert limit, saying why', async () => {
    vi.mocked(endpoints.alerts).mockResolvedValue({ max_live: 2, alerts: [alert({ id: 3, name: 'A' }), alert({ id: 4, name: 'B' })] })
    const user = userEvent.setup()
    renderList()
    const button = await screen.findByRole('button', { name: 'New alert' })
    expect(button).toHaveAttribute('aria-disabled', 'true')
    await user.hover(button)
    expect(await screen.findByRole('tooltip')).toHaveTextContent('A project holds at most 2 live alerts')
    await user.click(button)
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('offers no New alert on an archived project', async () => {
    renderList({ projectArchived: true })
    const empty = await screen.findByRole('region', { name: 'No alerts yet' })
    expect(empty).toHaveTextContent('An archived project takes no new alerts: restore it to create one.')
    expect(screen.queryByRole('button', { name: 'New alert' })).toBeNull()
  })

  it('offers no New alert in the Archived list', async () => {
    vi.mocked(endpoints.alerts).mockResolvedValue({ max_live: 100, alerts: [alert({ id: 3, archived_at: '2026-11-20T10:00:00Z' })] })
    renderList({ path: '/projects/1/alerts?show=archived' })
    await screen.findByRole('list', { name: 'Alerts' })
    expect(screen.queryByRole('button', { name: 'New alert' })).toBeNull()
  })
})
