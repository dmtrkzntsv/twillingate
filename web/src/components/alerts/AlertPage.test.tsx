import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { toast } from 'sonner'
import { ApiError, endpoints, type Project } from '@/lib/api'
import { alert, brokenAlert, serveAlerts } from '@/test/alerts'
import { alertsQuery } from '@/lib/queries'
import { renderWithProviders, testClient } from '@/test/render'
import AlertPage from './AlertPage'

vi.mock('sonner', () => ({ toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn() }) }))

const project: Project = { project_id: 1, name: 'shop', allowed_origins: [] }

beforeEach(() => {
  vi.restoreAllMocks()
  vi.mocked(toast).mockClear()
  // The backtest (and a template alert's event list) read on their own: answered empty.
  vi.spyOn(endpoints, 'previewAlert').mockResolvedValue({ days: [], gaps: [], fired: 0 })
  vi.spyOn(endpoints, 'eventNames').mockResolvedValue({ events: [] })
  vi.spyOn(endpoints, 'dashboards').mockResolvedValue({ timezone: 'UTC' } as Awaited<ReturnType<typeof endpoints.dashboards>>)
})

function renderPage(alertId: string) {
  return renderWithProviders(
    <MemoryRouter initialEntries={[`/projects/1/alerts/${alertId}?range=7d`]}>
      <AlertPage project={project} alertId={alertId} />
    </MemoryRouter>
  )
}

const status = () => within(screen.getByRole('region', { name: 'Status' }))
const meta = () => screen.getByTestId('alert-meta')
/** The rule's sentence, its condition in bold. */
const sentence = () => screen.getByRole('region', { name: 'Rule' }).querySelector('p')!

