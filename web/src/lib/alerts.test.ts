import { describe, expect, it } from 'vitest'
import type { Alert, AlertCondition } from './api'
import {
  alertSource,
  breachedSince,
  checkBlocked,
  conditionTypes,
  definitionKey,
  describeCondition,
  shortCondition,
  describeSource,
  formatAlertValue,
  inputToThreshold,
  formatAge,
  listValueText,
  recentSeries,
  ruleSentence,
  ruleSentenceParts,
  volumeFloorText,
  windowText,
  warningsText,
  warningText,
  snoozeUntil,
  stateLabel,
  minVolumeHint,
  takesMinVolume,
  thresholdToInput,
} from './alerts'

const below: AlertCondition = { type: 'threshold', op: 'below', value: 0.03 }

function alert(over: Partial<Alert> = {}): Alert {
  return {
    id: 1,
    project_id: 3,
    name: 'a',
    kind: 'stat',
    unit: 'count',
    query: { type: 'stat' },
    read: { metric: 'count' },
    condition: below,
    window_days: 1,
    min_volume: 0,
    paused: false,
    snoozed_until: '',
    state: 'ok',
    reason: '',
    last_value: null,
    last_value_text: '—',
    last_evaluated_at: '',
    last_day: '',
    check_requested_at: '',
    check_pending: false,
    recent: [],
    created_at: '',
    updated_at: '',
    archived_at: '',
    ...over,
  }
}

describe('formatAlertValue', () => {
  it('formats by unit', () => {
    expect(formatAlertValue('count', 1240)).toBe('1,240')
    expect(formatAlertValue('fraction', 0.034)).toBe('3.4%')
    expect(formatAlertValue('number', 2.5)).toBe('2.5')
    expect(formatAlertValue('number', 2.456)).toBe('2.46')
    expect(formatAlertValue('hours', 7.9)).toBe('7 h')
    expect(formatAlertValue('hours', 0.75)).toBe('45 min')
  })
  it('floors an age at 0, as the server does, so a clock ahead of the check never reads negative', () => {
    expect(formatAlertValue('hours', -9.27)).toBe('<1 min')
    expect(formatAlertValue('hours', -0.01)).toBe('<1 min')
  })
  it('says a dash for nothing', () => {
    for (const u of ['count', 'fraction', 'number', 'hours', ''] as const) expect(formatAlertValue(u, null)).toBe('—')
  })
})

describe('threshold input', () => {
  it('shows a fraction as a percent without float noise', () => {
    expect(thresholdToInput('fraction', 0.07)).toBe('7')
    expect(thresholdToInput('count', 5)).toBe('5')
  })
  it('reads the input back in the unit', () => {
    expect(inputToThreshold('fraction', '3')).toBe(0.03)
    expect(inputToThreshold('count', '12')).toBe(12)
    expect(inputToThreshold('count', '')).toBeNull()
    expect(inputToThreshold('count', 'abc')).toBeNull()
    expect(inputToThreshold('count', 'Infinity')).toBeNull()
  })
  it('round-trips a saved value unchanged', () => {
    for (const v of [0.035, 0.07, 0.03, 0.0001, 0.123]) {
      expect(inputToThreshold('fraction', thresholdToInput('fraction', v))).toBe(v)
    }
  })
})

