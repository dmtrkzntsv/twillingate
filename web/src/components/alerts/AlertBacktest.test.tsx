import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fireEvent, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { TooltipProvider } from '@/components/ui/tooltip'
import { ApiError, endpoints, type AlertPreview } from '@/lib/api'
import { alert } from '@/test/alerts'
import { renderWithProviders } from '@/test/render'
import AlertBacktest from './AlertBacktest'
import { dayTip } from './BacktestResult'

const DAY = 86_400_000

beforeEach(() => {
  vi.restoreAllMocks()
})

/** 90 days ending 2026-11-25, ok but for two runs of breached days and one with no data. */
function ninetyDays(): AlertPreview {
  return { days: okDays(90), gaps: [], fired: 2 }
}

/** `n` days ending 2026-11-25, ok but for breached days 10, 11 and 50 and a day 20 with no data. */
function okDays(n: number): AlertPreview['days'] {
  const start = Date.parse('2026-11-25T00:00:00Z') - (n - 1) * DAY
  return Array.from({ length: n }, (_, i) => ({
    day: new Date(start + i * DAY).toISOString().slice(0, 10),
    value: 100 + i,
    compare: null,
    volume: null,
    outcome: [10, 11, 50].includes(i) ? ('breached' as const) : i === 20 ? ('no_data' as const) : ('ok' as const),
  }))
}

/** Opens the closed Backtest, which reads nothing until then. */
const open = () => userEvent.click(screen.getByRole('button', { name: 'Backtest' }))

const strip = () => screen.getAllByTestId('backtest-strip')

/** A time as the gap list writes it. */
const local = (iso: string) => new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })

describe('dayTip', () => {
  const day = (over: Partial<AlertPreview['days'][number]> = {}) => ({ day: '2026-11-28', value: 1240, compare: null, volume: null, outcome: 'ok' as const, ...over })

  it('says a one-day window as its day, the value in the unit and an OK outcome', () => {
    expect(dayTip(day(), 'count', 1)).toEqual({ value: '1,240', note: 'OK', alarm: false, when: 'Nov 28 UTC' })
  })

  it('says a longer window as the days it judged, ending on the day, and a breach in red', () => {
    expect(dayTip(day({ outcome: 'breached' }), 'count', 7)).toMatchObject({ note: 'Breached', alarm: true, when: 'Nov 22–28 UTC' })
  })

  it("says a change rule's comparison value after the value, in the unit", () => {
    expect(dayTip(day({ value: 0.034, compare: 0.05 }), 'fraction', 7).value).toBe('3.4% vs 5.0%')
  })

  it('says a day without a value as none and No data', () => {
    expect(dayTip(day({ value: null, outcome: 'no_data' }), 'count', 7)).toMatchObject({ value: '—', note: 'No data', alarm: false })
  })
})

