import { useId, useState, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ChevronDownIcon } from 'lucide-react'
import LoadError from '@/components/projects/LoadError'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { draftTakesMinVolume, type AlertDraft, type DraftEdits } from '@/lib/alert-draft'
import { TEMPLATES } from '@/lib/alert-wizard'
import { conditionTypes, describeSource, minVolumeHint, TEMPLATE_DEFAULTS } from '@/lib/alerts'
import type { Alert } from '@/lib/api'
import { dashboardsQuery, eventNamesQuery } from '@/lib/queries'
import { resolve } from '@/lib/ranges'
import { errorProps, Field } from './Field'

type Template = NonNullable<Alert['template']>

/** The event a page view is stored under: the only one a path narrows in event_count and no_events (a conversion step's path narrows any event). The event list leaves out `$` names, so it is offered on its own. */
const PAGE_VIEW = '$page_view'

/** One event field of a template, and the path field that narrows it: with `viewsOnly`, only while the event is a page view (event_count, no_events); otherwise any event (a conversion step, whose events carry their last view's path). */
interface EventField {
  key: string
  label: string
  path?: { key: string; label: string; viewsOnly: boolean }
  /** The empty choice's label, when the event may be left empty. */
  every?: string
}

const EVENT_FIELDS: Record<Template, EventField[]> = {
  event_count: [{ key: 'event', label: 'Event', path: { key: 'path', label: 'Page path', viewsOnly: true } }],
  unique_people: [{ key: 'event', label: 'Event', every: 'Any event' }],
  conversion: [
    { key: 'from_event', label: 'From event', path: { key: 'from_path', label: 'From page path', viewsOnly: false } },
    { key: 'to_event', label: 'To event', path: { key: 'to_path', label: 'To page path', viewsOnly: false } },
  ],
  no_events: [{ key: 'event', label: 'Event', path: { key: 'path', label: 'Page path', viewsOnly: true } }],
}

/** The people choice of a template: its field and values with their names (the first the default). */
const PEOPLE_FIELDS: Partial<Record<Template, { key: string; choices: [string, string][] }>> = {
  unique_people: { key: 'who', choices: [['actors', 'Visitors'], ['users', 'Signed-in users']] },
  conversion: { key: 'people', choices: [['actor', 'Visitors'], ['user', 'Signed-in users']] },
}

/** The one condition selector's choices: a threshold's comparison or a change's direction. */
type Choice = 'below' | 'above' | 'drop' | 'rise' | 'either'
const CHOICES: [Choice, string][] = [
  ['below', 'is below'],
  ['above', 'is above'],
  ['drop', 'drops by at least'],
  ['rise', 'rises by at least'],
  ['either', 'changes by at least'],
]

function choiceOf(d: AlertDraft): Choice {
  return d.conditionType === 'change' ? d.direction : d.op
}

/** The draft inputs a choice sets: the condition type with its comparison or its direction (the other inputs kept, so switching back restores them). */
function choicePatch(c: Choice): DraftEdits {
  return c === 'below' || c === 'above' ? { conditionType: 'threshold', op: c } : { conditionType: 'change', direction: c }
}

/** The window's days, when the text is whole days; null otherwise. */
function windowDays(text: string): number | null {
  const n = Number(text)
  return text.trim() !== '' && Number.isInteger(n) && n >= 1 ? n : null
}

/** A threshold's window as the sentence ends: `a day`, `over 7 days`. */
function windowPhrase(text: string): string {
  const n = windowDays(text)
  if (n === null) return 'over the window'
  return n === 1 ? 'a day' : `over ${n} days`
}

/** What a change compares with, as the selector offers it, pluralized by the window. */
function againstLabels(text: string): Record<AlertDraft['against'], string> {
  const n = windowDays(text)
  const span = n === null ? 'period' : n === 1 ? 'day' : `${n} days`
  return { previous: `the previous ${span}`, week_ago: `the same ${span} a week earlier` }
}

/** A description as the middle of a sentence reads it: `Count of a stat query` as `count of a stat query`. */
function lowerFirst(s: string): string {
  return s.charAt(0).toLowerCase() + s.slice(1)
}