describe('describeCondition', () => {
  it('describes thresholds in the read unit', () => {
    expect(describeCondition({ condition: below, unit: 'fraction', window_days: 7 })).toBe('below 3% over 7 days')
    expect(
      describeCondition({ condition: { type: 'threshold', op: 'above', value: 1200 }, unit: 'count', window_days: 1 }),
    ).toBe('above 1,200 over 1 day')
    expect(
      describeCondition({ condition: { type: 'threshold', op: 'below', value: 0.035 }, unit: 'fraction', window_days: 1 }),
    ).toBe('below 3.5% over 1 day')
    expect(
      describeCondition({ condition: { type: 'threshold', op: 'above', value: 2.456 }, unit: 'number', window_days: 2 }),
    ).toBe('above 2.46 over 2 days')
    expect(
      describeCondition({ condition: { type: 'threshold', op: 'below', value: 0.5 }, unit: 'count', window_days: 1 }),
    ).toBe('below 0.5 over 1 day')
  })
  it('describes changes', () => {
    const c = (direction: 'drop' | 'rise' | 'either', against: 'previous' | 'week_ago'): AlertCondition => ({
      type: 'change',
      direction,
      percent: 30,
      against,
    })
    expect(describeCondition({ condition: c('drop', 'previous'), unit: 'count', window_days: 7 })).toBe(
      'drops 30% against the 7 days before',
    )
    expect(describeCondition({ condition: c('rise', 'week_ago'), unit: 'count', window_days: 1 })).toBe(
      'rises 30% against the same day a week earlier',
    )
    expect(describeCondition({ condition: c('drop', 'previous'), unit: 'count', window_days: 1 })).toBe(
      'drops 30% against the day before',
    )
    expect(describeCondition({ condition: c('either', 'week_ago'), unit: 'count', window_days: 7 })).toBe(
      'moves 30% against the same 7 days a week earlier',
    )
  })
  it('describes changes in short for the list', () => {
    const c = (direction: 'drop' | 'rise' | 'either', against: 'previous' | 'week_ago'): AlertCondition => ({
      type: 'change',
      direction,
      percent: 30,
      against,
    })
    expect(shortCondition({ condition: c('drop', 'week_ago'), unit: 'count', window_days: 1 })).toBe('drops ≥30% vs a week earlier')
    expect(shortCondition({ condition: c('rise', 'previous'), unit: 'count', window_days: 1 })).toBe('rises ≥30% vs the day before')
    expect(shortCondition({ condition: c('drop', 'previous'), unit: 'count', window_days: 7 })).toBe('drops ≥30% vs the 7 days before')
    expect(shortCondition({ condition: c('either', 'week_ago'), unit: 'count', window_days: 7 })).toBe('moves ≥30% vs a week earlier')
    expect(shortCondition({ condition: below, unit: 'fraction', window_days: 7 })).toBe('below 3% over 7 days')
    expect(shortCondition({ condition: { type: 'silence', hours: 6 }, unit: 'hours', window_days: 1 })).toBe('no event for 6 hours')
  })
  it('describes silence', () => {
    expect(describeCondition({ condition: { type: 'silence', hours: 6 }, unit: 'hours', window_days: 1 })).toBe(
      'no event for 6 hours',
    )
    expect(describeCondition({ condition: { type: 'silence', hours: 1 }, unit: 'hours', window_days: 1 })).toBe(
      'no event for 1 hour',
    )
  })
  it('says nothing for a broken alert, whose condition has no type the console knows', () => {
    const broken = { type: '' } as unknown as AlertCondition
    expect(describeCondition({ condition: broken, unit: '', window_days: 0 })).toBe('')
    const unknown = { type: 'forecast' } as unknown as AlertCondition
    expect(describeCondition({ condition: unknown, unit: 'count', window_days: 7 })).toBe('')
  })
})

