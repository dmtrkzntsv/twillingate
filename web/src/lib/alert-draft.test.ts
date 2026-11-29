import { describe, expect, it } from 'vitest'
import { alert, brokenAlert } from '@/test/alerts'
import { addEdits, definitionChanged, draftIssues, draftOf, draftWith, missingLine, patchOf, previewBody, savedAsPreviewed, shownIssues } from './alert-draft'

const rate = () =>
  alert({ unit: 'fraction', read: { metric: 'rate', volume: 'count' }, condition: { type: 'threshold', op: 'below', value: 0.03 }, window_days: 7, min_volume: 100 })

const template = () =>
  alert({
    template: 'event_count',
    fields: { event: 'signup' },
    query: { type: 'stat', event: 'signup' },
    read: { metric: 'count' },
    condition: { type: 'change', direction: 'drop', percent: 30, against: 'previous' },
  })

describe('draftOf', () => {
  it('writes the alert as the inputs show it, a fraction threshold as a percent', () => {
    const d = draftOf(rate())
    expect(d).toMatchObject({ name: 'Signups', conditionType: 'threshold', op: 'below', value: '3', windowDays: '7', minVolume: '100' })
  })

  it('gives the condition types the alert lacks their defaults', () => {
    const d = draftOf(rate())
    expect(d).toMatchObject({ direction: 'drop', percent: '30', against: 'previous' })
  })
})

describe('draftWith', () => {
  it('is the saved draft with no edits', () => {
    expect(draftWith(template(), null)).toEqual(draftOf(template()))
  })

  it("lays the template fields touched over the latest alert's, so a save sends another client's change to an untouched one", () => {
    const before = alert({ template: 'conversion', kind: 'funnel', unit: 'fraction', fields: { from_event: 'visit', to_event: 'signup' } })
    const edits = addEdits({ fields: { to_event: 'paid' } }, { name: 'Paid conversion' })
    // Another client changed from_event meanwhile, and the list was read again.
    const after = { ...before, fields: { from_event: 'landing', to_event: 'signup' } }
    const d = draftWith(after, edits)
    expect(d.fields).toEqual({ from_event: 'landing', to_event: 'paid' })
    expect(d.name).toBe('Paid conversion')
    expect(patchOf(after, d)).toEqual({ name: 'Paid conversion', fields: { from_event: 'landing', to_event: 'paid' } })
  })

  it('merges the fields of two edits key by key, keeping a field emptied', () => {
    const a = alert({ template: 'event_count', fields: { event: '$page_view', path: '/pricing' } })
    const edits = addEdits({ fields: { event: 'paid', path: '' } }, { fields: { event: 'signup' } })
    expect(edits.fields).toEqual({ event: 'signup', path: '' })
    expect(draftWith(a, edits).fields).toEqual({ event: 'signup', path: '' })
    expect(patchOf(a, draftWith(a, edits))).toEqual({ fields: { event: 'signup' } })
  })
})

