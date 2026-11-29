import { describe, expect, it } from 'vitest'
import { render } from '@testing-library/react'
import type { Alert } from '@/lib/api'
import AlertSparkline, { CheckTip, checkTip } from './AlertSparkline'

type Recent = Alert['recent']

// The browser's time, as the tooltip says it.
const time = new Intl.DateTimeFormat('en-US', { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })

describe('AlertSparkline', () => {
  it('draws nothing with fewer than two values', () => {
    const recent: Recent = [
      { at: '2026-11-26T06:00:00Z', value: 4, outcome: 'ok' },
      { at: '2026-11-25T06:00:00Z', value: null, outcome: 'no_data' },
    ]
    const { container } = render(<AlertSparkline recent={recent} unit="count" />)
    expect(container).toBeEmptyDOMElement()
  })

  it('draws the values, hidden from screen readers, with a red dot on each breached one', () => {
    const recent: Recent = [
      { at: '2026-11-26T06:00:00Z', value: 2, outcome: 'breached' },
      { at: '2026-11-25T06:00:00Z', value: 9, outcome: 'ok' },
      { at: '2026-11-24T06:00:00Z', value: 3, outcome: 'breached' },
    ]
    const before = JSON.stringify(recent)
    const { container } = render(<AlertSparkline recent={recent} unit="count" />)
    const chart = container.firstElementChild!
    expect(chart).toHaveAttribute('aria-hidden', 'true')
    expect(chart.querySelectorAll('circle[data-breached]')).toHaveLength(2)
    // The list's cache is not reordered in place.
    expect(JSON.stringify(recent)).toBe(before)
  })
})

describe('checkTip', () => {
  it("says a check's value in the alert's unit and when it was made, in the browser's time", () => {
    const at = '2026-11-28T21:48:00Z'
    expect(checkTip({ at, value: 0.1614, outcome: 'ok' }, 'fraction')).toEqual({ value: '16.1%', note: '', alarm: false, when: time.format(new Date(at)) })
    expect(checkTip({ at, value: 1240, outcome: 'ok' }, 'count').value).toBe('1,240')
    expect(checkTip({ at, value: 3, outcome: 'ok' }, 'hours').value).toBe('3 h')
  })

  it('names the outcome unless OK, breached and failed checks in red, and leaves out a value there is none of', () => {
    const at = '2026-11-28T21:48:00Z'
    expect(checkTip({ at, value: 2, outcome: 'breached' }, 'count')).toMatchObject({ value: '2', note: 'Breached', alarm: true })
    expect(checkTip({ at, value: null, outcome: 'no_data' }, 'count')).toMatchObject({ value: '', note: 'No data', alarm: false })
    expect(checkTip({ at, value: null, outcome: 'error' }, 'count')).toMatchObject({ value: '', note: 'Error', alarm: true })
    expect(checkTip({ at, value: null, outcome: 'broken' }, 'count')).toMatchObject({ value: '', note: 'Broken', alarm: false })
  })
})

describe('CheckTip', () => {
  const check = { at: '2026-11-28T21:48:00Z', value: 0.161, outcome: 'breached' as const, breached: true }

  it('shows the hovered check: its value and outcome over when it was made', () => {
    const { container } = render(<CheckTip active payload={[{ payload: check }]} unit="fraction" />)
    const tip = container.querySelector('[data-spark-tip]')!
    expect(tip.firstElementChild).toHaveTextContent('16.1% · Breached')
    expect(tip.lastElementChild).toHaveTextContent(time.format(new Date(check.at)))
    expect(tip).toHaveClass('whitespace-nowrap', 'bg-popover/95')
  })

  it('shows nothing while no point is hovered', () => {
    expect(render(<CheckTip active={false} payload={[{ payload: check }]} unit="fraction" />).container).toBeEmptyDOMElement()
    expect(render(<CheckTip active payload={[]} unit="fraction" />).container).toBeEmptyDOMElement()
  })
})