describe('describeSource', () => {
  const tpl = (template: Alert['template'], fields: Record<string, string>, over: Partial<Alert> = {}) =>
    describeSource(alert({ template, fields, ...over }))
  it('describes templates', () => {
    expect(tpl('event_count', { event: 'signup' })).toBe('Count of signup')
    expect(tpl('event_count', { event: '$page_view', path: '/pricing' })).toBe('Count of $page_view on /pricing')
    expect(tpl('unique_people', { event: 'signup' })).toBe('Visitors doing signup')
    expect(tpl('unique_people', { event: 'signup', who: 'users' })).toBe('Signed-in users doing signup')
    expect(tpl('unique_people', {})).toBe('Visitors')
    expect(tpl('conversion', { from_event: 'signup_start', to_event: 'signup_done' })).toBe(
      'Conversion from signup_start to signup_done',
    )
    expect(tpl('conversion', { from_event: 'a', to_event: 'b', people: 'user' })).toBe(
      'Conversion from a to b (signed-in users)',
    )
    expect(tpl('conversion', { from_event: '$page_view', from_path: '/a', to_event: 'signup', to_path: '/b' })).toBe(
      'Conversion from $page_view on /a to signup on /b',
    )
    expect(tpl('conversion', { from_event: '$form_submit', from_path: '/contact', to_event: 'paid' })).toBe(
      'Conversion from $form_submit on /contact to paid',
    )
    expect(tpl('no_events', { event: 'heartbeat' })).toBe('Events named heartbeat')
    expect(tpl('no_events', { event: '$page_view', path: '/x' })).toBe('Events named $page_view on /x')
  })
  it('describes the rest', () => {
    expect(describeSource(alert({ kind: 'funnel', read: { step: 'Paid' } }))).toBe('Funnel step Paid over the first step')
    expect(describeSource(alert({ kind: 'funnel', read: { step: 'Paid', from: 'previous' } }))).toBe(
      'Funnel step Paid over the step before',
    )
    expect(describeSource(alert({ read: { metric: 'bounce_rate' } }))).toBe('bounce_rate of a stat query')
    expect(describeSource(alert({ kind: 'silence', where: [{}, {}] }))).toBe('Events matching 2 filters')
    expect(describeSource(alert({ kind: 'silence', where: [{}] }))).toBe('Events matching 1 filter')
    expect(describeSource(alert({ kind: 'silence', where: [] }))).toBe('Every event')
    expect(describeSource(alert({ kind: 'silence' }))).toBe('Every event')
    expect(describeSource(alert({ kind: '', unit: '' }))).toBe('A definition that no longer holds')
    expect(describeSource(alert({ kind: '', unit: '', template: 'event_count', fields: { event: 'checkout' } }))).toBe('A definition that no longer holds')
  })
})

describe('alertSource', () => {
  it('sends the template alone', () => {
    expect(alertSource(alert({ template: 'event_count', fields: { event: 'x' }, query: { a: 1 } }))).toEqual({
      template: 'event_count',
      fields: { event: 'x' },
    })
  })
  it('sends where alone for a silence alert', () => {
    const where = [{ column: 'event_name', op: 'eq', values: ['x'] }]
    expect(alertSource(alert({ kind: 'silence', where, query: { a: 1 } }))).toEqual({ where })
  })
  it('sends query and read for a stat', () => {
    expect(alertSource(alert({ query: { a: 1 }, read: { metric: 'count' } }))).toEqual({
      query: { a: 1 },
      read: { metric: 'count' },
    })
  })
  it('sends an empty where for a silence alert of every event', () => {
    expect(alertSource(alert({ kind: 'silence', where: undefined }))).toEqual({ where: [] })
  })
})

describe('takesMinVolume', () => {
  const change: AlertCondition = { type: 'change', direction: 'drop', percent: 30, against: 'previous' }
  it('follows the server rule', () => {
    expect(takesMinVolume('stat', below, { metric: 'count' })).toBe(false)
    expect(takesMinVolume('stat', below, { metric: 'ratio', volume: 'count' })).toBe(true)
    expect(takesMinVolume('funnel', below, { step: 'x' })).toBe(true)
    expect(takesMinVolume('silence', { type: 'silence', hours: 6 }, {})).toBe(false)
    expect(takesMinVolume('stat', change, { metric: 'count' })).toBe(true)
    expect(takesMinVolume('', below, {})).toBe(false)
  })
})

describe('conditionTypes', () => {
  it('limits a kind to its conditions', () => {
    expect(conditionTypes('silence')).toEqual(['silence'])
    expect(conditionTypes('stat')).toEqual(['threshold', 'change'])
    expect(conditionTypes('funnel')).toEqual(['threshold', 'change'])
    expect(conditionTypes('')).toEqual([])
  })
})