/** A text part of the sentence, with the spaces around it that the sentence's text needs (read aloud, copied); a flex container lays them out as nothing. */
function Words({ children }: { children: ReactNode }) {
  return (
    <>
      {' '}
      <span>{children}</span>{' '}
    </>
  )
}

/** A number input with what follows it (`%`, `over 7 days.`), kept on one line so a unit or the window never wraps away from its number. */
function Figure({ children }: { children: ReactNode }) {
  return <span className="inline-flex items-center gap-1.5 whitespace-nowrap">{children}</span>
}

/** The condition's selector and its figure, together on a line while they fit; a long selector takes its own line rather than leave its figure on the next. */
function Condition({ children, narrow = false }: { children: ReactNode; narrow?: boolean }) {
  // `narrow`: a threshold's `is below`/`is above` take a set width on a phone so the figure fits beside them.
  const width = narrow ? ' [&_[data-slot=native-select-wrapper]]:w-28 sm:[&_[data-slot=native-select-wrapper]]:w-fit' : ''
  return <span className={`inline-flex max-w-full min-w-0 flex-wrap items-center gap-2${width}`}>{children}</span>
}

interface Props {
  projectId: number
  /** The alert the rule is of: a saved one, or the wizard's blank with the draft's fields (`wizardAlert`). */
  alert: Alert
  draft: AlertDraft
  /** The errors to show, by draft key (`value`, `windowDays`, …) or template field key (`event`, …), as `shownIssues` gives them: the sentence's empty inputs all reading one line. */
  errors: Partial<Record<string, string>>
  /** Inputs as typed; a template's fields only the keys changed. */
  onChange: (patch: DraftEdits) => void
  /** The New alert wizard's **Watch** select; without it the source is fixed, and said as the heading (`Conversion rule`). */
  watch?: (template: Template) => void
}

/**
 * The rule of an alert as one sentence with its controls inline (docs/twillingate.md,
 * Alerts and Templates), shared by the New alert wizard and the alert's editor:
 * **Watch** (the template; a select in the wizard, a heading such as
 * `Conversion rule` otherwise), then `Alert me when the count of [Event]
 * [is below] [10] a day.`, a line saying when it is checked, and **More
 * options** (the people counted and the window, the paths narrowing an
 * event, the minimum volume where the server takes one), whose active
 * restrictions are listed beside it while it is closed. One selector picks
 * the condition: a threshold's comparison or a change's direction, a change
 * also saying what it is compared with; the selector and its number (with
 * its unit and window) stay on one line while they fit, the selector taking
 * a line of its own when they do not. On a phone a conversion's From event
 * and To event are labelled, full-width selects. A silence rule
 * reads `More than [6] hours pass without a [Event] event.` Event pickers
 * offer the names the project sent in the last 30 days, `$page_view` first
 * and the field's own value kept even when the list lacks it; a page path
 * narrows event_count and no_events only while the event is `$page_view`
 * (cleared when it changes away), and either conversion step always. The
 * sentence's errors read as one line under it, the first control's in the
 * sentence (every empty one sharing a line that names them all), each control
 * with one outlined and those the line describes pointing at it; More
 * options' read under their field, and it stays open while one has one.
 * Each control's `name` is its draft or field key.
 */