describe('patchOf', () => {
  it('is empty with no edits', () => {
    expect(patchOf(alert(), draftOf(alert()))).toEqual({})
    expect(patchOf(rate(), draftOf(rate()))).toEqual({})
    expect(patchOf(template(), draftOf(template()))).toEqual({})
  })

  it('sends the name alone when only it changed', () => {
    expect(patchOf(alert(), { ...draftOf(alert()), name: 'Sign-ups' })).toEqual({ name: 'Sign-ups' })
  })

  it("sends a fraction threshold's value back as a fraction", () => {
    expect(patchOf(rate(), { ...draftOf(rate()), value: '4' })).toEqual({ condition: { type: 'threshold', op: 'below', value: 0.04 } })
  })

  it('sends the whole change condition when the type switches', () => {
    const a = alert()
    expect(patchOf(a, { ...draftOf(a), conditionType: 'change', percent: '25' })).toEqual({
      condition: { type: 'change', direction: 'drop', percent: 25, against: 'previous' },
    })
  })

  it('leaves min_volume out for a stat threshold with no volume', () => {
    const a = alert()
    expect(patchOf(a, { ...draftOf(a), minVolume: '20' })).toEqual({})
    // A change condition takes it.
    expect(patchOf(a, { ...draftOf(a), conditionType: 'change', minVolume: '20' })).toMatchObject({ min_volume: 20 })
  })

  it('clears a kept minimum volume the new condition does not take', () => {
    const a = alert({ condition: { type: 'change', direction: 'drop', percent: 30, against: 'previous' }, min_volume: 50 })
    expect(patchOf(a, { ...draftOf(a), conditionType: 'threshold', value: '10' })).toEqual({
      condition: { type: 'threshold', op: 'below', value: 10 },
      min_volume: 0,
    })
  })

  it('sends a changed window', () => {
    expect(patchOf(rate(), { ...draftOf(rate()), windowDays: '14' })).toEqual({ window_days: 14 })
  })

  it('sends the fields whole, and nothing else, when a template field changed', () => {
    const a = alert({ template: 'conversion', kind: 'funnel', fields: { from_event: 'visit', to_event: 'signup', people: 'user' } })
    const d = draftOf(a)
    expect(patchOf(a, { ...d, fields: { ...d.fields, to_event: 'paid' } })).toEqual({ fields: { from_event: 'visit', to_event: 'paid', people: 'user' } })
  })

  it('counts an empty field as an absent one', () => {
    const a = alert({ template: 'unique_people', fields: { who: 'users' } })
    const d = draftOf(a)
    expect(patchOf(a, { ...d, fields: { ...d.fields, event: '' } })).toEqual({})
    expect(patchOf(a, { ...d, fields: { event: 'signup', who: 'users' } })).toEqual({ fields: { event: 'signup', who: 'users' } })
    expect(patchOf(a, { ...d, fields: { event: '', who: '' } })).toEqual({ fields: {} })
  })

  it("counts a template's default chosen explicitly as no change, and sends it as absent", () => {
    const visitors = alert({ template: 'unique_people', fields: { event: 'signup' } })
    const v = draftOf(visitors)
    expect(patchOf(visitors, { ...v, fields: { ...v.fields, who: 'actors' } })).toEqual({})
    expect(definitionChanged(visitors, { ...v, fields: { ...v.fields, who: 'actors' } })).toBe(false)
    const conv = alert({ template: 'conversion', kind: 'funnel', fields: { from_event: 'visit', to_event: 'signup' } })
    const c = draftOf(conv)
    expect(patchOf(conv, { ...c, fields: { ...c.fields, people: 'actor' } })).toEqual({})
    // Another field changed beside it: the default stays out of what is sent.
    expect(patchOf(conv, { ...c, fields: { ...c.fields, people: 'actor', to_event: 'paid' } })).toEqual({ fields: { from_event: 'visit', to_event: 'paid' } })
  })

  it('sends a field changed back to its default as absent', () => {
    const a = alert({ template: 'unique_people', fields: { event: 'signup', who: 'users' } })
    const d = draftOf(a)
    expect(patchOf(a, { ...d, fields: { ...d.fields, who: 'actors' } })).toEqual({ fields: { event: 'signup' } })
  })

  it('keeps a default the saved alert names, when another field changes', () => {
    const a = alert({ template: 'unique_people', fields: { event: 'signup', who: 'actors' } })
    const d = draftOf(a)
    expect(patchOf(a, { ...d, fields: { ...d.fields, event: 'paid' } })).toEqual({ fields: { event: 'paid', who: 'actors' } })
    // Dropping it (the people select never empties it, but the draft may) means the same alert.
    expect(patchOf(a, { ...d, fields: { event: 'signup' } })).toEqual({})
  })

  it("sends a silence alert's hours, without a window or a minimum volume", () => {
    const a = alert({ kind: 'silence', unit: 'hours', condition: { type: 'silence', hours: 6 }, window_days: 1 })
    expect(patchOf(a, { ...draftOf(a), hours: '12', windowDays: '3', minVolume: '5' })).toEqual({ condition: { type: 'silence', hours: 12 } })
  })

  it("sends only a broken alert's name", () => {
    const a = brokenAlert()
    expect(patchOf(a, draftOf(a))).toEqual({})
    expect(patchOf(a, { ...draftOf(a), name: 'Older funnel' })).toEqual({ name: 'Older funnel' })
  })
})