describe('breachedSince', () => {
  const r = (at: string, outcome: Alert['recent'][number]['outcome']) => ({ at, value: 1, outcome })
  it('finds the start of the newest breached run, skipping no_data', () => {
    const recent = [r('t3', 'breached'), r('t2', 'no_data'), r('t1', 'breached'), r('t0', 'ok')]
    expect(breachedSince(alert({ state: 'breached', recent }))).toBe('t1')
  })
  it('stops at an ok evaluation; a failure or a broken one carries the breach on', () => {
    const recent = [r('t3', 'breached'), r('t2', 'ok'), r('t1', 'breached')]
    expect(breachedSince(alert({ state: 'breached', recent }))).toBe('t3')
    const carried = [r('t3', 'broken'), r('t2', 'error'), r('t1', 'breached'), r('t0', 'ok')]
    expect(breachedSince(alert({ state: 'breached', recent: carried }))).toBe('t1')
  })
  it('is null when the run fills a full recent with no ok before it, since the breach began earlier', () => {
    const full = Array.from({ length: 14 }, (_, i) => r(`t${13 - i}`, i % 3 === 1 ? 'no_data' : 'breached'))
    expect(breachedSince(alert({ state: 'breached', recent: full }))).toBeNull()
    // A short recent is every evaluation there is: the run's oldest is when it began.
    expect(breachedSince(alert({ state: 'breached', recent: full.slice(0, 13) }))).toBe('t1')
    // An ok as the 14th ends the run inside recent.
    expect(breachedSince(alert({ state: 'breached', recent: [...full.slice(0, 13), r('t0', 'ok')] }))).toBe('t1')
  })
  it('is null unless breached', () => {
    expect(breachedSince(alert({ state: 'ok', recent: [r('t1', 'breached')] }))).toBeNull()
    expect(breachedSince(alert({ state: 'breached', recent: [] }))).toBeNull()
  })
})

describe('snoozeUntil', () => {
  it('adds the choice to now, in UTC', () => {
    const now = new Date('2026-11-26T10:00:00.123Z')
    expect(snoozeUntil(now, '1h')).toBe('2026-11-26T11:00:00Z')
    expect(snoozeUntil(now, '1d')).toBe('2026-11-27T10:00:00Z')
    expect(snoozeUntil(now, '1w')).toBe('2026-12-03T10:00:00Z')
  })
})

describe('stateLabel', () => {
  it('names each state as the badge does', () => {
    expect(stateLabel('pending')).toBe('Pending')
    expect(stateLabel('ok')).toBe('OK')
    expect(stateLabel('breached')).toBe('Breached')
    expect(stateLabel('no_data')).toBe('No data')
    expect(stateLabel('broken')).toBe('Broken')
    expect(stateLabel('paused')).toBe('Paused')
    expect(stateLabel('snoozed')).toBe('Snoozed')
  })
  it('names a state it does not know as it is sent', () => {
    expect(stateLabel('muted' as Alert['state'])).toBe('muted')
  })
})

describe('definitionKey', () => {
  it('is the same across a rename, a pause, a snooze or a new updated_at, and differs for any part of the definition', () => {
    const a = alert({ template: 'event_count', fields: { event: 'signup' } })
    const k = definitionKey(a)
    expect(definitionKey({ ...a, name: 'x', paused: true, state: 'paused', snoozed_until: '2026-12-01T00:00:00Z', updated_at: '2026-11-26T09:00:00Z' })).toBe(k)
    const changes: Partial<Alert>[] = [
      { condition: { ...below, value: 0.04 } },
      { window_days: 14 },
      { min_volume: 10 },
      { fields: { event: 'paid' } },
      { template: undefined },
      { query: { type: 'stat', event: 'paid' } },
      { read: { metric: 'actors' } },
      { where: [] },
    ]
    for (const c of changes) expect(definitionKey({ ...a, ...c })).not.toBe(k)
  })
})

