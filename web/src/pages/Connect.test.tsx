import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { endpoints } from '@/lib/api'
import { dashboardsList } from '@/test/fixtures'
import { renderWithProviders } from '@/test/render'
import Connect from './Connect'

beforeEach(() => {
  vi.restoreAllMocks()
  localStorage.clear()
  sessionStorage.clear()
  vi.spyOn(endpoints, 'dashboards').mockResolvedValue(dashboardsList({ console_url: 'https://acme.twillingate.app' }))
})

function renderPage() {
  return renderWithProviders(<MemoryRouter initialEntries={['/connect']}><Connect /></MemoryRouter>)
}

describe('Connect', () => {
  it('shows the MCP address on CONSOLE_URL and the client steps, whatever projects exist', async () => {
    renderPage()
    expect(screen.getByRole('heading', { level: 1, name: 'Connect your AI agent' })).toBeInTheDocument()
    const guide = await screen.findByRole('region', { name: 'Connect your AI agent' })
    expect(within(guide).getByText('https://acme.twillingate.app/mcp')).toBeInTheDocument()
    expect(within(guide).getByText(/Add custom connector/)).toBeInTheDocument()
    expect(within(guide).getByText('claude mcp add --transport http twillingate https://acme.twillingate.app/mcp')).toBeInTheDocument()
    // The page's heading says it; the card does not repeat it, nor point at New project.
    expect(within(guide).queryByRole('heading', { name: 'Connect your AI agent' })).not.toBeInTheDocument()
    expect(within(guide).getByRole('heading', { level: 2, name: '1. Add this address to your agent' })).toBeInTheDocument()
    expect(within(guide).queryByText(/New project above/)).not.toBeInTheDocument()
  })
  it('reports a failed load instead of guessing the address from this page', async () => {
    vi.spyOn(endpoints, 'dashboards').mockRejectedValue(new Error('down'))
    renderPage()
    expect(await screen.findByText(/down/)).toBeInTheDocument()
    expect(screen.queryByText(`${window.location.origin}/mcp`)).not.toBeInTheDocument()
  })
})