describe('definitionChanged', () => {
  it('is false for a rename and true for a condition, window, volume or field change', () => {
    const a = rate()
    expect(definitionChanged(a, { ...draftOf(a), name: 'x' })).toBe(false)
    expect(definitionChanged(a, { ...draftOf(a), value: '5' })).toBe(true)
    expect(definitionChanged(a, { ...draftOf(a), windowDays: '3' })).toBe(true)
    expect(definitionChanged(a, { ...draftOf(a), minVolume: '10' })).toBe(true)
    const t = template()
    expect(definitionChanged(t, { ...draftOf(t), fields: { event: 'paid' } })).toBe(true)
  })
})

describe('previewBody', () => {
  it("carries a template alert's template with the edited fields, and no query", () => {
    const a = template()
    const body = previewBody(a, { ...draftOf(a), fields: { event: 'paid' }, windowDays: '7' })
    expect(body).toEqual({
      template: 'event_count',
      fields: { event: 'paid' },
      condition: { type: 'change', direction: 'drop', percent: 30, against: 'previous' },
      window_days: 7,
      min_volume: 0,
    })
    expect(body).not.toHaveProperty('query')
  })

  it("carries a query alert's query and read, and min_volume only where taken", () => {
    const a = alert()
    expect(previewBody(a, { ...draftOf(a), value: '40' })).toEqual({
      query: a.query,
      read: a.read,
      condition: { type: 'threshold', op: 'below', value: 40 },
      window_days: 1,
    })
  })

  it("carries a silence alert's where and hours", () => {
    const where = [{ field: 'event', op: 'eq', value: 'signup' }]
    const a = alert({ kind: 'silence', unit: 'hours', where, condition: { type: 'silence', hours: 6 } })
    expect(previewBody(a, { ...draftOf(a), hours: '8' })).toEqual({ where, condition: { type: 'silence', hours: 8 } })
  })
})