describe('checkBlocked', () => {
  it('says why an archived, paused or snoozed alert is not checked, archived first', () => {
    expect(checkBlocked(alert({ archived_at: '2026-11-20T10:00:00Z', paused: true }))).toBe('Archived alerts are not checked')
    expect(checkBlocked(alert({ paused: true, state: 'paused', snoozed_until: '2026-12-01T00:00:00Z' }))).toBe('Paused alerts are not checked')
    expect(checkBlocked(alert({ state: 'snoozed', snoozed_until: '2026-12-01T00:00:00Z' }))).toBe('Snoozed alerts are not checked')
    expect(checkBlocked(alert({ paused: true, state: 'paused' }), true)).toBe('Alerts of an archived project are not checked')
    expect(checkBlocked(alert({ archived_at: '2026-11-20T10:00:00Z' }), true)).toBe('Archived alerts are not checked')
    expect(checkBlocked(alert({ state: 'breached' }), false)).toBeNull()
  })
  it('is null for an alert that may be checked', () => {
    expect(checkBlocked(alert({ state: 'breached' }))).toBeNull()
  })
})

describe('warningText', () => {
  const never = (name: string) => `\`${name}\` has never been sent by this project; the alert reads no_data until it is`
  it('says an event the project never sent as Never sent yet, any other warning as the server words it', () => {
    expect(warningText(never('signup'))).toBe('Never sent yet: signup')
    expect(warningText('something else')).toBe('something else')
  })
  it('joins the events never sent into one line, the other warnings after it', () => {
    expect(warningsText([never('signup'), 'something else', never('paid')])).toEqual(['Never sent yet: signup, paid', 'something else'])
    expect(warningsText(['something else'])).toEqual(['something else'])
    expect(warningsText([])).toEqual([])
  })
})

describe('ruleSentence', () => {
  const fraction = { unit: 'fraction' as const, kind: 'funnel' as const, read: { step: '2', from: 'start' as const } }
  it.each<[string, Partial<Alert>, string]>([
    [
      'a conversion template, its people and paths',
      { ...fraction, template: 'conversion', fields: { from_event: 'signup', to_event: 'activated' }, condition: { type: 'threshold', op: 'below', value: 0.5 }, window_days: 7 },
      'Alert when visitor conversion from signup to activated is below 50% over 7 days.',
    ],
    [
      'a conversion of signed-in users with a path on each step',
      { ...fraction, template: 'conversion', fields: { from_event: '$page_view', from_path: '/pricing', to_event: 'paid', to_path: '/thanks', people: 'user' }, condition: { type: 'threshold', op: 'above', value: 0.2 }, window_days: 7 },
      'Alert when signed-in user conversion from $page_view on /pricing to paid on /thanks is above 20% over 7 days.',
    ],
    [
      'an event count a day',
      { template: 'event_count', fields: { event: 'signup' }, condition: { type: 'threshold', op: 'below', value: 0.5 } },
      'Alert when the count of signup is below 0.5 a day.',
    ],
    [
      'an event count on a path, dropping against the day before',
      { template: 'event_count', fields: { event: '$page_view', path: '/pricing' }, condition: { type: 'change', direction: 'drop', percent: 30, against: 'previous' } },
      'Alert when the count of $page_view on /pricing drops by at least 30% compared with the previous day.',
    ],
    [
      'unique people of any event, moving against a week earlier',
      { template: 'unique_people', fields: {}, read: { metric: 'actors' }, condition: { type: 'change', direction: 'either', percent: 25, against: 'week_ago' }, window_days: 7 },
      'Alert when the number of visitors changes by at least 25% compared with the same 7 days a week earlier.',
    ],
    [
      'signed-in users doing an event, rising',
      { template: 'unique_people', fields: { event: 'invite', who: 'users' }, condition: { type: 'change', direction: 'rise', percent: 10, against: 'previous' }, window_days: 2 },
      'Alert when the number of signed-in users doing invite rises by at least 10% compared with the previous 2 days.',
    ],
    ['an agent-made stat', { condition: { type: 'threshold', op: 'below', value: 50 } }, 'Alert when the count of a stat query is below 50 a day.'],
    [
      'a no-events template on a path',
      { kind: 'silence', unit: 'hours', template: 'no_events', fields: { event: '$page_view', path: '/' }, condition: { type: 'silence', hours: 6 } },
      'Alert when more than 6 hours pass without a $page_view event on /.',
    ],
    ['an agent-made silence, one hour', { kind: 'silence', unit: 'hours', where: [], condition: { type: 'silence', hours: 1 } }, 'Alert when more than 1 hour passes without any event.'],
    [
      'an agent-made silence with filters',
      { kind: 'silence', unit: 'hours', where: [{ field: 'event', op: 'eq', value: 'x' }], condition: { type: 'silence', hours: 6 } },
      'Alert when more than 6 hours pass without an event matching the filters.',
    ],
  ])('says %s', (_what, over, said) => {
    expect(ruleSentence(alert(over))).toBe(said)
  })

  it('says nothing of a broken alert', () => {
    expect(ruleSentence(alert({ kind: '', condition: { type: '' } as unknown as AlertCondition }))).toBe('')
  })
})

