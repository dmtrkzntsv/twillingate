import { describe, expect, it } from 'vitest'
import { formAfter, formNameProblem, formSnippet, spamDeletion } from './forms'

describe('formNameProblem', () => {
  it('takes what the ingest path takes, and says nothing while empty', () => {
    for (const ok of ['', 'contact', 'sign-up_2', 'a'.repeat(64)]) expect(formNameProblem(ok)).toBe('')
    for (const bad of ['Contact', 'sign up', 'a/b', '$x', 'é', 'a'.repeat(65)]) expect(formNameProblem(bad)).not.toBe('')
  })
})

describe('formAfter', () => {
  const names = ['a', 'b', 'c', 'd']
  it('names the form before the new place, empty for first', () => {
    expect(formAfter(names, 'c', 0)).toBe('')
    expect(formAfter(names, 'a', 1)).toBe('b')
    expect(formAfter(names, 'a', 3)).toBe('d')
    expect(formAfter(names, 'd', 1)).toBe('a')
    expect(formAfter(names, 'b', 99)).toBe('d')
  })
})

describe('formSnippet', () => {
  it("is today's contact snippet for a form with no fields", () => {
    expect(formSnippet('contact')).toBe(`<form data-twillingate-form="contact">
  <input name="email" type="email" required>
  <textarea name="message"></textarea>
  <button>Send</button>
</form>`)
  })

  it('names the form and one control per field, escaped', () => {
    expect(formSnippet('signup', ['email', 'company', 'a"b'])).toBe(`<form data-twillingate-form="signup">
  <input name="email" type="email" required>
  <input name="company">
  <input name="a&quot;b">
  <button>Send</button>
</form>`)
  })
})

describe('spamDeletion', () => {
  const spamAt = '2026-12-01T10:00:00Z'
  const archivedAt = '2026-11-20T10:00:00Z'
  const day = (r: ReturnType<typeof spamDeletion>) => (r.kind === 'date' ? r.date.toISOString().slice(0, 10) : r.kind)

  it('dates a spam row by its spam deadline', () => {
    expect(day(spamDeletion(spamAt, undefined, 30, 30))).toBe('2026-12-31')
  })
  it('takes the earlier of the spam and archived deadlines', () => {
    expect(day(spamDeletion(spamAt, archivedAt, 30, 30))).toBe('2026-12-20')
    expect(day(spamDeletion(spamAt, archivedAt, 5, 30))).toBe('2026-12-06')
  })
  it('keeps the archived deadline when spam is kept forever', () => {
    expect(day(spamDeletion(spamAt, archivedAt, null, 30))).toBe('2026-12-20')
    expect(day(spamDeletion(spamAt, archivedAt, 0, 30))).toBe('2026-12-20')
  })
  it('has no date when nothing purges it', () => {
    expect(day(spamDeletion(spamAt, undefined, null, 30))).toBe('never')
    expect(day(spamDeletion(spamAt, archivedAt, null, null))).toBe('never')
  })
  it('is unknown while a deadline that applies is unknown', () => {
    expect(day(spamDeletion(spamAt, undefined, undefined, 30))).toBe('unknown')
    expect(day(spamDeletion(spamAt, archivedAt, 30, undefined))).toBe('unknown')
    // The archived setting does not apply to a row never archived.
    expect(day(spamDeletion(spamAt, undefined, 30, undefined))).toBe('2026-12-31')
  })
})
