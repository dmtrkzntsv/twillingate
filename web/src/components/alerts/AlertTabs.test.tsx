import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'
import { endpoints } from '@/lib/api'
import { alert } from '@/test/alerts'
import { renderWithProviders } from '@/test/render'
import AlertTabs from './AlertTabs'

beforeEach(() => {
  vi.restoreAllMocks()
})

function Where() {
  const location = useLocation()
  return <output data-testid="location">{location.pathname + location.search}</output>
}

function renderTabs(path: string, alertId?: string, search = 'range=7d') {
  return renderWithProviders(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route path="/projects/:id/alerts" element={<AlertTabs projectId={1} search={search} />} />
        <Route path="/projects/:id/alerts/:alertId" element={<AlertTabs projectId={1} alertId={alertId} search={search} />} />
      </Routes>
      <Where />
    </MemoryRouter>
  )
}

const links = () => within(screen.getByRole('navigation', { name: 'Alert lists' })).getAllByRole('link')
const current = () => links().find((l) => l.getAttribute('aria-current') === 'page')?.textContent ?? null

describe('AlertTabs', () => {
  it('links Live and Archived to the lists, keeping the range', () => {
    renderTabs('/projects/1/alerts?range=7d')
    expect(links().map((l) => l.textContent)).toEqual(['Live', 'Archived'])
    expect(links().map((l) => l.getAttribute('href'))).toEqual(['/projects/1/alerts?range=7d', '/projects/1/alerts?show=archived&range=7d'])
  })

  it('marks Live current on the list, and Archived with ?show=archived', () => {
    const { unmount } = renderTabs('/projects/1/alerts?range=7d')
    expect(current()).toBe('Live')
    unmount()
    renderTabs('/projects/1/alerts?show=archived&range=7d')
    expect(current()).toBe('Archived')
  })

  it("asks for no list on the list page, whose own query is the list's", () => {
    const spy = vi.spyOn(endpoints, 'alerts')
    renderTabs('/projects/1/alerts')
    expect(spy).not.toHaveBeenCalled()
  })

  const back = () => screen.getByRole('link', { name: /^Back to/ })

  it('replaces the tabs with a back link to the live list on the page of a live alert', async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({ max_live: 50, alerts: [alert({ id: 12 })] })
    renderTabs('/projects/1/alerts/12', '12', '')
    expect(await screen.findByRole('link', { name: 'Back to alerts' })).toHaveAttribute('href', '/projects/1/alerts')
    expect(back()).toHaveTextContent('Alerts')
    expect(screen.queryByRole('navigation', { name: 'Alert lists' })).toBeNull()
    expect(screen.queryByRole('link', { name: 'Live' })).toBeNull()
    expect(screen.queryByRole('link', { name: 'Archived' })).toBeNull()
    expect(endpoints.alerts).toHaveBeenCalledWith(1, false)
    await userEvent.click(back())
    expect(screen.getByTestId('location')).toHaveTextContent(/^\/projects\/1\/alerts$/)
  })

  it('leads back to the archived list from the page of an alert the archived list holds, keeping the range', async () => {
    vi.spyOn(endpoints, 'alerts').mockImplementation(async (_p, archived) => ({
      max_live: 50,
      alerts: archived ? [alert({ id: 12, archived_at: '2026-11-20T00:00:00Z' })] : [alert({ id: 3 })],
    }))
    renderTabs('/projects/1/alerts/12', '12')
    const link = await screen.findByRole('link', { name: 'Back to archived alerts' })
    expect(link).toHaveAttribute('href', '/projects/1/alerts?show=archived&range=7d')
    expect(link).toHaveTextContent('Archived alerts')
    expect(endpoints.alerts).toHaveBeenCalledWith(1, true)
  })

  it('leads back to the live list for an alert in neither list', async () => {
    vi.spyOn(endpoints, 'alerts').mockImplementation(async (_p, archived) => ({ max_live: 50, alerts: archived ? [] : [alert({ id: 3 })] }))
    renderTabs('/projects/1/alerts/12', '12')
    await vi.waitFor(() => expect(endpoints.alerts).toHaveBeenCalledWith(1, true))
    await new Promise((r) => setTimeout(r, 20))
    expect(back()).toHaveAttribute('href', '/projects/1/alerts?range=7d')
    expect(back()).toHaveAccessibleName('Back to alerts')
  })

  it('reads no archived list for a live alert', async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({ max_live: 50, alerts: [alert({ id: 12 })] })
    renderTabs('/projects/1/alerts/12', '12')
    await vi.waitFor(() => expect(endpoints.alerts).toHaveBeenCalledWith(1, false))
    await new Promise((r) => setTimeout(r, 20))
    expect(endpoints.alerts).not.toHaveBeenCalledWith(1, true)
  })

  it('reads an id with leading zeros as the number it is, as the page does', async () => {
    vi.spyOn(endpoints, 'alerts').mockResolvedValue({ max_live: 50, alerts: [alert({ id: 12 })] })
    renderTabs('/projects/1/alerts/012', '012')
    await vi.waitFor(() => expect(endpoints.alerts).toHaveBeenCalledWith(1, false))
    await new Promise((r) => setTimeout(r, 20))
    expect(endpoints.alerts).not.toHaveBeenCalledWith(1, true)
  })

  it('reads no list for an address that is no id, and leads back to the live list', async () => {
    const spy = vi.spyOn(endpoints, 'alerts')
    renderTabs('/projects/1/alerts/abc', 'abc')
    await new Promise((r) => setTimeout(r, 20))
    expect(spy).not.toHaveBeenCalled()
    expect(back()).toHaveAttribute('href', '/projects/1/alerts?range=7d')
  })

  it('leads back to the live list while the lists load', () => {
    vi.spyOn(endpoints, 'alerts').mockReturnValue(new Promise(() => {}))
    renderTabs('/projects/1/alerts/12', '12')
    expect(back()).toHaveAttribute('href', '/projects/1/alerts?range=7d')
  })
})
