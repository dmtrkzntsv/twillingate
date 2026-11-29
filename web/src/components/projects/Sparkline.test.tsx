import { describe, expect, it } from 'vitest'
import { render } from '@testing-library/react'
import Sparkline, { DayTip, dayTip } from './Sparkline'

describe('dayTip', () => {
  it("says a day's events in full, rounded, and the day", () => {
    expect(dayTip({ day: '2026-11-28', n: 1240 })).toEqual({ value: '1,240 events', when: 'Nov 28' })
    expect(dayTip({ day: '2026-11-28', n: 123456.6 })).toEqual({ value: '123,457 events', when: 'Nov 28' })
    expect(dayTip({ day: '2026-11-01', n: 1 }).value).toBe('1 event')
    expect(dayTip({ day: '2026-11-01', n: 0 }).value).toBe('0 events')
  })
})

describe('DayTip', () => {
  it('shows the hovered day, its count over the day', () => {
    const { container } = render(<DayTip active payload={[{ payload: { day: '2026-11-28', n: 1240 } }]} />)
    const tip = container.querySelector('[data-spark-tip]')!
    expect(tip.firstElementChild).toHaveTextContent(/^1,240 events$/)
    expect(tip.lastElementChild).toHaveTextContent('Nov 28')
  })

  it('shows nothing while no day is hovered', () => {
    expect(render(<DayTip active={false} payload={[{ payload: { day: '2026-11-28', n: 1 } }]} />).container).toBeEmptyDOMElement()
    expect(render(<DayTip active payload={[]} />).container).toBeEmptyDOMElement()
  })
})

describe('Sparkline', () => {
  it('is hidden from screen readers', () => {
    const { container } = render(<Sparkline series={[{ day: '2026-11-28', views: 1, events: 2, measures: 0, checks: 0, total_bytes: null }]} />)
    expect(container.firstElementChild).toHaveAttribute('aria-hidden', 'true')
  })
})