describe('draftIssues', () => {
  it('has none for a saved alert', () => {
    expect(draftIssues(alert(), draftOf(alert()))).toEqual({})
    expect(draftIssues(rate(), draftOf(rate()))).toEqual({})
  })

  it('leaves the name to the editor', () => {
    const a = alert()
    expect(draftIssues(a, { ...draftOf(a), name: '  ' })).toEqual({})
  })

  it('tells an empty threshold (missing) from one that is not a number (invalid)', () => {
    const a = alert()
    expect(draftIssues(a, { ...draftOf(a), value: '' })).toEqual({ value: { kind: 'missing', message: 'Enter a threshold.' } })
    expect(draftIssues(a, { ...draftOf(a), value: 'abc' })).toEqual({ value: { kind: 'invalid', message: 'Enter the threshold as a number.' } })
  })

  it('refuses a percent of 0 or over 1000, and misses an empty one', () => {
    const a = alert({ condition: { type: 'change', direction: 'drop', percent: 30, against: 'previous' } })
    expect(draftIssues(a, { ...draftOf(a), percent: '0' }).percent).toEqual({ kind: 'invalid', message: 'Enter a percent above 0, up to 1000.' })
    expect(draftIssues(a, { ...draftOf(a), percent: '1001' }).percent?.kind).toBe('invalid')
    expect(draftIssues(a, { ...draftOf(a), percent: '' }).percent?.kind).toBe('missing')
    expect(draftIssues(a, { ...draftOf(a), percent: '1000' })).toEqual({})
  })

  it('refuses hours past 720, or not whole, and misses empty ones', () => {
    const a = alert({ kind: 'silence', unit: 'hours', condition: { type: 'silence', hours: 6 }, window_days: 0 })
    expect(draftIssues(a, { ...draftOf(a), hours: '721' }).hours).toEqual({ kind: 'invalid', message: 'Enter a whole number of hours from 1 to 720.' })
    expect(draftIssues(a, { ...draftOf(a), hours: '1.5' }).hours?.kind).toBe('invalid')
    expect(draftIssues(a, { ...draftOf(a), hours: ' ' }).hours?.kind).toBe('missing')
    // No window to judge for silence, even a stored 0.
    expect(draftIssues(a, draftOf(a))).toEqual({})
  })

  it('refuses a window of 31 days, and misses an emptied one, with the same line', () => {
    const message = 'Enter a whole number of days from 1 to 30.'
    expect(draftIssues(alert(), { ...draftOf(alert()), windowDays: '31' })).toEqual({ windowDays: { kind: 'invalid', message } })
    expect(draftIssues(alert(), { ...draftOf(alert()), windowDays: '0' })).toEqual({ windowDays: { kind: 'invalid', message } })
    expect(draftIssues(alert(), { ...draftOf(alert()), windowDays: '' })).toEqual({ windowDays: { kind: 'missing', message } })
  })

  it('refuses a minimum volume between 0 and 1, where one is taken', () => {
    expect(draftIssues(rate(), { ...draftOf(rate()), minVolume: '0.5' })).toEqual({ minVolume: { kind: 'invalid', message: 'Enter 0 for none, or a number of at least 1.' } })
    expect(draftIssues(rate(), { ...draftOf(rate()), minVolume: '0' })).toEqual({})
    expect(draftIssues(rate(), { ...draftOf(rate()), minVolume: '' }).minVolume?.kind).toBe('missing')
    // A stat threshold without volume does not take one.
    expect(draftIssues(alert(), { ...draftOf(alert()), minVolume: '0.5' })).toEqual({})
  })

  it.each(['Infinity', '1e400', '-Infinity'])('refuses %s in every numeric input, which a save would send as null', (text) => {
    const change = alert({ condition: { type: 'change', direction: 'drop', percent: 30, against: 'previous' } })
    const silence = alert({ kind: 'silence', unit: 'hours', condition: { type: 'silence', hours: 6 }, window_days: 0 })
    expect(draftIssues(rate(), { ...draftOf(rate()), minVolume: text }).minVolume?.kind).toBe('invalid')
    expect(draftIssues(rate(), { ...draftOf(rate()), value: text }).value?.kind).toBe('invalid')
    expect(draftIssues(change, { ...draftOf(change), percent: text }).percent?.kind).toBe('invalid')
    expect(draftIssues(silence, { ...draftOf(silence), hours: text }).hours?.kind).toBe('invalid')
    expect(draftIssues(alert(), { ...draftOf(alert()), windowDays: text }).windowDays?.kind).toBe('invalid')
  })

  it("misses each required event of a template, by its key", () => {
    const a = template()
    expect(draftIssues(a, { ...draftOf(a), fields: { event: '' } })).toEqual({ event: { kind: 'missing', message: 'Pick an event.' } })
    const c = alert({ kind: 'funnel', unit: 'fraction', template: 'conversion', fields: { from_event: 'visit' }, condition: { type: 'threshold', op: 'below', value: 0.2 } })
    expect(Object.keys(draftIssues(c, draftOf(c)))).toEqual(['to_event'])
    expect(Object.keys(draftIssues(c, { ...draftOf(c), fields: {} }))).toEqual(['from_event', 'to_event'])
    const u = alert({ template: 'unique_people', fields: {} })
    expect(draftIssues(u, draftOf(u))).toEqual({})
  })

  it('judges nothing of a broken alert', () => {
    const a = brokenAlert()
    expect(draftIssues(a, { ...draftOf(a), name: '' })).toEqual({})
  })
})

describe('missingLine', () => {
  it('names what the sentence lacks in one line', () => {
    expect(missingLine(['from_event', 'to_event', 'value'])).toBe('Pick both events and a threshold to preview.')
    expect(missingLine(['event'])).toBe('Pick an event to preview.')
    expect(missingLine(['to_event', 'value'])).toBe('Pick an event and a threshold to preview.')
    expect(missingLine(['value'])).toBe('Enter a threshold to preview.')
    expect(missingLine(['percent'])).toBe('Enter a percent to preview.')
    expect(missingLine(['hours'])).toBe('Enter the hours to preview.')
  })
})