describe('windowText', () => {
  it.each<[string, number, string]>([
    ['2026-11-28', 1, 'Nov 28 UTC'],
    ['2026-11-28', 7, 'Nov 22–28 UTC'],
    ['2026-11-05', 7, 'Oct 30 – Nov 5 UTC'],
    ['2027-01-03', 7, 'Dec 28, 2026 – Jan 3, 2027 UTC'],
    ['', 7, ''],
    ['2026-11-28', 0, ''],
  ])('says %s over %i days as %s', (day, days, said) => {
    expect(windowText(day, days)).toBe(said)
  })
})

describe('formatAge', () => {
  it.each<[number, string]>([
    [0, '<1 min'],
    [0.01, '<1 min'],
    [-9.3, '<1 min'],
    [1 / 60, '1 min'],
    [0.35, '21 min'],
    [0.75, '45 min'],
    [59.9 / 60, '59 min'],
    [1, '1 h'],
    [7.9, '7 h'],
    [47.99, '47 h'],
    [48, '2 days'],
    [100, '4 days'],
  ])('says an age of %s hours as %s', (hours, said) => {
    expect(formatAge(hours)).toBe(said)
  })
})

describe('listValueText', () => {
  it("says a silence alert's event age at its check, with the formatter the card and the history use", () => {
    expect(listValueText({ kind: 'silence', last_value: 0, last_value_text: 'last event 0m ago' })).toBe('<1 min at check')
    expect(listValueText({ kind: 'silence', last_value: 7.4, last_value_text: 'last event 7h ago' })).toBe('7 h at check')
    expect(listValueText({ kind: 'silence', last_value: null, last_value_text: '—' })).toBe('—')
  })
  it("says a metric alert's value as the server words it", () => {
    expect(listValueText({ kind: 'funnel', last_value: 0.161, last_value_text: '16.1%' })).toBe('16.1%')
  })
})

describe('ruleSentenceParts', () => {
  it('sets apart the condition of a threshold, a change and a silence rule', () => {
    const conversion = alert({ kind: 'funnel', unit: 'fraction', read: { step: '2', from: 'start' }, template: 'conversion', fields: { from_event: 'signup', to_event: 'activated' }, condition: { type: 'threshold', op: 'below', value: 0.5 }, window_days: 7 })
    expect(ruleSentenceParts(conversion)).toEqual(['Alert when visitor conversion from signup to activated is ', 'below 50%', ' over 7 days.'])
    const change = alert({ template: 'event_count', fields: { event: 'signup' }, condition: { type: 'change', direction: 'drop', percent: 30, against: 'previous' } })
    expect(ruleSentenceParts(change)).toEqual(['Alert when the count of signup ', 'drops by at least 30%', ' compared with the previous day.'])
    const silence = alert({ kind: 'silence', unit: 'hours', template: 'no_events', fields: { event: 'signup' }, condition: { type: 'silence', hours: 6 } })
    expect(ruleSentenceParts(silence)).toEqual(['Alert when ', 'more than 6 hours', ' pass without a signup event.'])
  })
  it('has none for a broken alert', () => {
    expect(ruleSentenceParts(alert({ kind: '', condition: { type: '' } as unknown as AlertCondition }))).toBeNull()
  })
})

