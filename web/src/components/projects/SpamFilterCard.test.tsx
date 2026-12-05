import { describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { AIStatus, Project } from '@/lib/api'
import { renderWithProviders } from '@/test/render'
import SpamFilterCard, { AIStatusNote } from './SpamFilterCard'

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
    expect(screen.getByText(/twillingate cloud/)).toBeInTheDocument()
    expect(screen.getByText(/not connected/)).toBeInTheDocument()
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
