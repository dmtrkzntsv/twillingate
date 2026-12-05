import { describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { Project } from '@/lib/api'
import { renderWithProviders } from '@/test/render'
import SpamFilterCard from './SpamFilterCard'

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