describe('AlertBacktest', () => {
  it('says the day under a hovering mouse in a tooltip above the strip, highlights its cell and puts it away on leaving', async () => {
    vi.spyOn(endpoints, 'previewAlert').mockResolvedValue(ninetyDays())
    renderWithProviders(<AlertBacktest projectId={1} alert={alert({ id: 7, window_days: 7 })} />)
    await open()
    await screen.findByText('Breached on 3 of 90 days')
    const list = strip()[0]
    // 90 cells over 900px: ten pixels each; the pointer at 105 is over cell 10, a breached day.
    list.getBoundingClientRect = () => ({ left: 0, top: 0, right: 900, bottom: 14, width: 900, height: 14, x: 0, y: 0, toJSON: () => ({}) })
    expect(screen.queryByTestId('backtest-tip')).toBeNull()
    fireEvent.pointerMove(list, { clientX: 105, pointerType: 'mouse' })
    const tip = screen.getByTestId('backtest-tip')
    expect(tip).toHaveAttribute('aria-hidden', 'true')
    expect(tip).toHaveTextContent('110')
    expect(tip).toHaveTextContent('Breached')
    expect(tip).toHaveTextContent('Sep 1–7 UTC')
    expect(within(list).getAllByRole('listitem')[10]).toHaveClass('ring-2')
    fireEvent.pointerLeave(list, { pointerType: 'mouse' })
    expect(screen.queryByTestId('backtest-tip')).toBeNull()
  })

  it('says a tapped day and puts the tooltip away on a tap elsewhere', async () => {
    vi.spyOn(endpoints, 'previewAlert').mockResolvedValue(ninetyDays())
    renderWithProviders(<AlertBacktest projectId={1} alert={alert({ id: 7, window_days: 1 })} />)
    await open()
    await screen.findByText('Breached on 3 of 90 days')
    const list = strip()[0]
    list.getBoundingClientRect = () => ({ left: 0, top: 0, right: 900, bottom: 14, width: 900, height: 14, x: 0, y: 0, toJSON: () => ({}) })
    fireEvent.pointerDown(list, { clientX: 5, pointerType: 'touch' })
    expect(screen.getByTestId('backtest-tip')).toHaveTextContent('Aug 28 UTC')
    // A touch leaving the strip does not hide it; a tap elsewhere does.
    fireEvent.pointerLeave(list, { pointerType: 'touch' })
    expect(screen.getByTestId('backtest-tip')).toBeInTheDocument()
    fireEvent.pointerDown(document.body, { pointerType: 'touch' })
    expect(screen.queryByTestId('backtest-tip')).toBeNull()
  })

  it("runs the saved alert's backtest: the days breached, one cell a day coloured by outcome, its first and last dates, the breach periods and a key", async () => {
    const preview = vi.spyOn(endpoints, 'previewAlert').mockResolvedValue(ninetyDays())
    renderWithProviders(<AlertBacktest projectId={1} alert={alert({ id: 7 })} />)
    await open()
    expect(screen.getByRole('heading', { name: 'Backtest' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Backtest' })).toHaveAttribute('aria-expanded', 'true')
    expect(await screen.findByText('Breached on 3 of 90 days')).toBeInTheDocument()
    // The periods directly under the headline, above a thin strip.
    expect(screen.getByText('Breached on 3 of 90 days').nextElementSibling).toHaveTextContent('2 breach periods · 1 day without data')
    expect(strip()[0]).toHaveClass('h-3.5')
    expect(preview).toHaveBeenCalledWith(1, { id: 7 })
    const cells = within(strip()[0]).getAllByRole('listitem')
    expect(cells).toHaveLength(90)
        expect(cells[10]).toHaveTextContent('2026-09-07: 110 — Breached')
    expect(cells[10]).toHaveClass('bg-destructive')
    expect(cells[20]).toHaveTextContent('2026-09-17: 120 — No data')
    expect(cells[0]).toHaveTextContent('2026-08-28: 100 — OK')
    expect(screen.getByText('Aug 28')).toBeInTheDocument()
    expect(screen.getByText('Nov 25')).toBeInTheDocument()
    const key = screen.getByRole('list', { name: 'Key' })
    expect(within(key).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['Breached', 'OK', 'No data'])
  })

  it('says a funnel breached on none of its 30 days', async () => {
    vi.spyOn(endpoints, 'previewAlert').mockResolvedValue({ days: okDays(30).map((d) => ({ ...d, outcome: 'ok' })), gaps: [], fired: 0 })
    renderWithProviders(<AlertBacktest projectId={1} alert={alert({ id: 7, kind: 'funnel', unit: 'fraction' })} />)
    await open()
    expect(await screen.findByText('Breached on 0 of 30 days')).toBeInTheDocument()
    expect(screen.getByText('No breach periods')).toBeInTheDocument()
  })

  it('says one breach period in the singular, and leads with no data when no day had any', async () => {
    const preview = vi.spyOn(endpoints, 'previewAlert').mockResolvedValue({ days: okDays(30).map((d) => ({ ...d, outcome: 'breached' })), gaps: [], fired: 1 })
    const { client, rerender } = renderWithProviders(<AlertBacktest projectId={1} alert={alert({ id: 7 })} />)
    await open()
    expect(await screen.findByText('Breached on 30 of 30 days')).toBeInTheDocument()
    expect(screen.getByText('1 breach period')).toBeInTheDocument()
    preview.mockResolvedValue({ days: okDays(30).map((d) => ({ ...d, value: null, outcome: 'no_data' })), gaps: [], fired: 0 })
    rerender(
      <QueryClientProvider client={client}>
        <TooltipProvider><AlertBacktest projectId={1} alert={alert({ id: 7, window_days: 2 })} /></TooltipProvider>
      </QueryClientProvider>
    )
    expect(await screen.findByText('No data for any of the last 30 days')).toBeInTheDocument()
    expect(screen.queryByText(/breach period/)).toBeNull()
  })

  it('counts the days the answer has, whatever the kind', async () => {
    vi.spyOn(endpoints, 'previewAlert').mockResolvedValue({ days: okDays(60), gaps: [], fired: 1 })
    renderWithProviders(<AlertBacktest projectId={1} alert={alert({ id: 7 })} />)
    await open()
    expect(await screen.findByText('Breached on 3 of 60 days')).toBeInTheDocument()
  })

  it('runs the saved backtest again once the definition was edited elsewhere', async () => {
    const preview = vi.spyOn(endpoints, 'previewAlert').mockResolvedValueOnce(ninetyDays()).mockResolvedValue({ ...ninetyDays(), fired: 4 })
    const a = alert({ id: 7 })
    const { client, rerender } = renderWithProviders(<AlertBacktest projectId={1} alert={a} />)
    await open()
    await screen.findByText('2 breach periods · 1 day without data')
    rerender(
      <QueryClientProvider client={client}>
        <TooltipProvider><AlertBacktest projectId={1} alert={{ ...a, window_days: 7, updated_at: '2026-11-26T09:00:00Z' }} /></TooltipProvider>
      </QueryClientProvider>
    )
    expect(await screen.findByText('4 breach periods · 1 day without data')).toBeInTheDocument()
    expect(preview).toHaveBeenCalledTimes(2)
  })

  it('reads the saved backtest no more for an edit that leaves the definition (a rename, a pause, a snooze)', async () => {
    const preview = vi.spyOn(endpoints, 'previewAlert').mockResolvedValue(ninetyDays())
    const a = alert({ id: 7 })
    const { client, rerender } = renderWithProviders(<AlertBacktest projectId={1} alert={a} />)
    await open()
    await screen.findByText('Breached on 3 of 90 days')
    const edits: Partial<typeof a>[] = [
      { name: 'Sign-ups', updated_at: '2026-11-26T09:00:00Z' },
      { paused: true, state: 'paused', updated_at: '2026-11-26T09:01:00Z' },
      { snoozed_until: '2026-11-27T09:00:00Z', state: 'snoozed', updated_at: '2026-11-26T09:02:00Z' },
    ]
    for (const e of edits) {
      rerender(
        <QueryClientProvider client={client}>
          <TooltipProvider><AlertBacktest projectId={1} alert={{ ...a, ...e }} /></TooltipProvider>
        </QueryClientProvider>
      )
      await new Promise((r) => setTimeout(r, 20))
    }
    expect(screen.getByText('Breached on 3 of 90 days')).toBeInTheDocument()
    expect(preview).toHaveBeenCalledTimes(1)
  })

  it("counts a silence alert's gaps, says the longest, and lists them newest first in local time on request", async () => {
    const gaps = [
      { from: '2026-11-10T02:00:00Z', to: '2026-11-10T14:00:00Z', hours: 12 },
      { from: '2026-11-20T00:00:00Z', to: '2026-11-21T01:00:00Z', hours: 25 },
    ]
    vi.spyOn(endpoints, 'previewAlert').mockResolvedValue({ days: [], gaps, fired: 2 })
    const user = userEvent.setup()
    renderWithProviders(
      <AlertBacktest projectId={1} alert={alert({ id: 7, kind: 'silence', unit: 'hours', condition: { type: 'silence', hours: 6 } })} />
    )
    await open()
    expect(await screen.findByText('2 gaps longer than 6 hours in the last 30 days')).toBeInTheDocument()
    expect(screen.getByText('Estimated from past events. Live checks run hourly.')).toBeInTheDocument()
    expect(screen.getByText(`25 h, ${local(gaps[1].from)} – ${local(gaps[1].to)}`)).toBeInTheDocument()
    expect(screen.queryByRole('list', { name: 'Gaps' })).toBeNull()
    const show = screen.getByRole('button', { name: 'Show 2 gaps' })
    expect(show).toHaveAttribute('aria-expanded', 'false')
    await user.click(show)
    expect(screen.getByRole('button', { name: 'Hide gaps' })).toHaveAttribute('aria-expanded', 'true')
    const items = within(screen.getByRole('list', { name: 'Gaps' })).getAllByRole('listitem')
    expect(items.map((li) => li.textContent)).toEqual([
      `${local(gaps[1].from)} – ${local(gaps[1].to)} · 25 h`,
      `${local(gaps[0].from)} – ${local(gaps[0].to)} · 12 h`,
    ])
    expect(screen.queryByTestId('backtest-strip')).toBeNull()
  })

  it('says a silence alert had no gaps longer than its hours', async () => {
    vi.spyOn(endpoints, 'previewAlert').mockResolvedValue({ days: [], gaps: [], fired: 0 })
    renderWithProviders(
      <AlertBacktest projectId={1} alert={alert({ id: 7, kind: 'silence', unit: 'hours', condition: { type: 'silence', hours: 1 } })} />
    )
    await open()
    expect(await screen.findByText('No gaps longer than 1 hour in the last 30 days.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Show/ })).toBeNull()
  })

  it('shows a failed backtest with a retry that runs it again', async () => {
    const preview = vi.spyOn(endpoints, 'previewAlert').mockRejectedValueOnce(new ApiError(504, 'the query took too long'))
    const user = userEvent.setup()
    renderWithProviders(<AlertBacktest projectId={1} alert={alert({ id: 7 })} />)
    await open()
    expect(await screen.findByText("Couldn't load the backtest. the query took too long")).toBeInTheDocument()
    preview.mockResolvedValue(ninetyDays())
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    expect(await screen.findByText('Breached on 3 of 90 days')).toBeInTheDocument()
  })

  it('reads nothing until opened, and closes again', async () => {
    const preview = vi.spyOn(endpoints, 'previewAlert').mockResolvedValue(ninetyDays())
    renderWithProviders(<AlertBacktest projectId={1} alert={alert({ id: 7 })} />)
    const button = screen.getByRole('button', { name: 'Backtest' })
    expect(button).toHaveAttribute('aria-expanded', 'false')
    await new Promise((r) => setTimeout(r, 20))
    expect(preview).not.toHaveBeenCalled()
    await open()
    expect(await screen.findByText('Breached on 3 of 90 days')).toBeInTheDocument()
    await open()
    expect(button).toHaveAttribute('aria-expanded', 'false')
    expect(screen.queryByText('Breached on 3 of 90 days')).toBeNull()
  })

  it('is not there for an archived or a broken alert', () => {
    renderWithProviders(
      <>
        <AlertBacktest projectId={1} alert={alert({ id: 7, archived_at: '2026-11-20T10:00:00Z' })} />
        <AlertBacktest projectId={1} alert={alert({ id: 8, kind: '' })} />
      </>
    )
    expect(screen.queryByRole('button', { name: 'Backtest' })).toBeNull()
  })
})
