import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ApiError, endpoints, type AIStatus, type Project } from '@/lib/api'
import { MemoryRouter } from 'react-router'
import { renderWithProviders } from '@/test/render'
import SpamFilterCard, { SENT } from './SpamFilterCard'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return { ...actual, endpoints: { ...actual.endpoints, aiConnect: vi.fn(), aiDisconnect: vi.fn() } }
})

vi.mock('sonner', () => ({ toast: Object.assign(vi.fn(), { error: vi.fn(), success: vi.fn() }) }))

const project = { project_id: 1, name: 'dev', allowed_origins: [], spam_filter: true } as Project

const off: AIStatus = { configured: false, mode: null, connected: false, paused: false, account: '', models: { chat: '', decision: '' }, last_error: '' }
const openrouter: AIStatus = { ...off, configured: true, mode: 'openrouter', connected: true, models: { chat: 'openai/gpt-5-mini', decision: 'google/gemini-2.5-flash-lite' } }
const cloud: AIStatus = { ...off, configured: true, mode: 'cloud', models: { chat: '', decision: 'd1' } }

type CardProps = Partial<Parameters<typeof SpamFilterCard>[0]>

/** The card in a router (the connect flow reads the navigation state), with `state` as that state. */
function renderCard(props: CardProps = {}, state?: unknown) {
  const onSave = props.onSave ?? vi.fn().mockResolvedValue(true)
  return {
    onSave,
    ...renderWithProviders(
      <MemoryRouter initialEntries={[{ pathname: '/projects/1/settings', state }]}>
        <SpamFilterCard project={project} {...props} onSave={onSave} />
      </MemoryRouter>
    ),
  }
}