describe('volumeFloorText', () => {
  const conversion = { kind: 'funnel' as const, unit: 'fraction' as const, read: { step: '2', from: 'start' as const }, template: 'conversion' as const, condition: below }
  it.each<[string, Partial<Alert>, string]>([
    ['a conversion', { ...conversion, fields: { from_event: 'signup', to_event: 'paid' }, min_volume: 25 }, 'Fewer than 25 visitors at signup gives a No data result.'],
    [
      'a conversion of signed-in users from a path',
      { ...conversion, fields: { from_event: '$page_view', from_path: '/pricing', to_event: 'paid', people: 'user' }, min_volume: 1500 },
      'Fewer than 1,500 signed-in users at $page_view on /pricing gives a No data result.',
    ],
    ['an agent funnel', { kind: 'funnel', unit: 'fraction', read: { step: '3', from: 'start' }, min_volume: 10 }, 'Fewer than 10 people at the first step gives a No data result.'],
    ['an agent funnel against the step before', { kind: 'funnel', unit: 'fraction', read: { step: '3', from: 'previous' }, min_volume: 10 }, 'Fewer than 10 people at the step before gives a No data result.'],
    ['a rate with a volume metric', { unit: 'fraction', read: { metric: 'bounce_rate', volume: 'visits' }, min_volume: 50 }, 'A visits under 50 gives a No data result.'],
    ['a change on a count', { condition: { type: 'change', direction: 'drop', percent: 30, against: 'previous' }, min_volume: 20 }, 'Under 20 in the comparison period gives a No data result.'],
  ])('says it for %s', (_what, over, said) => {
    expect(volumeFloorText(alert(over))).toBe(said)
  })
  it('says nothing without one, or where the server takes none', () => {
    expect(volumeFloorText(alert({ ...conversion, fields: { from_event: 'signup', to_event: 'paid' }, min_volume: 0 }))).toBe('')
    // A threshold on a count: its value is what is watched.
    expect(volumeFloorText(alert({ min_volume: 25 }))).toBe('')
    expect(volumeFloorText(alert({ kind: 'silence', unit: 'hours', condition: { type: 'silence', hours: 6 }, min_volume: 25 }))).toBe('')
  })
})

describe('minVolumeHint', () => {
  it.each<[string, Alert['kind'], AlertCondition['type'], Alert['read'], string]>([
    ['a funnel from its first step', 'funnel', 'threshold', { step: '2', from: 'start' }, 'Skip checks with fewer than this many people at the first step. 0 turns this off.'],
    ['a funnel without a from', 'funnel', 'change', { step: '2' }, 'Skip checks with fewer than this many people at the first step. 0 turns this off.'],
    ['a funnel against the step before', 'funnel', 'threshold', { step: '3', from: 'previous' }, 'Skip checks with fewer than this many people at the step before the one read. 0 turns this off.'],
    ['a stat with a volume metric', 'stat', 'threshold', { metric: 'bounce_rate', volume: 'visits' }, 'Skip checks with fewer than this many visits in the window. 0 turns this off.'],
    // The volume metric is what is measured even for a change, not the comparison.
    ['a change on a stat with a volume metric', 'stat', 'change', { metric: 'bounce_rate', volume: 'visits' }, 'Skip checks with fewer than this many visits in the window. 0 turns this off.'],
    ['a change on a count', 'stat', 'change', { metric: 'count' }, 'Applies to the comparison period. 0 turns this off.'],
  ])('says what it counts for %s', (_what, kind, type, read, said) => {
    expect(minVolumeHint(kind, type, read)).toBe(said)
  })
  it('says nothing where the server takes none', () => {
    expect(minVolumeHint('stat', 'threshold', { metric: 'count' })).toBe('')
    expect(minVolumeHint('silence', 'silence', {})).toBe('')
    expect(minVolumeHint('', 'threshold', {})).toBe('')
  })
})