describe('shownIssues', () => {
  const issues = {
    from_event: { kind: 'missing', message: 'Pick an event.' },
    to_event: { kind: 'missing', message: 'Pick an event.' },
    value: { kind: 'missing', message: 'Enter a threshold.' },
    windowDays: { kind: 'invalid', message: 'Enter a whole number of days from 1 to 30.' },
  } as const

  it('says nothing of an empty input, even one left, until a preview was asked for', () => {
    expect(shownIssues(issues, false, new Set(['from_event', 'to_event', 'value']))).toEqual({})
  })

  it("says a refused value once its input was left", () => {
    expect(shownIssues(issues, false, new Set(['windowDays']))).toEqual({ windowDays: 'Enter a whole number of days from 1 to 30.' })
  })

  it("gives every empty input of the sentence one line naming them all once a preview was asked for, the rest their own", () => {
    const line = 'Pick both events and a threshold to preview.'
    expect(shownIssues(issues, true, new Set())).toEqual({ from_event: line, to_event: line, value: line, windowDays: 'Enter a whole number of days from 1 to 30.' })
    expect(shownIssues({ value: issues.value, hours: { kind: 'invalid', message: 'x' } }, true, new Set())).toEqual({ value: 'Enter a threshold to preview.', hours: 'x' })
    // An empty input of More options reads its own line, under its field.
    expect(shownIssues({ windowDays: { kind: 'missing', message: 'w' } }, false, new Set(['windowDays']))).toEqual({})
    expect(shownIssues({ windowDays: { kind: 'missing', message: 'w' } }, true, new Set())).toEqual({ windowDays: 'w' })
  })
})

describe('savedAsPreviewed', () => {
  it('holds for the alert the patch made of the one previewed', () => {
    const a = alert()
    const d = { ...draftOf(a), value: '40' }
    expect(savedAsPreviewed({ ...a, ...patchOf(a, d) } as typeof a, previewBody(a, d))).toBe(true)
  })

  it('reads the condition field by field, in any order', () => {
    const a = alert()
    const d = { ...draftOf(a), value: '40' }
    expect(savedAsPreviewed({ ...a, condition: { value: 40, op: 'below', type: 'threshold' } }, previewBody(a, d))).toBe(true)
  })

  it('fails when another edit landed first: a window, a minimum volume, a condition', () => {
    const a = alert()
    const d = { ...draftOf(a), value: '40' }
    const body = previewBody(a, d)
    const saved = { ...a, ...patchOf(a, d) } as typeof a
    expect(savedAsPreviewed({ ...saved, window_days: 7 }, body)).toBe(false)
    expect(savedAsPreviewed({ ...saved, min_volume: 25 }, body)).toBe(false)
    expect(savedAsPreviewed({ ...saved, condition: { type: 'threshold', op: 'above', value: 40 } }, body)).toBe(false)
  })

  it("reads a template alert's fields as the server does, its rebuilt query aside", () => {
    const a = template()
    const d = { ...draftOf(a), fields: { event: 'paid' } }
    const body = previewBody(a, d)
    expect(savedAsPreviewed({ ...a, fields: { event: 'paid' }, query: { type: 'stat', event: 'paid', rebuilt: true } }, body)).toBe(true)
    expect(savedAsPreviewed({ ...a, fields: { event: 'other' } }, body)).toBe(false)
  })

  it("compares a silence alert's where, with no window", () => {
    const where = [{ field: 'event', op: 'eq', value: 'signup' }]
    const a = alert({ kind: 'silence', unit: 'hours', where, condition: { type: 'silence', hours: 6 }, window_days: 0 })
    const body = previewBody(a, { ...draftOf(a), hours: '12' })
    expect(savedAsPreviewed({ ...a, condition: { type: 'silence', hours: 12 } }, body)).toBe(true)
    expect(savedAsPreviewed({ ...a, condition: { type: 'silence', hours: 12 }, where: [] }, body)).toBe(false)
  })
})