describe('SpamFilterCard', () => {
  it('names the switch by its heading, and turns it off by saving spam_filter', async () => {
    const user = userEvent.setup()
    const { onSave } = renderCard({ status: openrouter })
    const sw = screen.getByRole('switch', { name: 'Spam filter' })
    expect(sw).toHaveAccessibleDescription('New submissions are checked for spam.')
    expect(sw).toBeChecked()
    await user.click(sw)
    expect(onSave).toHaveBeenCalledWith({ spam_filter: false })
  })

  it('reads an absent spam_filter as on, and turns an off one on', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn().mockResolvedValue(true)
    const { unmount } = renderCard({ project: { ...project, spam_filter: undefined }, onSave })
    expect(screen.getByRole('switch')).toBeChecked()
    unmount()
    renderCard({ project: { ...project, spam_filter: false }, onSave })
    expect(screen.getByRole('switch')).not.toBeChecked()
    await user.click(screen.getByRole('switch'))
    expect(onSave).toHaveBeenCalledWith({ spam_filter: true })
  })

  it.each([
    ['off', { project: { ...project, spam_filter: false }, status: openrouter }, "This project's submissions are not checked."],
    ['AI not configured', { status: off }, 'Checks will start when AI is configured.'],
    ['cloud not connected', { status: cloud }, 'Connect to twillingate cloud to start checking submissions.'],
    ['cloud broken', { status: { ...cloud, account: 'acct-1', last_error: 'x' } }, 'Spam checks are paused. Reconnect to twillingate cloud to resume them.'],
    ['cloud unreachable for now', { status: { ...cloud, connected: true, paused: true, account: 'acct-1' } },
      'Spam checks are paused while twillingate cloud is unreachable. New submissions go straight to the inbox.'],
    ['on and available', { status: { ...cloud, connected: true, account: 'acct-1' } }, 'New submissions are checked for spam.'],
  ] as [string, CardProps, string][])('says whether checks run: %s', (_, props, line) => {
    renderCard(props)
    expect(screen.getByRole('switch')).toHaveAccessibleDescription(line)
    expect(screen.getByRole('switch')).toBeEnabled()
  })

  it('names the route a check takes, and what it sends behind a disclosure', async () => {
    const user = userEvent.setup()
    const { unmount } = renderCard({ status: cloud })
    const card = screen.getByRole('region', { name: 'Spam filter' })
    expect(within(card).getByText(/Checks go through twillingate cloud to OpenRouter and the model provider it routes to/)).toBeInTheDocument()
    expect(within(card).getByText(/keeps none of it outside this instance; the providers' own retention policies apply/)).toBeInTheDocument()
    expect(within(card).queryByText(SENT)).toBeNull()
    await user.click(within(card).getByRole('button', { name: 'What gets sent' }))
    expect(within(card).getByText(SENT)).toBeInTheDocument()
    expect(SENT).toMatch(/expected field names/)
    unmount()
    renderCard({ status: openrouter })
    expect(screen.getByText(/^Checks go to OpenRouter and the model provider it routes to\./)).toBeInTheDocument()
  })
})

describe('AI connection for all projects', () => {
  const section = () => screen.getByRole('region', { name: 'AI connection for all projects' })

  it('says it is checking while the status loads', () => {
    renderCard()
    expect(within(section()).getByText('Checking AI connection…')).toBeInTheDocument()
  })

  it("says it couldn't load, with Retry", async () => {
    const user = userEvent.setup()
    const onRetry = vi.fn()
    renderCard({ statusError: new ApiError(500, 'internal error', 'internal'), onRetry })
    expect(within(section()).getByText(/Couldn't load the AI connection/)).toBeInTheDocument()
    await user.click(within(section()).getByRole('button', { name: 'Retry' }))
    expect(onRetry).toHaveBeenCalled()
  })

  it('marks a status it could not refresh as possibly out of date', () => {
    renderCard({ status: openrouter, statusError: new Error('500') })
    expect(within(section()).getByText(/may be out of date/)).toBeInTheDocument()
  })

  it('says AI is not configured', () => {
    renderCard({ status: off })
    expect(within(section()).getByText(/AI is not configured on this instance/)).toBeInTheDocument()
  })

  it('shows the models of an OpenRouter instance, and a last error behind technical details', async () => {
    const user = userEvent.setup()
    renderCard({ status: { ...openrouter, models: { chat: '', decision: 'd1' }, last_error: 'ai: endpoint returned HTTP 402' } })
    expect(within(section()).getByText(/OpenRouter/)).toBeInTheDocument()
    expect(within(section()).getByText('d1')).toBeInTheDocument()
    expect(within(section()).queryByText(/Chat model/)).toBeNull()
    expect(within(section()).getByText('The last check failed.')).toBeInTheDocument()
    expect(within(section()).queryByText(/HTTP 402/)).toBeNull()
    await user.click(within(section()).getByRole('button', { name: 'Technical details' }))
    expect(within(section()).getByText('ai: endpoint returned HTTP 402')).toBeInTheDocument()
  })
})

describe('AI connection through twillingate cloud', () => {
  const assign = vi.fn()
  beforeEach(() => {
    vi.mocked(endpoints.aiConnect).mockReset()
    vi.mocked(endpoints.aiDisconnect).mockReset()
    assign.mockReset()
    sessionStorage.clear()
    vi.stubGlobal('location', { ...window.location, assign, pathname: '/app/projects/1/settings', search: '?range=30d' })
  })

  it('connects: remembers this page, asks for the authorize URL, says Connecting… and goes there', async () => {
    const user = userEvent.setup()
    vi.mocked(endpoints.aiConnect).mockResolvedValue({ authorize_url: 'https://cloud.example/oauth/authorize?state=s' })
    renderCard({ status: cloud })
    expect(screen.getByText('Not connected to twillingate cloud')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Disconnect' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(endpoints.aiConnect).toHaveBeenCalledWith('/projects/1/settings?range=30d')
    await waitFor(() => expect(assign).toHaveBeenCalledWith('https://cloud.example/oauth/authorize?state=s'))
    expect(screen.getByRole('button', { name: 'Connecting…' })).toBeDisabled()
    expect(sessionStorage.getItem('twillingate:ai-connect-return')).toBe('/projects/1/settings?range=30d')
  })

  it('shows the connected account on a row of its own, and disconnects after confirming', async () => {
    const user = userEvent.setup()
    vi.mocked(endpoints.aiDisconnect).mockResolvedValue({ disconnected: true })
    const { client } = renderCard({ status: { ...cloud, connected: true, account: 'acct-123' } })
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    expect(screen.getByText('Connected to twillingate cloud')).toBeInTheDocument()
    const account = screen.getByText('Account')
    expect(account.tagName).toBe('DT')
    expect(account.nextElementSibling).toHaveTextContent('acct-123')
    expect(screen.queryByRole('button', { name: 'Connect' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Disconnect' }))
    await user.click(await screen.findByRole('button', { name: 'Disconnect AI' }))
    await waitFor(() => expect(endpoints.aiDisconnect).toHaveBeenCalled())
    await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: ['ai-status'] }))
  })

  it('offers Reconnect on a broken connection, its error only in the technical details', async () => {
    const user = userEvent.setup()
    renderCard({ status: { ...cloud, account: 'acct-123', last_error: 'twillingate cloud refused the grant (invalid_grant)' } })
    expect(screen.getByText('Disconnected by twillingate cloud')).toBeInTheDocument()
    expect(screen.queryByText(/invalid_grant/)).toBeNull()
    expect(screen.getByRole('button', { name: 'Reconnect' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Disconnect' })).toBeEnabled()
    await user.click(screen.getByRole('button', { name: 'Technical details' }))
    expect(screen.getByText(/invalid_grant/)).toBeInTheDocument()
  })

  it('shows a failed connect it came back with, and tries again afresh', async () => {
    const user = userEvent.setup()
    vi.mocked(endpoints.aiConnect).mockResolvedValue({ authorize_url: 'https://cloud.example/oauth/authorize?state=s2' })
    renderCard({ status: cloud }, { aiConnectError: 'Connection cancelled.' })
    expect(screen.getByRole('alert')).toHaveTextContent('Connection cancelled.')
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(endpoints.aiConnect).toHaveBeenCalledTimes(1)
    await waitFor(() => expect(assign).toHaveBeenCalledWith('https://cloud.example/oauth/authorize?state=s2'))
  })

  it('reports a refused connect and stays on the page', async () => {
    const user = userEvent.setup()
    const { toast } = await import('sonner')
    vi.mocked(endpoints.aiConnect).mockRejectedValue(new ApiError(504, 'twillingate cloud is unavailable'))
    renderCard({ status: cloud })
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    await waitFor(() => expect(toast.error).toHaveBeenCalled())
    expect(assign).not.toHaveBeenCalled()
    expect(screen.getByRole('button', { name: 'Connect' })).toBeEnabled()
  })
})
