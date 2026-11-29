import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClientProvider } from '@tanstack/react-query'
import { draftOf, type AlertDraft } from '@/lib/alert-draft'
import { endpoints, type Alert } from '@/lib/api'
import { TooltipProvider } from '@/components/ui/tooltip'
import { alert } from '@/test/alerts'
import { renderWithProviders } from '@/test/render'
import RuleBuilder from './RuleBuilder'

beforeEach(() => {
  vi.restoreAllMocks()
  vi.spyOn(endpoints, 'dashboards').mockResolvedValue({ timezone: 'UTC' } as Awaited<ReturnType<typeof endpoints.dashboards>>)
  vi.spyOn(endpoints, 'eventNames').mockResolvedValue({ events: [{ family: 'product', name: 'signup', events: 4 }] })
})

function show(a: Alert, over: Partial<AlertDraft> = {}, errors: Partial<Record<string, string>> = {}) {
  const onChange = vi.fn()
  renderWithProviders(<RuleBuilder projectId={1} alert={a} draft={{ ...draftOf(a), ...over }} errors={errors} onChange={onChange} />)
  return onChange
}

/** The rule's words, its controls and a phone's labels left out (a select's options are text too). */
function words() {
  const rule = screen.getByRole('group', { name: 'Rule' }).cloneNode(true) as HTMLElement
  rule.querySelectorAll('select, label').forEach((el) => el.remove())
  return rule.textContent!.replace(/\s+/g, ' ').trim()
}

const conversion = (fields: Record<string, string>) =>
  alert({ kind: 'funnel', unit: 'fraction', template: 'conversion', fields, condition: { type: 'threshold', op: 'below', value: 0.2 }, window_days: 7 })