describe('recentSeries', () => {
  const at = (i: number) => `2026-11-${String(28 - i).padStart(2, '0')}T06:00:00Z`
  /** `recent` newest first, from values oldest first. */
  const recent = (...rows: [number | null, Alert['recent'][number]['outcome']][]): Alert['recent'] =>
    rows.map(([value, outcome], i) => ({ at: at(rows.length - 1 - i), value, outcome })).reverse()

  it('turns the newest-first readings oldest first, marking the newest one, without reordering the cache', () => {
    const r = recent([19.3, 'breached'], [19, 'breached'], [16.1, 'breached'])
    const before = JSON.stringify(r)
    const s = recentSeries(alert({ unit: 'number', recent: r, condition: { type: 'threshold', op: 'below', value: 50 } }))!
    expect(s.points.map((p) => p.value)).toEqual([19.3, 19, 16.1])
    expect(s.points.every((p) => p.breached)).toBe(true)
    expect(s.latest).toBe(2)
    expect(JSON.stringify(r)).toBe(before)
  })

  it('breaks the line at a check with no value, a failed and a broken one, and marks the newest reading', () => {
    const s = recentSeries(alert({ recent: recent([5, 'ok'], [null, 'no_data'], [3, 'error'], [6, 'ok'], [2, 'broken'], [7, 'breached'], [null, 'error']) }))!
    expect(s.points.map((p) => p.value)).toEqual([5, null, null, 6, null, 7, null])
    expect(s.latest).toBe(5)
    expect(s.points[5].breached).toBe(true)
  })

  it("scales a threshold rule to its threshold too, and labels it in the alert's unit", () => {
    const s = recentSeries(alert({ unit: 'fraction', kind: 'funnel', read: { step: '2', from: 'start' }, recent: recent([0.19, 'breached'], [0.161, 'breached']), condition: { type: 'threshold', op: 'below', value: 0.5 } }))!
    expect(s.threshold).toBe(0.5)
    expect(s.thresholdLabel).toBe('50% threshold')
    expect(s.domain[0]).toBeGreaterThanOrEqual(0)
    expect(s.domain[0]).toBeLessThan(0.161)
    expect(s.domain[1]).toBeGreaterThan(0.5)
  })

  it("draws a change rule's readings alone, its percent being of a comparison", () => {
    const s = recentSeries(alert({ recent: recent([1500, 'ok'], [900, 'breached']), condition: { type: 'change', direction: 'drop', percent: 30, against: 'previous' } }))!
    expect(s.threshold).toBeNull()
    expect(s.thresholdLabel).toBe('')
    expect(s.domain[0]).toBeLessThan(900)
    expect(s.domain[1]).toBeGreaterThan(1500)
  })

  it('gives a flat line room above and below', () => {
    const s = recentSeries(alert({ recent: recent([4, 'ok'], [4, 'ok']), condition: { type: 'change', direction: 'drop', percent: 30, against: 'previous' } }))!
    expect(s.domain[0]).toBeLessThan(4)
    expect(s.domain[1]).toBeGreaterThan(4)
  })

  it('draws nothing with fewer than two readings, nor for a silence or a broken alert', () => {
    expect(recentSeries(alert({ recent: recent([5, 'ok'], [null, 'no_data'], [3, 'error']) }))).toBeNull()
    expect(recentSeries(alert({ kind: 'silence', unit: 'hours', condition: { type: 'silence', hours: 6 }, recent: recent([1, 'ok'], [2, 'ok']) }))).toBeNull()
    expect(recentSeries(alert({ kind: '', recent: recent([1, 'ok'], [2, 'ok']) }))).toBeNull()
  })
})
