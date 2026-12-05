import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ApiError, endpoints, type AIStatus, type Project } from '@/lib/api'
import { renderWithProviders } from '@/test/render'
import SpamFilterCard, { AIStatusNote } from './SpamFilterCard'

vi.mock('@/lib/api', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/lib/api')>()
  return { ...actual, endpoints: { ...actual.endpoints, aiConnect: vi.fn(), aiDisconnect: vi.fn() } }
})

vi.mock('sonner', () => ({ toast: Object.assign(vi.fn(), { error: vi.fn(), success: vi.fn() }) }))

const project = { project_id: 1, name: 'dev', allowed_origins: [], spam_filter: true } as Project

describe('SpamFilterCard', () => {
  it('shows the switch on, and turns it off by saving spam_filter', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn().mockResolvedValue(true)
    renderWithProviders(<SpamFilterCard project={project} onSave={onSave} />)
    const sw = screen.getByRole('switch', { name: 'Check new form submissions for spam' })
    expect(sw).toBeChecked()
    await user.click(sw)
    expect(onSave).toHaveBeenCalledWith({ spam_filter: false })
  })

  it('reads an absent spam_filter as on, and turns an off one on', async () => {
    const user = userEvent.setup()
    const onSave = vi.fn().mockResolvedValue(true)
    const { unmount } = renderWithProviders(<SpamFilterCard project={{ ...project, spam_filter: undefined }} onSave={onSave} />)
    expect(screen.getByRole('switch')).toBeChecked()
    unmount()
    renderWithProviders(<SpamFilterCard project={{ ...project, spam_filter: false }} onSave={onSave} />)
    expect(screen.getByRole('switch')).not.toBeChecked()
    await user.click(screen.getByRole('switch'))
    expect(onSave).toHaveBeenCalledWith({ spam_filter: true })
  })

  it('states what is sent and to whom', () => {
    renderWithProviders(<SpamFilterCard project={project} onSave={vi.fn()} />)
    const card = screen.getByRole('region', { name: 'Spam filter' })
    for (const part of ['site', 'form name and description', 'page path', 'referrer host', 'country', 'field names and values']) {
      expect(within(card).getByText(new RegExp(part))).toBeInTheDocument()
    }
    expect(within(card).getByText(/OpenRouter and the model provider it routes to/)).toBeInTheDocument()
    expect(within(card).getByText(/twillingate cloud when hosted/)).toBeInTheDocument()
    expect(within(card).getByText(/keeps none of it outside this instance/)).toBeInTheDocument()
    expect(within(card).getByText(/own retention policies apply/)).toBeInTheDocument()
  })

  it('renders the instance-wide AI status slot when one is given', () => {
    renderWithProviders(<SpamFilterCard project={project} onSave={vi.fn()} aiStatus={<p>AI is connected</p>} />)
    expect(screen.getByText('AI is connected')).toBeInTheDocument()
  })
})

const off: AIStatus = { configured: false, mode: null, connected: false, account: '', models: { chat: '', decision: '' }, last_error: '' }