describe('RuleBuilder', () => {
  it('reads a conversion rule as one sentence, its source fixed and said as text', () => {
    show(conversion({ from_event: 'signup', to_event: 'paid' }))
    expect(screen.queryByLabelText('Watch')).toBeNull()
    expect(screen.getByRole('heading', { name: 'Conversion rule' })).toBeInTheDocument()
    expect(words()).toBe('Alert me when conversion from to % over 7 days.')
    expect(screen.getByLabelText('Threshold')).toHaveValue('20')
  })

  it("labels a conversion's steps on a phone, where each takes a full-width line, and reads them into the sentence from sm", () => {
    show(conversion({ from_event: 'signup', to_event: 'paid' }))
    for (const label of ['From event', 'To event']) {
      const select = screen.getByRole('combobox', { name: label })
      const step = select.closest('.sm\\:contents')!
      expect(step).toHaveClass('w-full')
      expect(within(step as HTMLElement).getByText(label, { selector: 'label' })).toHaveClass('sm:hidden')
    }
    // From sm, `from` ends the lead-in and `to` sits between the selects.
    expect(screen.getByText('from')).toHaveClass('hidden', 'sm:inline')
    expect(screen.getByText('Alert me when conversion')).toContainElement(screen.getByText('from'))
    // Below sm the lead-in is for screen readers only.
    expect(screen.getByText('Alert me when conversion')).toHaveClass('sr-only', 'sm:not-sr-only')
    expect(screen.getByText('to')).toHaveClass('hidden', 'sm:inline')
  })

  it("hints the minimum volume as the server measures it: a stat's volume metric, a funnel's step before", async () => {
    const user = userEvent.setup()
    const { unmount } = renderWithProviders(
      <RuleBuilder projectId={1} alert={alert({ unit: 'fraction', read: { metric: 'rate', volume: 'visits' } })} draft={{ ...draftOf(alert()), conditionType: 'change' }} errors={{}} onChange={vi.fn()} />
    )
    await user.click(screen.getByRole('button', { name: 'More options' }))
    expect(screen.getByText('Skip checks with fewer than this many visits in the window. 0 turns this off.')).toBeInTheDocument()
    unmount()
    show(alert({ kind: 'funnel', unit: 'fraction', read: { step: 'paid', from: 'previous' }, condition: { type: 'threshold', op: 'below', value: 0.2 } }))
    await user.click(screen.getByRole('button', { name: 'More options' }))
    expect(screen.getByText('Skip checks with fewer than this many people at the step before the one read. 0 turns this off.')).toBeInTheDocument()
  })

  it('keeps More options open when its error is fixed after a close was asked meanwhile', async () => {
    const user = userEvent.setup()
    const a = alert()
    const props = { projectId: 1, alert: a, draft: draftOf(a), onChange: vi.fn() }
    const { rerender, client } = renderWithProviders(<RuleBuilder {...props} errors={{ windowDays: 'Window must be 1 to 90 days.' }} />)
    const toggle = screen.getByRole('button', { name: 'More options' })
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    rerender(
      <QueryClientProvider client={client}>
        <TooltipProvider>
          <RuleBuilder {...props} errors={{}} />
        </TooltipProvider>
      </QueryClientProvider>
    )
    expect(screen.getByRole('button', { name: 'More options' })).toHaveAttribute('aria-expanded', 'true')
  })

  it('closes More options on request when no error holds it open', async () => {
    const user = userEvent.setup()
    show(alert())
    const toggle = screen.getByRole('button', { name: 'More options' })
    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    await user.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
  })

  it('keeps the condition with its number, unit and window, the number narrow', () => {
    show(conversion({ from_event: 'signup', to_event: 'paid' }))
    const value = screen.getByLabelText('Threshold')
    expect(value).toHaveClass('w-16')
    const figure = value.parentElement!
    expect(figure).toHaveClass('whitespace-nowrap')
    expect(figure).toHaveTextContent('% over 7 days.')
    // The selector and the figure wrap as a pair, the selector taking its own line only when they do not fit.
    expect(figure.parentElement).toContainElement(screen.getByLabelText('Condition'))
    expect(figure.parentElement).toHaveClass('flex-wrap')
  })

  it('pairs More options: People and Window, the two paths, then Minimum volume across both columns', async () => {
    show(conversion({ from_event: 'signup', to_event: 'paid' }))
    await userEvent.setup().click(screen.getByRole('button', { name: 'More options' }))
    const labels = [...document.querySelectorAll('[data-slot=collapsible-content] label')].map((l) => l.textContent)
    expect(labels).toEqual(['People', 'Window', 'From page path', 'To page path', 'Minimum volume'])
    expect(screen.getByLabelText('Minimum volume').closest('.sm\\:col-span-2')).not.toBeNull()
  })

  it('maps the one condition selector onto a threshold or a change', async () => {
    const onChange = show(alert())
    const user = userEvent.setup()
    const condition = screen.getByLabelText('Condition')
    expect(within(condition).getAllByRole('option').map((o) => o.textContent)).toEqual([
      'is below',
      'is above',
      'drops by at least',
      'rises by at least',
      'changes by at least',
    ])
    await user.selectOptions(condition, 'above')
    expect(onChange).toHaveBeenLastCalledWith({ conditionType: 'threshold', op: 'above' })
    await user.selectOptions(condition, 'either')
    expect(onChange).toHaveBeenLastCalledWith({ conditionType: 'change', direction: 'either' })
  })

  it('pluralizes what a change compares with by the window', () => {
    show(alert({ window_days: 7, condition: { type: 'change', direction: 'rise', percent: 10, against: 'previous' } }))
    expect(screen.getByLabelText('Condition')).toHaveValue('rise')
    expect(within(screen.getByLabelText('Compared with')).getAllByRole('option').map((o) => o.textContent)).toEqual([
      'the previous 7 days',
      'the same 7 days a week earlier',
    ])
  })

  it('says the empty inputs in one line under the sentence, each outlined and described by it', () => {
    const line = 'Pick an event and a threshold to preview.'
    show(conversion({ from_event: 'signup' }), { value: '' }, { to_event: line, value: line })
    const to = screen.getByLabelText('To event')
    const value = screen.getByLabelText('Threshold')
    expect(to).toHaveAttribute('aria-invalid', 'true')
    expect(value).toHaveAttribute('aria-invalid', 'true')
    const shown = screen.getByText(line)
    expect(to).toHaveAttribute('aria-describedby', shown.id)
    expect(value).toHaveAttribute('aria-describedby', shown.id)
    expect(screen.getByLabelText('From event')).not.toHaveAttribute('aria-invalid')
    expect(screen.getAllByText(/to preview\.$/)).toHaveLength(1)
  })

  it("says only the first control's error when several have their own, outlining them all", () => {
    show(conversion({ from_event: 'signup' }), { value: 'abc' }, { to_event: 'Pick an event to preview.', value: 'Enter the threshold as a number.' })
    expect(screen.getByText('Pick an event to preview.')).toBeInTheDocument()
    expect(screen.queryByText('Enter the threshold as a number.')).toBeNull()
    const value = screen.getByLabelText('Threshold')
    expect(value).toHaveAttribute('aria-invalid', 'true')
    expect(value).not.toHaveAttribute('aria-describedby')
  })

  it("says a More options field's error under it, not under the sentence", () => {
    show(alert(), { windowDays: '31' }, { windowDays: 'Enter a whole number of days from 1 to 30.' })
    const window = screen.getByLabelText('Window')
    expect(window).toHaveAttribute('aria-invalid', 'true')
    expect(document.getElementById(window.getAttribute('aria-describedby')!)).toHaveTextContent('Enter a whole number of days from 1 to 30.')
    expect(screen.getByRole('group', { name: 'Rule' }).parentElement!.querySelector('.text-destructive')).toBeNull()
  })

  it('shows the threshold placeholder as a muted hint, not outlined while empty and unmarked', () => {
    show(conversion({ from_event: 'signup', to_event: 'paid' }), { value: '' })
    const value = screen.getByLabelText('Threshold')
    expect(value).toHaveAttribute('placeholder', '20')
    expect(value).toHaveClass('placeholder:text-muted-foreground/60')
    expect(value).not.toHaveAttribute('aria-invalid')
  })

  it('lists the active restrictions beside the closed More options', async () => {
    show(conversion({ from_event: 'signup', from_path: '/pricing', to_event: 'paid', people: 'user' }), { minVolume: '25' })
    const user = userEvent.setup()
    expect(screen.getByText('Signed-in users · from /pricing · minimum 25')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'More options' }))
    expect(screen.getByRole('button', { name: 'More options' })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.queryByText('Signed-in users · from /pricing · minimum 25')).toBeNull()
    expect(screen.getByLabelText('From page path')).toHaveValue('/pricing')
    expect(screen.getByLabelText('To page path')).toHaveValue('')
  })

  it('offers no_events a page path only for page views', () => {
    show(alert({ kind: 'silence', unit: 'hours', template: 'no_events', fields: { event: '$page_view', path: '/' }, condition: { type: 'silence', hours: 6 } }))
    expect(words()).toBe('Alert me when more than hours pass without a event.')
    expect(screen.getByText('/')).toBeInTheDocument()
  })
})
