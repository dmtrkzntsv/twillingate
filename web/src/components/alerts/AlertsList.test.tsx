import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { TooltipProvider } from '@/components/ui/tooltip'
import { MemoryRouter, Route, Routes } from 'react-router'
import { ApiError, endpoints } from '@/lib/api'
import { alert, brokenAlert } from '@/test/alerts'
import { renderWithProviders } from '@/test/render'
import AlertsList from './AlertsList'

beforeEach(() => {
  vi.restoreAllMocks()
})

function renderList(path = '/projects/1/alerts') {
  return renderWithProviders(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/projects/:id/alerts" element={<AlertsList projectId={1} />} />
      </Routes>
    </MemoryRouter>
  )
}

describe('AlertsList', () => {
  it('lists the alerts as the server sends them, each a link to its page keeping the range', async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({
      max_live: 50,
      alerts: [
        alert({ id: 3, name: 'Conversion', unit: 'fraction', condition: { type: 'threshold', op: 'below', value: 0.03 }, window_days: 7, state: 'breached', last_value_text: '2.1%' }),
        alert({ id: 5, name: 'Signups', condition: { type: 'change', direction: 'drop', percent: 30, against: 'previous' }, window_days: 7, last_value_text: '1,240' }),
      ],
    })
    renderList('/projects/1/alerts?range=7d&x=1')
    const list = await screen.findByRole('list', { name: 'Alerts' })
    const links = within(list).getAllByRole('link')
    expect(links.map((l) => l.getAttribute('href'))).toEqual(['/projects/1/alerts/3?range=7d', '/projects/1/alerts/5?range=7d'])
    expect(links[0]).toHaveAccessibleName(/^Conversion/)
    expect(links[1]).toHaveAccessibleName(/^Signups/)
    expect(within(links[0]).getByText('below 3% over 7 days')).toBeInTheDocument()
    expect(within(links[0]).getByText('2.1%')).toBeInTheDocument()
    expect(within(links[0]).getByText('Breached')).toBeInTheDocument()
    expect(within(links[1]).getByText('drops ≥30% vs the 7 days before')).toBeInTheDocument()
    expect(within(links[1]).getByText('1,240')).toBeInTheDocument()
    expect(within(links[1]).getByText('OK')).toBeInTheDocument()
    expect(endpoints.alerts).toHaveBeenCalledWith(1, false)
  })

  it('heads the list with Alerts and New alert in one row, and each row with its value, sparkline and state in the header\'s columns', async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({
      max_live: 50,
      alerts: [alert({ id: 3, name: 'Quiet', state: 'snoozed', snoozed_until: '2026-12-01T21:48:00Z' })],
    })
    renderList()
    const button = await screen.findByRole('button', { name: 'New alert' })
    expect(screen.getByRole('heading', { level: 2, name: 'Alerts' }).parentElement).toContainElement(button)
    const link = screen.getByRole('link', { name: /^Quiet/ })
    const columns = link.lastElementChild!
    expect(columns).toHaveClass('lg:grid', 'lg:grid-cols-[7rem_5.5rem_9rem]')
    // The sparkline's cell is there with no line to draw (one check or none), so the state stays in its column.
    expect(columns.children).toHaveLength(3)
    expect(columns.children[1]).toHaveAttribute('data-sparkline')
    // The header names the same columns, from lg, outside the list the links are read from.
    const header = screen.getByText('Last value').parentElement!
    expect(header).toHaveClass('grid', 'lg:grid-cols-[7rem_5.5rem_9rem]')
    expect([...header.children].map((c) => c.textContent)).toEqual(['Last value', 'Recent checks', 'Status'])
    expect(header.closest('[aria-hidden]')).toHaveClass('hidden', 'lg:flex')
    expect(screen.getByRole('list', { name: 'Alerts' })).not.toContainElement(header)
    // Room between the columns, and more before the first, the same in the header and the rows so the headings stay over their figures.
    expect(header).toHaveClass('lg:gap-x-8')
    expect(columns).toHaveClass('lg:gap-x-8')
    expect(header.parentElement).toHaveClass('lg:gap-x-10')
    expect(link).toHaveClass('lg:gap-x-10')
    // From sm, where the figures sit in a row at the right, some room too; a phone keeps its tight grid.
    expect(link).toHaveClass('gap-x-3', 'sm:gap-x-6')
    expect(columns).toHaveClass('sm:gap-5')
    // The state alone in its badge at every width; the snooze's end on a muted line of its own (under the name's column on a phone, under the badge from sm).
    const badge = within(link).getByText('Snoozed')
    expect(badge).toHaveTextContent(/^Snoozed$/)
    expect(within(link).getByText(/^until /, { selector: '.sm\\:hidden' })).toHaveClass('first-letter:uppercase')
    expect(within(link).getByText(/^until /, { selector: '.sm\\:block' })).toHaveClass('hidden', 'text-xs', 'text-muted-foreground', 'first-letter:uppercase')
  })

  it('says only Breached in the badge, the day the breach began on a line of its own', async () => {
    const recent = [
      { at: '2026-11-28T12:00:00Z', value: 4, outcome: 'breached' as const },
      { at: '2026-11-27T12:00:00Z', value: 2, outcome: 'ok' as const },
    ]
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({ max_live: 50, alerts: [alert({ id: 3, name: 'Exports', state: 'breached', recent })] })
    renderList()
    const link = await screen.findByRole('link', { name: /^Exports/ })
    const badge = within(link).getByText('Breached')
    expect(badge).toHaveTextContent(/^Breached$/)
    expect(within(link).getByText('since Nov 28', { selector: '.sm\\:hidden' })).toBeInTheDocument()
    expect(within(link).getByText('since Nov 28', { selector: '.sm\\:block' })).toBeInTheDocument()
  })

  it("lets the name take two lines beside the value on a phone, and says a silence alert's event age at its check", async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({
      max_live: 50,
      alerts: [alert({ id: 4, name: 'No signups', kind: 'silence', unit: 'hours', condition: { type: 'silence', hours: 6 }, last_value: 0.002, last_value_text: 'last event 0m ago' })],
    })
    renderList()
    const link = await screen.findByRole('link', { name: /^No signups/ })
    expect(within(link).getByText('No signups')).toHaveClass('line-clamp-2', 'sm:line-clamp-1')
    expect(within(link).getByText('<1 min at check')).toBeInTheDocument()
    expect(within(link).queryByText(/last event/)).toBeNull()
  })

  it('heads the archived list as such, without New alert', async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({ max_live: 50, alerts: [alert({ archived_at: '2026-11-20T10:00:00Z' })] })
    renderList('/projects/1/alerts?show=archived')
    expect(await screen.findByRole('heading', { level: 2, name: 'Archived alerts' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'New alert' })).toBeNull()
  })

  it('says what an alert is for when the project has none, with New alert', async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({ max_live: 50, alerts: [] })
    renderList()
    const empty = await screen.findByRole('region', { name: 'No alerts yet' })
    expect(empty).toHaveTextContent('Get notified when conversion drops or an expected event stops arriving.')
    expect(within(empty).getByRole('button', { name: 'New alert' })).toBeInTheDocument()
    expect(screen.queryByRole('list', { name: 'Alerts' })).toBeNull()
  })

  it('lists the archived alerts with ?show=archived, and says when there are none', async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({ max_live: 50, alerts: [] })
    renderList('/projects/1/alerts?show=archived')
    expect(await screen.findByText('Nothing archived')).toBeInTheDocument()
    expect(endpoints.alerts).toHaveBeenCalledWith(1, true)
    expect(screen.queryByRole('region', { name: 'No alerts yet' })).toBeNull()
  })

  it('shows a broken alert with its reason and no condition line', async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({ max_live: 50, alerts: [brokenAlert()] })
    renderList()
    const link = await screen.findByRole('link', { name: /^Old funnel/ })
    expect(link).toHaveAttribute('href', '/projects/1/alerts/9')
    expect(within(link).getByText('A rule renamed checkout to purchase')).toBeInTheDocument()
    expect(within(link).getByText('Broken')).toBeInTheDocument()
    expect(within(link).getByText('—')).toBeInTheDocument()
    expect(link.querySelector('[data-condition]')).toBeNull()
  })

  it('shows the reason only for a broken alert', async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({ max_live: 50, alerts: [alert({ state: 'no_data', reason: 'No events named signup yet' })] })
    renderList()
    const link = await screen.findByRole('link', { name: /^Signups/ })
    expect(within(link).queryByText('No events named signup yet')).toBeNull()
  })

  it('says why the alerts did not load, with Retry', async () => {
    vi.spyOn(endpoints, 'alerts').mockRejectedValue(new ApiError(500, 'boom', 'internal'))
    renderList()
    expect(await screen.findByRole('alert')).toHaveTextContent("Couldn't load the alerts. boom")
    expect(screen.getByRole('button', { name: 'Retry' })).toBeInTheDocument()
  })
  it('closes the wizard when it can no longer be shown, so it does not reopen by itself', async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({ max_live: 50, alerts: [alert()] })
    const tree = (archived: boolean) => (
      <MemoryRouter initialEntries={['/projects/1/alerts']}>
        <Routes>
          <Route path="/projects/:id/alerts" element={<AlertsList projectId={1} projectArchived={archived} />} />
        </Routes>
      </MemoryRouter>
    )
    const { client, rerender } = renderWithProviders(tree(false))
    const wrap = (archived: boolean) => (
      <QueryClientProvider client={client}>
        <TooltipProvider>{tree(archived)}</TooltipProvider>
      </QueryClientProvider>
    )
    await userEvent.click(await screen.findByRole('button', { name: 'New alert' }))
    expect(await screen.findByRole('dialog', { name: 'New alert' })).toBeInTheDocument()
    rerender(wrap(true))
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    rerender(wrap(false))
    await screen.findByRole('button', { name: 'New alert' })
    expect(screen.queryByRole('dialog')).toBeNull()
  })
})