describe('AlertPage', () => {
  it('finds a live alert and shows its name, actions and status card: state, value, rule, days read, when checked, Check now', async () => {
    const checked = new Date(Date.now() - 3 * 3_600_000).toISOString()
    const a = alert({ id: 7, name: 'Signups', window_days: 7, last_day: '2026-11-24', last_value_text: '120', last_evaluated_at: checked })
    const { spy } = serveAlerts([alert({ id: 3, name: 'Other' }), a])
    renderPage('7')
    expect(await screen.findByRole('heading', { level: 2, name: 'Signups' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Edit alert' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'More actions' })).toBeInTheDocument()
    expect(status().getByText('OK')).toBeInTheDocument()
    expect(status().getByTestId('alert-value')).toHaveTextContent('120')
    expect(sentence()).toHaveTextContent('Alert when the count of a stat query is below 50 over 7 days.')
    expect(within(sentence()).getByText('below 50').tagName).toBe('STRONG')
    expect(meta()).toHaveTextContent('Nov 18–24 UTC · Checked 3 h ago')
    // One fact a line, the separator said only to screen readers, with Check now beside them.
    expect([...meta().children].map((c) => c.firstChild?.textContent)).toEqual(['Nov 18–24 UTC', 'Checked 3 h ago'])
    expect(status().getByRole('button', { name: 'Check now' })).toBeInTheDocument()
    // The live list had it: the archived one is not asked for.
    expect(spy).toHaveBeenCalledWith(1, false)
    expect(spy).not.toHaveBeenCalledWith(1, true)
  })

  it("shows an agent-made alert's query under View query, closed until asked", async () => {
    const a = alert({ id: 7 })
    serveAlerts([a])
    const user = userEvent.setup()
    renderPage('7')
    const rule = await screen.findByRole('region', { name: 'Rule' })
    const view = within(rule).getByRole('button', { name: 'View query' })
    expect(view).toHaveAttribute('aria-expanded', 'false')
    expect(rule.querySelector('pre')).toBeNull()
    await user.click(view)
    expect(view).toHaveAttribute('aria-expanded', 'true')
    expect(rule.querySelector('pre')?.textContent).toBe(JSON.stringify(a.query, null, 2))
  })

  it('finds an archived alert the live list lacks: Restore alone, the archive date, the rule and the checks, no backtest', async () => {
    serveAlerts([alert({ id: 3, name: 'Other' })], [alert({ id: 7, name: 'Old signups', archived_at: '2026-11-20T10:00:00Z' })])
    renderPage('7')
    expect(await screen.findByRole('heading', { level: 2, name: 'Old signups' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Restore' })).toBeInTheDocument()
    for (const name of ['Check now', 'Edit alert', 'More actions', 'Backtest']) expect(screen.queryByRole('button', { name })).toBeNull()
    expect(meta()).toHaveTextContent('Archived Nov 20, 2026')
    expect(sentence()).toHaveTextContent('Alert when the count of a stat query is below 50 a day.')
    expect(screen.getByRole('region', { name: 'Recent checks' })).toBeInTheDocument()
  })

  it('says no alert is there when neither list has it, with a way to the alerts', async () => {
    serveAlerts([alert({ id: 3 })], [alert({ id: 4, archived_at: '2026-11-20T10:00:00Z' })])
    renderPage('12')
    expect(await screen.findByRole('heading', { name: 'No alert at this address' })).toBeInTheDocument()
    expect(screen.getByText('It may have been purged after it was archived, or the link may be wrong.')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Go to the alerts' })).toHaveAttribute('href', '/projects/1/alerts?range=7d')
  })

  it('says no alert is there at once for an address that is not an id', () => {
    const { spy } = serveAlerts([alert({ id: 3 })])
    renderPage('abc')
    expect(screen.getByRole('heading', { name: 'No alert at this address' })).toBeInTheDocument()
    expect(spy).not.toHaveBeenCalled()
  })

  it('shows a broken alert: its name, Broken, the reason and the stored query', async () => {
    const query = { type: 'funnel', steps: [{ event: 'checkout' }, { event: 'paid' }] }
    serveAlerts([brokenAlert({ id: 9, query })])
    renderPage('9')
    const user = userEvent.setup()
    expect(await screen.findByRole('heading', { level: 2, name: 'Old funnel' })).toBeInTheDocument()
    expect(status().getByText('Broken')).toBeInTheDocument()
    expect(status().getByText('A rule renamed checkout to purchase')).toBeInTheDocument()
    const rule = screen.getByRole('region', { name: 'Rule' })
    expect(within(rule).getByText('A definition that no longer holds')).toBeInTheDocument()
    await user.click(within(rule).getByRole('button', { name: 'View query' }))
    expect(rule.querySelector('pre')?.textContent).toBe(JSON.stringify(query, null, 2))
    // No window to read days from, and no backtest to run.
    expect(meta()).not.toHaveTextContent('UTC')
    expect(screen.queryByRole('button', { name: 'Backtest' })).toBeNull()
  })

  it('shows a broken alert made from a template as broken, with its stored query, not the template line', async () => {
    const query = { type: 'stat', event: 'checkout', metric: 'count' }
    serveAlerts([brokenAlert({ id: 9, query, template: 'event_count', fields: { event: 'checkout' } })])
    const user = userEvent.setup()
    renderPage('9')
    const rule = await screen.findByRole('region', { name: 'Rule' })
    expect(within(rule).getByText('A definition that no longer holds')).toBeInTheDocument()
    expect(within(rule).queryByText(/checkout/)).toBeNull()
    await user.click(within(rule).getByRole('button', { name: 'View query' }))
    expect(rule.querySelector('pre')?.textContent).toBe(JSON.stringify(query, null, 2))
  })

  it("shows a broken alert's history, with the error that broke it", async () => {
    serveAlerts([brokenAlert({ id: 9 })])
    const history = vi.spyOn(endpoints, 'alertHistory').mockResolvedValue({
      evaluations: [{ id: 1, at: '2026-11-25T06:00:00Z', from: '', to: '', value: 4.5, compare: null, volume: null, outcome: 'broken', error: 'unknown event purchase' }],
    })
    renderPage('9')
    const region = await screen.findByRole('region', { name: 'Recent checks' })
    expect(history).toHaveBeenCalledWith(1, 9, undefined)
    expect(await within(region).findByText('unknown event purchase')).toBeInTheDocument()
    expect(within(region).getByText('4.5')).toBeInTheDocument()
  })

  it("shows a no-data alert's reason in its card, and no reason for an ok one", async () => {
    serveAlerts([alert({ id: 7, state: 'no_data', reason: 'Under the minimum volume', last_value: null, last_value_text: '—' }), alert({ id: 8, name: 'Fine', reason: 'stale' })])
    const { unmount } = renderPage('7')
    expect(await screen.findByText('Under the minimum volume')).toBeInTheDocument()
    expect(status().getByText('No data')).toBeInTheDocument()
    expect(status().queryByTestId('alert-value')).toBeNull()
    unmount()
    renderPage('8')
    await screen.findByRole('heading', { level: 2, name: 'Fine' })
    expect(screen.queryByText('stale')).toBeNull()
  })

  it("shows a silence alert's event age at its last check, its filters as its query, and no days", async () => {
    const where = [{ field: 'event', op: 'eq', value: 'signup' }]
    const checked = new Date(Date.now() - 21 * 60_000).toISOString()
    serveAlerts([
      alert({ id: 7, kind: 'silence', unit: 'hours', where, condition: { type: 'silence', hours: 6 }, last_day: '', last_value: 7.4, last_value_text: 'last event 7h ago', last_evaluated_at: checked }),
    ])
    const user = userEvent.setup()
    renderPage('7')
    expect(await screen.findByText('Event age at last check')).toBeInTheDocument()
    expect(status().getByTestId('alert-value')).toHaveTextContent(/^7 h$/)
    expect(meta()).toHaveTextContent(/^Checked 21 min ago$/)
    const rule = screen.getByRole('region', { name: 'Rule' })
    expect(sentence()).toHaveTextContent('Alert when more than 6 hours pass without an event matching the filters.')
    expect(within(sentence()).getByText('more than 6 hours').tagName).toBe('STRONG')
    await user.click(within(rule).getByRole('button', { name: 'View query' }))
    expect(rule.querySelector('pre')?.textContent).toBe(JSON.stringify(where, null, 2))
  })

  it("says a silence alert's latest event was less than a minute old, never a negative age", async () => {
    serveAlerts([alert({ id: 7, kind: 'silence', unit: 'hours', where: [], condition: { type: 'silence', hours: 6 }, last_day: '', last_value: -9.3 })])
    renderPage('7')
    expect(await screen.findByText('Event age at last check')).toBeInTheDocument()
    expect(status().getByTestId('alert-value')).toHaveTextContent(/^<1 min$/)
  })

  it('says when a silence alert had seen no matching event at its last check', async () => {
    serveAlerts([alert({ id: 7, kind: 'silence', unit: 'hours', where: [], condition: { type: 'silence', hours: 6 }, last_day: '', last_value: null, last_evaluated_at: new Date().toISOString() })])
    renderPage('7')
    expect(await screen.findByText('No matching event seen')).toBeInTheDocument()
    expect(status().queryByTestId('alert-value')).toBeNull()
  })

  it.each([
    ['paused', 'Not checked while paused'],
    ['snoozed', 'Not checked while snoozed'],
  ] as const)("says a %s silence alert was not checked, with no event age (a pause or a snooze resets it)", async (state, said) => {
    serveAlerts([
      alert({ id: 7, kind: 'silence', unit: 'hours', where: [], condition: { type: 'silence', hours: 6 }, state, paused: state === 'paused', last_day: '', last_value: null, last_evaluated_at: '' }),
    ])
    renderPage('7')
    expect(await screen.findByText(said)).toBeInTheDocument()
    expect(status().queryByText('Event age at last check')).toBeNull()
    expect(status().queryByText('No matching event seen')).toBeNull()
  })

  it('shows the rule of a template alert, without its query', async () => {
    serveAlerts([alert({ id: 7, template: 'event_count', fields: { event: 'signup' } })])
    renderPage('7')
    const rule = await screen.findByRole('region', { name: 'Rule' })
    expect(sentence()).toHaveTextContent('Alert when the count of signup is below 50 a day.')
    expect(within(rule).queryByRole('button', { name: 'View query' })).toBeNull()
  })

  it("says what a conversion's minimum volume does under its rule", async () => {
    serveAlerts([
      alert({
        id: 7,
        kind: 'funnel',
        unit: 'fraction',
        read: { step: '2', from: 'start' },
        template: 'conversion',
        fields: { from_event: 'signup', to_event: 'paid' },
        condition: { type: 'threshold', op: 'below', value: 0.5 },
        window_days: 7,
        min_volume: 25,
      }),
    ])
    renderPage('7')
    const rule = await screen.findByRole('region', { name: 'Rule' })
    expect(within(rule).getByText('Fewer than 25 visitors at signup gives a No data result.')).toBeInTheDocument()
  })

  it('draws the recent values beside the value, hidden from screen readers, with the threshold and a caption', async () => {
    const recent = [0.161, 0.19, 0.193].map((value, i) => ({ at: new Date(Date.now() - i * 86_400_000).toISOString(), value, outcome: 'breached' as const }))
    serveAlerts([
      alert({ id: 7, kind: 'funnel', unit: 'fraction', read: { step: '2', from: 'start' }, condition: { type: 'threshold', op: 'below', value: 0.5 }, state: 'breached', last_value: 0.161, last_value_text: '16.1%', recent }),
    ])
    renderPage('7')
    await screen.findByRole('region', { name: 'Status' })
    const trend = screen.getByRole('region', { name: 'Status' }).querySelector('[data-trend]')!
    expect(trend).toHaveAttribute('aria-hidden', 'true')
    expect(trend).toHaveTextContent('Last 3 checks')
    expect(trend.querySelector('circle[data-latest][data-breached]')).not.toBeNull()
    expect(trend.querySelectorAll('circle[data-latest]')).toHaveLength(1)
    expect(trend).toHaveTextContent('50% threshold')
  })

  it('draws no recent values for a silence alert, nor for one waiting for its check', async () => {
    const recent = [1, 2, 3].map((value, i) => ({ at: new Date(Date.now() - i * 3_600_000).toISOString(), value, outcome: 'ok' as const }))
    serveAlerts([
      alert({ id: 7, kind: 'silence', unit: 'hours', where: [], condition: { type: 'silence', hours: 6 }, last_day: '', last_value: 1, recent }),
      alert({ id: 8, name: 'New', state: 'pending', last_value: null, recent }),
    ])
    const { unmount } = renderPage('7')
    await screen.findByText('Event age at last check')
    expect(document.querySelector('[data-trend]')).toBeNull()
    unmount()
    renderPage('8')
    await screen.findByText('Waiting for a check')
    expect(document.querySelector('[data-trend]')).toBeNull()
  })

  it('keeps the last reading while a check is requested (Check now clears only the check time)', async () => {
    const pending = { check_pending: true, check_requested_at: '2026-11-26T10:00:00Z', last_evaluated_at: '' }
    const change = { condition: { type: 'change' as const, direction: 'drop' as const, percent: 30, against: 'previous' as const }, last_value: 1240, last_value_text: '1,240' }
    serveAlerts([
      alert({ id: 7, kind: 'silence', unit: 'hours', where: [], condition: { type: 'silence', hours: 6 }, last_day: '', last_value: 3600, ...pending }),
      alert({ id: 8, ...change, ...pending }),
    ])
    vi.spyOn(endpoints, 'alertHistory').mockResolvedValue({
      evaluations: [{ id: 2, at: '2026-11-25T06:00:00Z', from: '2026-11-24', to: '2026-11-24', value: 1240, compare: 1500, volume: 1500, outcome: 'ok', error: '' }],
    })
    const { unmount } = renderPage('7')
    expect(await screen.findByText('Event age at last check')).toBeInTheDocument()
    expect(status().queryByText('Waiting for a check')).toBeNull()
    expect(meta()).toHaveTextContent('Checking…')
    unmount()
    renderPage('8')
    expect(await screen.findByText('vs 1,500 the previous day')).toBeInTheDocument()
    expect(status().getByTestId('alert-value')).toHaveTextContent('1,240')
    expect(meta()).toHaveTextContent('Checking…')
  })

  it('says a new alert waits for a check', async () => {
    serveAlerts([alert({ id: 7, state: 'pending', last_value: null, last_value_text: '—', last_evaluated_at: '', last_day: '' })])
    renderPage('7')
    expect(await screen.findByText('Waiting for a check')).toBeInTheDocument()
    expect(status().getByText('Pending')).toBeInTheDocument()
    expect(meta()).toBeEmptyDOMElement()
  })

  it("shows a change rule's comparison from the check that gave its value, and none from a failed one", async () => {
    const change = { condition: { type: 'change' as const, direction: 'drop' as const, percent: 30, against: 'previous' as const }, last_value: 1240, last_value_text: '1,240' }
    serveAlerts([alert({ id: 7, ...change, last_evaluated_at: '2026-11-25T06:00:00Z' }), alert({ id: 8, ...change, last_evaluated_at: '2026-11-26T06:00:00Z' })])
    vi.spyOn(endpoints, 'alertHistory').mockImplementation(async (_p, id) => ({
      evaluations:
        id === 7
          ? [{ id: 2, at: '2026-11-25T06:00:00Z', from: '2026-11-24', to: '2026-11-24', value: 1240, compare: 1500, volume: 1500, outcome: 'ok', error: '' }]
          : [{ id: 3, at: '2026-11-26T06:00:00Z', from: '2026-11-25', to: '2026-11-25', value: null, compare: 1500, volume: null, outcome: 'error', error: 'timed out' }],
    }))
    const { unmount } = renderPage('7')
    expect(await screen.findByText('vs 1,500 the previous day')).toBeInTheDocument()
    unmount()
    renderPage('8')
    expect(await screen.findByText('timed out')).toBeInTheDocument()
    expect(screen.queryByText(/^vs /)).toBeNull()
  })

  it('reads the backtest only once it is opened', async () => {
    serveAlerts([alert({ id: 7 })])
    const preview = vi.mocked(endpoints.previewAlert).mockResolvedValue({ days: [{ day: '2026-11-24', value: 3, compare: null, volume: null, outcome: 'breached' }], gaps: [], fired: 1 })
    const user = userEvent.setup()
    renderPage('7')
    const backtest = await screen.findByRole('button', { name: 'Backtest' })
    expect(backtest).toHaveAttribute('aria-expanded', 'false')
    await new Promise((r) => setTimeout(r, 20))
    expect(preview).not.toHaveBeenCalled()
    await user.click(backtest)
    expect(await screen.findByText('Breached on 1 of 1 days')).toBeInTheDocument()
    expect(preview).toHaveBeenCalledWith(1, { id: 7 })
  })

  it('shows the latest three checks, then all of them with Show all checks', async () => {
    serveAlerts([alert({ id: 7 })])
    vi.spyOn(endpoints, 'alertHistory').mockResolvedValue({
      evaluations: [5, 4, 3, 2, 1].map((n) => ({ id: n, at: `2026-11-2${n}T06:00:00Z`, from: '', to: '', value: n * 10, compare: null, volume: null, outcome: 'ok' as const, error: '' })),
    })
    const user = userEvent.setup()
    renderPage('7')
    const region = await screen.findByRole('region', { name: 'Recent checks' })
    await within(region).findByText('50')
    expect(within(region).getAllByRole('row')).toHaveLength(4)
    await user.click(within(region).getByRole('button', { name: 'Show all checks' }))
    expect(within(region).getAllByRole('row')).toHaveLength(6)
  })

  it('says why the alerts did not load, with Retry', async () => {
    vi.spyOn(endpoints, 'alerts').mockRejectedValue(new ApiError(500, 'boom', 'internal'))
    renderPage('7')
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't load the alert. boom")
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
  })

  it('says why the alerts did not load, with Retry, when the lists it had lack the alert and reading them afresh failed', async () => {
    const client = testClient()
    client.setQueryData(alertsQuery(1, false).queryKey, { max_live: 50, alerts: [alert({ id: 3 })] })
    client.setQueryData(alertsQuery(1, true).queryKey, { max_live: 50, alerts: [] })
    vi.spyOn(endpoints, 'alerts').mockRejectedValue(new ApiError(500, 'boom', 'internal'))
    renderWithProviders(
      <MemoryRouter initialEntries={['/projects/1/alerts/7']}>
        <AlertPage project={project} alertId="7" />
      </MemoryRouter>,
      client
    )
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't load the alert. boom")
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'No alert at this address' })).toBeNull()
  })

  it('polls every 2 s while a check it did not ask for is pending, then stops, without a toast', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const { lists, spy } = serveAlerts([alert({ id: 7, check_pending: true })])
      renderPage('7')
      const button = await screen.findByRole('button', { name: 'Checking…' })
      expect(button).toHaveAttribute('aria-disabled', 'true')
      const before = spy.mock.calls.length
      await vi.advanceTimersByTimeAsync(2_100)
      expect(spy.mock.calls.length).toBe(before + 1)
      await vi.advanceTimersByTimeAsync(2_000)
      expect(spy.mock.calls.length).toBe(before + 2)
      lists.live = [alert({ id: 7, state: 'breached' })]
      await vi.advanceTimersByTimeAsync(2_000)
      expect(await screen.findByRole('button', { name: 'Check now' })).not.toHaveAttribute('aria-disabled')
      const settled = spy.mock.calls.length
      await vi.advanceTimersByTimeAsync(6_000)
      expect(spy.mock.calls.length).toBe(settled)
      expect(toast).not.toHaveBeenCalled()
    } finally {
      vi.useRealTimers()
    }
  })

  it('reads the list again when a snooze left open ends, and shows the server state then', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const until = new Date(Date.now() + 60_000).toISOString()
      const { lists, spy } = serveAlerts([alert({ id: 7, state: 'snoozed', snoozed_until: until })])
      renderPage('7')
      const button = await screen.findByRole('button', { name: 'Check now' })
      expect(button).toHaveAttribute('aria-disabled', 'true')
      const before = spy.mock.calls.length
      lists.live = [alert({ id: 7, state: 'ok', snoozed_until: '' })]
      await vi.advanceTimersByTimeAsync(30_000)
      expect(spy.mock.calls.length).toBe(before)
      await vi.advanceTimersByTimeAsync(32_000)
      expect(spy.mock.calls.length).toBe(before + 1)
      expect(await screen.findByRole('button', { name: 'Check now' })).not.toHaveAttribute('aria-disabled')
      expect(screen.queryByText(/Snoozed until/)).toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('waits out a snooze longer than setTimeout can count in steps, never asking it for more than it takes', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      const timeout = vi.spyOn(globalThis, 'setTimeout')
      const until = new Date(Date.now() + 30 * 86_400_000).toISOString()
      serveAlerts([alert({ id: 7, state: 'snoozed', snoozed_until: until })])
      renderPage('7')
      await screen.findByRole('button', { name: 'Check now' })
      const delays = timeout.mock.calls.map((c) => Number(c[1] ?? 0))
      expect(delays).toContain(2_147_483_647)
      expect(Math.max(...delays)).toBe(2_147_483_647)
    } finally {
      vi.useRealTimers()
    }
  })
})
