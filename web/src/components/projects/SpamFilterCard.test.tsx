import { describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { ApiError, type AIStatus, type Project } from '@/lib/api'
import { MemoryRouter } from 'react-router'
import { renderWithProviders } from '@/test/render'
import SpamFilterCard, { SENT } from './SpamFilterCard'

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
