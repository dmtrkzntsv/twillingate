import { beforeEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { draftOf, type AlertDraft } from '@/lib/alert-draft'
import { endpoints, type Alert } from '@/lib/api'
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

/** The rule's words, its controls left out (a select's options are text too). */
function words() {
  const rule = screen.getByRole('group', { name: 'Rule' }).cloneNode(true) as HTMLElement
  rule.querySelectorAll('select').forEach((el) => el.remove())
  return rule.textContent!.replace(/\s+/g, ' ').trim()
}

const conversion = (fields: Record<string, string>) =>
  alert({ kind: 'funnel', unit: 'fraction', template: 'conversion', fields, condition: { type: 'threshold', op: 'below', value: 0.2 }, window_days: 7 })

describe('RuleBuilder', () => {
  it('reads a conversion rule as one sentence, its source fixed and said as text', () => {
    show(conversion({ from_event: 'signup', to_event: 'paid' }))
    expect(screen.queryByLabelText('Watch')).toBeNull()
    expect(screen.getByText('Conversion')).toBeInTheDocument()
    expect(words()).toBe('Alert me when conversion from to % over 7 days.')
    expect(screen.getByLabelText('Threshold')).toHaveValue('20')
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

  it('says each error under the sentence, tied to its control', () => {
    show(conversion({ from_event: 'signup' }), { value: '' }, { to_event: 'Pick an event', value: 'Enter a number' })
    const to = screen.getByLabelText('To event')
    const value = screen.getByLabelText('Threshold')
    expect(to).toHaveAttribute('aria-invalid', 'true')
    expect(document.getElementById(to.getAttribute('aria-describedby')!)).toHaveTextContent('Pick an event')
    expect(document.getElementById(value.getAttribute('aria-describedby')!)).toHaveTextContent('Enter a number')
    expect(screen.getByLabelText('From event')).not.toHaveAttribute('aria-invalid')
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