describe('AIStatusNote', () => {
  it('says AI is not configured, and the switch stays editable', () => {
    renderWithProviders(<SpamFilterCard project={project} onSave={vi.fn()} aiStatus={<AIStatusNote status={off} />} />)
    expect(screen.getByText(/AI is not configured on this instance/)).toBeInTheDocument()
    expect(screen.getByRole('switch')).toBeEnabled()
  })

  it('shows the models of an OpenRouter instance, for every project', () => {
    const status: AIStatus = { ...off, configured: true, mode: 'openrouter', connected: true,
      models: { chat: 'openai/gpt-5-mini', decision: 'google/gemini-2.5-flash-lite' } }
    renderWithProviders(<AIStatusNote status={status} />)
    expect(screen.getByText(/OpenRouter/)).toBeInTheDocument()
    expect(screen.getByText(/applies to every project on this instance/)).toBeInTheDocument()
    expect(screen.getByText('google/gemini-2.5-flash-lite')).toBeInTheDocument()
    expect(screen.getByText('openai/gpt-5-mini')).toBeInTheDocument()
    expect(screen.queryByText(/Last error/)).not.toBeInTheDocument()
  })

  it('leaves out a kind turned off and shows the last error', () => {
    const status: AIStatus = { ...off, configured: true, mode: 'openrouter', connected: true,
      models: { chat: '', decision: 'd1' }, last_error: 'ai: endpoint returned HTTP 402' }
    renderWithProviders(<AIStatusNote status={status} />)
    expect(screen.getByText('d1')).toBeInTheDocument()
    expect(screen.queryByText(/Chat model/)).not.toBeInTheDocument()
    expect(screen.getByText(/ai: endpoint returned HTTP 402/)).toBeInTheDocument()
  })

  it('says a cloud instance is not connected yet', () => {
    renderWithProviders(<AIStatusNote status={{ ...off, configured: true, mode: 'cloud' }} />)
    expect(screen.getByText(/AI: through twillingate cloud, not connected/)).toBeInTheDocument()
  })

  it('says so when the status could not be read, unlike while it loads', () => {
    renderWithProviders(<AIStatusNote status={undefined} error={new Error('500')} />)
    expect(screen.getByText(/Could not read this instance's AI state/)).toBeInTheDocument()
  })

  it('renders nothing before the status arrives', () => {
    const { container } = renderWithProviders(<AIStatusNote status={undefined} />)
    expect(container).toBeEmptyDOMElement()
  })
})

const cloud: AIStatus = { ...off, configured: true, mode: 'cloud', models: { chat: '', decision: 'd1' } }

describe('AIStatusNote through twillingate cloud', () => {
  const assign = vi.fn()
  beforeEach(() => {
    vi.mocked(endpoints.aiConnect).mockReset()
    vi.mocked(endpoints.aiDisconnect).mockReset()
    assign.mockReset()
    vi.stubGlobal('location', { ...window.location, assign, pathname: '/app/projects/1/settings', search: '?range=30d' })
  })

  it('connects: asks for the authorize URL with this page to come back to, and goes there', async () => {
    const user = userEvent.setup()
    vi.mocked(endpoints.aiConnect).mockResolvedValue({ authorize_url: 'https://cloud.example/oauth/authorize?state=s' })
    renderWithProviders(<AIStatusNote status={cloud} />)
    expect(screen.getByText(/not connected/)).toBeInTheDocument()
    expect(screen.getByText(/applies to every project on this instance/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Disconnect' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    expect(endpoints.aiConnect).toHaveBeenCalledWith('/projects/1/settings?range=30d')
    await waitFor(() => expect(assign).toHaveBeenCalledWith('https://cloud.example/oauth/authorize?state=s'))
  })

  it('shows the connected account, and disconnects after confirming', async () => {
    const user = userEvent.setup()
    vi.mocked(endpoints.aiDisconnect).mockResolvedValue({ disconnected: true })
    const { client } = renderWithProviders(<AIStatusNote status={{ ...cloud, connected: true, account: 'acct-123' }} />)
    const invalidate = vi.spyOn(client, 'invalidateQueries')
    expect(screen.getByText(/connected as/)).toBeInTheDocument()
    expect(screen.getByText('acct-123')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Connect' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Disconnect' }))
    await user.click(await screen.findByRole('button', { name: 'Disconnect AI' }))
    await waitFor(() => expect(endpoints.aiDisconnect).toHaveBeenCalled())
    await waitFor(() => expect(invalidate).toHaveBeenCalledWith({ queryKey: ['ai-status'] }))
  })

  it('shows a broken connection with its error, and offers to connect again', () => {
    renderWithProviders(<AIStatusNote status={{ ...cloud, account: 'acct-123', last_error: 'twillingate cloud refused the grant (invalid_grant)' }} />)
    expect(screen.getByText(/disconnected/)).toBeInTheDocument()
    expect(screen.getByText(/refused the grant/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Connect again' })).toBeEnabled()
    expect(screen.getByRole('button', { name: 'Disconnect' })).toBeEnabled()
  })

  it('reports a refused connect and stays on the page', async () => {
    const user = userEvent.setup()
    const { toast } = await import('sonner')
    vi.mocked(endpoints.aiConnect).mockRejectedValue(new ApiError(504, 'twillingate cloud is unavailable'))
    renderWithProviders(<AIStatusNote status={cloud} />)
    await user.click(screen.getByRole('button', { name: 'Connect' }))
    await waitFor(() => expect(toast.error).toHaveBeenCalled())
    expect(assign).not.toHaveBeenCalled()
  })
})
