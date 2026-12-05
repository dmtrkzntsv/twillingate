import { screen, waitFor } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError, endpoints } from '@/lib/api'
import { renderWithProviders } from '@/test/render'
import AICallback from './AICallback'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return { ...actual, endpoints: { ...actual.endpoints, aiConnectFinish: vi.fn() } }
})

function renderAt(search: string) {
  return renderWithProviders(
    <MemoryRouter initialEntries={['/ai/callback' + search]}>
      <Routes>
        <Route path="/ai/callback" element={<AICallback />} />
        <Route path="/projects/1/settings" element={<p>settings page</p>} />
      </Routes>
    </MemoryRouter>
  )
}

beforeEach(() => {
  vi.mocked(endpoints.aiConnectFinish).mockReset()
})

describe('AICallback', () => {
  it('finishes the connect with code, state and iss, then returns to the page it started from', async () => {
    vi.mocked(endpoints.aiConnectFinish).mockResolvedValue({ return_to: '/projects/1/settings' })
    const { client } = renderAt('?code=c1&state=s1&iss=https%3A%2F%2Fcloud.example')
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    expect(await screen.findByText('settings page')).toBeInTheDocument()
    expect(endpoints.aiConnectFinish).toHaveBeenCalledTimes(1)
    expect(endpoints.aiConnectFinish).toHaveBeenCalledWith({ code: 'c1', state: 's1', iss: 'https://cloud.example' })
    await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: ['ai-status'] }))
  })

  it('leaves iss out when the cloud sent none', async () => {
    vi.mocked(endpoints.aiConnectFinish).mockResolvedValue({ return_to: '/projects/1/settings' })
    renderAt('?code=c2&state=s2')
    expect(await screen.findByText('settings page')).toBeInTheDocument()
    expect(endpoints.aiConnectFinish).toHaveBeenCalledWith({ code: 'c2', state: 's2' })
  })

  it('says why a refused finish failed', async () => {
    vi.mocked(endpoints.aiConnectFinish).mockRejectedValue(new ApiError(409, 'it was disconnected or connected again meanwhile'))
    renderAt('?code=c3&state=s3')
    expect(await screen.findByText('Could not connect AI')).toBeInTheDocument()
    expect(screen.getByText(/connected again meanwhile/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Back to projects' })).toHaveAttribute('href', '/projects')
  })

  it('says the user cancelled at the cloud, without calling finish', async () => {
    renderAt('?error=access_denied&state=s4')
    expect(await screen.findByText('Could not connect AI')).toBeInTheDocument()
    expect(screen.getByText(/cancelled/)).toBeInTheDocument()
    expect(endpoints.aiConnectFinish).not.toHaveBeenCalled()
  })

  it('names any other error the cloud sent back', async () => {
    renderAt('?error=invalid_scope&state=s6')
    expect(await screen.findByText('twillingate cloud did not connect this instance (invalid_scope).')).toBeInTheDocument()
    expect(endpoints.aiConnectFinish).not.toHaveBeenCalled()
  })

  it('refuses a callback with no code', async () => {
    renderAt('?state=s5')
    expect(await screen.findByText('Could not connect AI')).toBeInTheDocument()
    expect(endpoints.aiConnectFinish).not.toHaveBeenCalled()
  })
})