export default function RuleBuilder({ projectId, alert, draft, errors, onChange, watch }: Props) {
  const id = useId()
  const fid = (key: string) => `${id}-${key}`
  const template = alert.template
  const fields = draft.fields
  const tz = useQuery(dashboardsQuery).data?.timezone ?? 'UTC'
  const names = useQuery({ ...eventNamesQuery(projectId, resolve('30d', tz)), enabled: template !== undefined })
  const listed = [...new Set((names.data?.events ?? []).map((e) => e.name))].filter((n) => n !== PAGE_VIEW)
  const setField = (changed: Record<string, string>) => onChange({ fields: changed })
  const [userOpen, setUserOpen] = useState(false)

  // The one line under the sentence: the error of its first control that has one, controls built in the sentence's order.
  const lineId = fid('rule-error')
  let line: string | undefined
  /** A sentence control's error attributes: invalid while it has an error, described by the line when the line says it. */
  const sentenceError = (key: string) => {
    const e = errors[key]
    if (!e) return {}
    line ??= e
    return e === line ? { 'aria-invalid': true, 'aria-describedby': lineId } : { 'aria-invalid': true }
  }

  const eventSelect = (f: EventField) => {
    const value = fields[f.key] ?? ''
    const choices = [PAGE_VIEW, ...listed]
    if (value !== '' && !choices.includes(value)) choices.push(value)
    return (
      <NativeSelect
        key={f.key}
        id={fid(f.key)}
        name={f.key}
        aria-label={f.label}
        {...sentenceError(f.key)}
        className="max-w-full"
        value={value}
        onChange={(e) => {
          const next = e.target.value
          setField(f.path?.viewsOnly && next !== PAGE_VIEW ? { [f.key]: next, [f.path.key]: '' } : { [f.key]: next })
        }}
      >
        {(f.every !== undefined || value === '') && <NativeSelectOption value="">{f.every ?? 'Pick an event'}</NativeSelectOption>}
        {choices.map((c) => (
          <NativeSelectOption key={c} value={c}>
            {c}
          </NativeSelectOption>
        ))}
      </NativeSelect>
    )
  }

  const numberInput = (key: 'value' | 'percent' | 'hours', label: string, opts: { placeholder?: string; numeric?: boolean } = {}) => (
    <Input
      id={fid(key)}
      name={key}
      aria-label={label}
      inputMode={opts.numeric ? 'numeric' : 'decimal'}
      placeholder={opts.placeholder}
      autoComplete="off"
      // A placeholder is an example, lighter than a value would be.
      className="w-16 px-2.5 placeholder:text-muted-foreground/60"
      value={draft[key]}
      onChange={(e) => onChange({ [key]: e.target.value })}
      {...sentenceError(key)}
    />
  )

  const people = template ? PEOPLE_FIELDS[template] : undefined
  const who = people ? fields[people.key] || (TEMPLATE_DEFAULTS[template!]?.[people.key] ?? '') : ''
  const signedIn = people !== undefined && who === people.choices[1][0]

  // The sentence's subject, before the condition.
  let subject: ReactNode
  const silence = draft.conditionType === 'silence'
  switch (template) {
    case 'event_count':
      subject = (
        <>
          <Words>Alert me when the count of</Words>
          {eventSelect(EVENT_FIELDS.event_count[0])}
        </>
      )
      break
    case 'unique_people':
      subject = (
        <>
          <Words>{`Alert me when the number of ${signedIn ? 'signed-in users' : 'visitors'} doing`}</Words>
          {eventSelect(EVENT_FIELDS.unique_people[0])}
        </>
      )
      break
    case 'conversion': {
      // On a phone each step is a labelled, full-width select of its own line; from sm the sentence reads on: `from [signup] to [paid]`.
      const step = (f: EventField, word?: string) => (
        <div key={f.key} className="flex w-full min-w-0 flex-col gap-1.5 sm:contents [&_[data-slot=native-select-wrapper]]:w-full sm:[&_[data-slot=native-select-wrapper]]:w-fit">
          <Label htmlFor={fid(f.key)} className="sm:hidden">
            {f.label}
          </Label>
          {word && <span className="hidden sm:inline">{` ${word} `}</span>}
          {eventSelect(f)}
        </div>
      )
      subject = (
        <>
          {/* `from` ends the lead-in's own text, so it is spaced as a word, not as a control. */}
          {/* Below sm the labelled selects say it all; the lead-in stays for screen readers. */}
          {' '}
          <span className="sr-only sm:not-sr-only">
            Alert me when conversion<span className="hidden sm:inline"> from</span>
          </span>{' '}
          {step(EVENT_FIELDS.conversion[0])}
          {step(EVENT_FIELDS.conversion[1], 'to')}
        </>
      )
      break
    }
    case 'no_events':
      subject = null
      break
    default:
      subject = silence ? null : <Words>{`Alert me when the ${lowerFirst(describeSource(alert))}`}</Words>
  }

  let sentence: ReactNode
  if (silence) {
    // Built first, so its error is the line's first, as the control is.
    const hours = numberInput('hours', 'Hours without an event', { numeric: true })
    const what =
      template === 'no_events' ? (
        <>
          <Words>hours pass without a</Words>
          {eventSelect(EVENT_FIELDS.no_events[0])}
          <Words>event.</Words>
        </>
      ) : (
        <Words>{`hours pass without ${alert.where?.length ? 'an event matching the filters' : 'any event'}.`}</Words>
      )
    sentence = (
      <>
        <Words>Alert me when more than</Words>
        {hours}
        {what}
      </>
    )
  } else {
    const types = conditionTypes(alert.kind)
    const fraction = alert.unit === 'fraction'
    const choice = choiceOf(draft)
    const against = againstLabels(draft.windowDays)
    const operator =
      types.length > 1 ? (
        <NativeSelect id={fid('condition')} aria-label="Condition" value={choice} onChange={(e) => onChange(choicePatch(e.target.value as Choice))}>
          {CHOICES.map(([v, label]) => (
            <NativeSelectOption key={v} value={v}>
              {label}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      ) : (
        <Words>{draft.op === 'above' ? 'is above' : 'is below'}</Words>
      )
    sentence = (
      <>
        {subject}
        {draft.conditionType === 'threshold' ? (
          <Condition narrow>
            {operator}
            <Figure>
              {numberInput('value', 'Threshold', { placeholder: fraction ? '20' : '10' })}
              {fraction && <span>%</span>}
              <Words>{`${windowPhrase(draft.windowDays)}.`}</Words>
            </Figure>
          </Condition>
        ) : (
          <>
            <Condition>
              {operator}
              <Figure>
                {numberInput('percent', 'Percent')}
                <span>%</span>
              </Figure>
            </Condition>
            <Words>compared with</Words>
            <NativeSelect id={fid('against')} aria-label="Compared with" className="max-w-full" value={draft.against} onChange={(e) => onChange({ against: e.target.value as AlertDraft['against'] })}>
              <NativeSelectOption value="previous">{against.previous}</NativeSelectOption>
              <NativeSelectOption value="week_ago">{against.week_ago}</NativeSelectOption>
            </NativeSelect>
          </>
        )}
      </>
    )
  }

  // More options, in pairs on two columns: the people and the window, the paths (a conversion's from and to side by side), then the minimum volume across both with its hint; each only where the rule has it.
  const options: ReactNode[] = []
  const summary: string[] = []
  if (people) {
    options.push(
      <Field key="people" id={fid(people.key)} label="People">
        <NativeSelect id={fid(people.key)} name={people.key} className="w-full" value={who} onChange={(e) => setField({ [people.key]: e.target.value })}>
          {people.choices.map(([v, label]) => (
            <NativeSelectOption key={v} value={v}>
              {label}
            </NativeSelectOption>
          ))}
        </NativeSelect>
      </Field>
    )
    if (signedIn) summary.push('Signed-in users')
  }
  if (!silence) {
    options.push(
      <Field key="window" id={fid('windowDays')} label="Window" error={errors.windowDays}>
        <div className="flex min-w-0 items-center gap-2">
          <Input
            id={fid('windowDays')}
            name="windowDays"
            inputMode="numeric"
            autoComplete="off"
            className="w-24"
            value={draft.windowDays}
            onChange={(e) => onChange({ windowDays: e.target.value })}
            {...errorProps(fid('windowDays'), errors.windowDays)}
          />
          <span className="text-sm text-muted-foreground">days</span>
        </div>
      </Field>
    )
  }
  for (const f of template ? EVENT_FIELDS[template] : []) {
    const p = f.path
    if (!p || (p.viewsOnly && fields[f.key] !== PAGE_VIEW)) continue
    const value = fields[p.key] ?? ''
    options.push(
      <Field key={p.key} id={fid(p.key)} label={p.label}>
        <Input id={fid(p.key)} name={p.key} value={value} placeholder="Every page" autoComplete="off" onChange={(e) => setField({ [p.key]: e.target.value })} />
      </Field>
    )
    if (value) summary.push(template === 'conversion' ? `${p.key === 'from_path' ? 'from' : 'to'} ${value}` : value)
  }
  if (alert.kind !== '' && draftTakesMinVolume(alert, draft)) {
    options.push(
      <div key="volume" className="min-w-0 sm:col-span-2">
        <Field id={fid('minVolume')} label="Minimum volume" hint={minVolumeHint(alert.kind, draft.conditionType, alert.read)} error={errors.minVolume}>
          <Input
            id={fid('minVolume')}
            name="minVolume"
            inputMode="numeric"
            autoComplete="off"
            className="w-24"
            value={draft.minVolume}
            onChange={(e) => onChange({ minVolume: e.target.value })}
            {...errorProps(fid('minVolume'), errors.minVolume)}
          />
        </Field>
      </div>
    )
    const v = Number(draft.minVolume)
    if (draft.minVolume.trim() !== '' && v > 0) summary.push(`minimum ${draft.minVolume.trim()}`)
  }
  // An error inside opens it and keeps it open, so a preview asked for shows what stops it. A close asked meanwhile is ignored (it would collapse the panel under the input being fixed).
  const held = Boolean(errors.windowDays || errors.minVolume)
  const open = userOpen || held

  const source = template ? TEMPLATES.find((t) => t.id === template)?.title : { stat: 'Stat query', funnel: 'Funnel query', silence: 'No events' }[alert.kind as string]

  return (
    <div className="flex min-w-0 flex-col gap-5">
      {watch && template ? (
        <div className="flex min-w-0 flex-col gap-1.5 sm:flex-row sm:items-center sm:gap-3">
          <Label htmlFor={fid('watch')}>Watch</Label>
          <NativeSelect id={fid('watch')} value={template} onChange={(e) => watch(e.target.value as Template)}>
            {TEMPLATES.map((t) => (
              <NativeSelectOption key={t.id} value={t.id}>
                {t.title}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        </div>
      ) : (
        source && (
          <h4 className="text-sm font-semibold">{source} rule</h4>
        )
      )}
      {template && names.error && !names.data && <LoadError what="the event names" error={names.error} onRetry={() => void names.refetch()} />}
      <div className="flex min-w-0 flex-col gap-2">
        <div
          role="group"
          aria-label="Rule"
          className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-2 text-base md:text-sm [&_[data-slot=native-select-wrapper]]:max-w-full [&_[data-slot=native-select-wrapper]]:min-w-0"
        >
          {sentence}
        </div>
        {line && (
          <p id={lineId} className="text-sm [overflow-wrap:anywhere] text-destructive">
            {line}
          </p>
        )}
        <p className="text-sm text-muted-foreground">
          {silence ? 'Checked hourly using the time events reach the server.' : 'Checked daily using complete UTC days through yesterday.'}
        </p>
      </div>
      {options.length > 0 && (
        <Collapsible open={open} onOpenChange={(o) => setUserOpen(o || held)} className="group/options flex min-w-0 flex-col gap-3">
          <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
            <CollapsibleTrigger asChild>
              <button type="button" className="-mx-1 flex items-center gap-1 rounded-md px-1 py-0.5 text-sm font-medium hover:text-foreground/80 focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-none">
                <ChevronDownIcon aria-hidden className="size-4 -rotate-90 text-muted-foreground transition-transform group-data-[state=open]/options:rotate-0" />
                More options
              </button>
            </CollapsibleTrigger>
            {!open && summary.length > 0 && <span className="min-w-0 text-sm [overflow-wrap:anywhere] text-muted-foreground">{summary.join(' · ')}</span>}
          </div>
          <CollapsibleContent className="grid min-w-0 grid-cols-1 gap-4 rounded-lg border p-4 sm:grid-cols-2 [&_[data-slot=native-select-wrapper]]:w-full">
            {options}
          </CollapsibleContent>
        </Collapsible>
      )}
    </div>
  )
}
