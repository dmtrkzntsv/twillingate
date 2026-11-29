import { useEffect, useId, useRef, useState, type FocusEvent, type FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import type { AlertActions } from '@/hooks/use-alert-actions'
import {
  addEdits,
  conditionOf,
  definitionChanged,
  draftIssues,
  draftWith,
  patchOf,
  previewBody,
  savedAsPreviewed,
  shownIssues,
  type AlertDraft,
  type DraftEdits,
  type PreviewBody,
} from '@/lib/alert-draft'
import { nameError as checkName } from '@/lib/alert-wizard'
import { definitionKey, ruleSentence, warningsText } from '@/lib/alerts'
import { ApiError, type Alert } from '@/lib/api'
import { alertDraftPreviewQuery, alertPreviewQuery } from '@/lib/queries'
import { toastError } from '@/lib/toast-error'
import { showsQuery, ViewQuery } from './AlertDefinition'
import { BacktestAnswer } from './BacktestResult'
import { errorProps, Field } from './Field'
import RuleBuilder from './RuleBuilder'

const SCREEN_TITLES = { rule: 'Set the rule', preview: 'Historical preview' } as const

/** The alert as the draft would make it, for the rule sentence and the backtest's gaps: its condition, window and fields. */
function draftAlert(alert: Alert, draft: AlertDraft): Alert {
  const fields = Object.fromEntries(Object.entries(draft.fields).filter(([, v]) => v !== ''))
  return { ...alert, condition: conditionOf(alert, draft), window_days: Number(draft.windowDays), fields: alert.template ? fields : alert.fields }
}

interface EditorProps {
  projectId: number
  alert: Alert
  actions: AlertActions
  onClose: () => void
}

/**
 * The editor, mounted only while the dialog is open, so closing it discards
 * what was typed. The draft is the saved alert with the inputs touched over
 * it (a template's fields key by key), so a refetch bringing another edit
 * of an untouched input shows it, and a save never sends the old value
 * back. Two screens, as the New alert wizard's: **Set the rule** (Name,
 * then the rule builder, its source fixed) and **Historical preview** (the
 * backtest of exactly the definition a save would send, and the name). Its
 * button with something missing or wrong sends nothing: it says what, as
 * the wizard does, and focuses the first such input.
 */
function Editor({ projectId, alert, actions, onClose }: EditorProps) {
  const id = useId()
  const client = useQueryClient()
  const [screen, setScreen] = useState<'rule' | 'preview'>('rule')
  const [edits, setEdits] = useState<DraftEdits>({})
  const [nameRefusal, setNameRefusal] = useState('')
  const [refusal, setRefusal] = useState('')
  // Set by a refusal of the name, so the Name input takes focus once the fieldset lets it.
  const [focusName, setFocusName] = useState(false)
  // The clicks of the rule screen's button that found something missing or wrong since it was last fine (0: none, so an empty input says nothing); each moves the focus to the first input it marked.
  const [tries, setTries] = useState(0)
  // The inputs the user left, by each input's `name`: a value the server would refuse says why once its input is left.
  const [left, setLeft] = useState<ReadonlySet<string>>(new Set())
  const heading = useRef<HTMLHeadingElement>(null)
  const nameInput = useRef<HTMLInputElement>(null)
  const ruleForm = useRef<HTMLFormElement>(null)
  // Set from the first submit of a save until its answer, so a double click sends one update.
  const saving = useRef(false)
  // Set once a save succeeded, before the dialog is told to close: it stays on the screen it saved from through its close animation.
  const closing = useRef(false)
  // The preview body of the definition a save sends, from its start.
  const sentBody = useRef<PreviewBody | null>(null)
  const mounted = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  // Focus follows the screen: its heading, once the user moved to it (not on opening, where the dialog focuses Name).
  const shownScreen = useRef(screen)
  useEffect(() => {
    if (shownScreen.current === screen) return
    shownScreen.current = screen
    heading.current?.focus()
  }, [screen])
  // After the heading's effect, so a refused name wins the focus.
  useEffect(() => {
    if (!focusName || actions.pending) return
    setFocusName(false)
    nameInput.current?.focus()
  }, [focusName, actions.pending])
  useEffect(() => {
    if (tries > 0) ruleForm.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
  }, [tries])

  const draft = draftWith(alert, edits)
  const broken = alert.kind === ''
  const issues = draftIssues(alert, draft)
  const ruleInvalid = Object.keys(issues).length > 0
  // Empty or longer than the server takes.
  const nameInvalid = checkName(draft.name)
  const invalid = ruleInvalid || nameInvalid !== undefined
  const nameIssue = nameInvalid && { name: { kind: draft.name.trim() === '' ? ('missing' as const) : ('invalid' as const), message: nameInvalid } }
  const shown = shownIssues({ ...issues, ...nameIssue }, tries > 0, left)
  // The server's refusal of the name, else what is wrong with it, once shown.
  const nameError = nameRefusal || shown.name
  const patch = patchOf(alert, draft)
  const changed = Object.keys(patch).length > 0
  const defChanged = !broken && definitionChanged(alert, draft)
  // The backtest of the definition a save would send; a changed definition saves only once it answered.
  const body = defChanged && !ruleInvalid ? previewBody(alert, draft) : null
  // While its own save runs and the dialog closes, the saved alert (landing first) leaves nothing changed: the backtest shown stays the one saved.
  const shownBody = body ?? (saving.current || closing.current ? sentBody.current : null)
  const preview = useQuery({ ...alertDraftPreviewQuery(projectId, alert.id, shownBody ?? { id: alert.id }), enabled: screen === 'preview' && shownBody !== null })
  const previewed = !defChanged || (body !== null && preview.data !== undefined)
  // The saved alert moved under the draft until its definition is the draft's: nothing left to preview. Not
  // for this editor's own save, whose answer lands in the list before it resolves and the dialog closes.
  if (screen === 'preview' && !defChanged && !saving.current && !closing.current) setScreen('rule')

  const edit = (more: DraftEdits) => {
    if (more.name !== undefined) setNameRefusal('')
    setRefusal('')
    setEdits((e) => addEdits(e, more))
  }

  const save = async () => {
    if (!changed || invalid || !previewed || saving.current) return
    saving.current = true
    sentBody.current = body
    setNameRefusal('')
    setRefusal('')
    // A 409 is a taken name or an edit that landed first, and its message is no thing to match: only a save of the name alone is sure it means the name.
    const renameOnly = patch.name !== undefined && Object.keys(patch).length === 1
    const saved = await actions.update(alert.id, patch, {
      // A refused rename alone is said under Name, focused; any other refusal (a definition with it included) under the screen, as the server says it.
      onRefusal: (err) => {
        if (err instanceof ApiError && err.status === 409 && renameOnly) {
          setNameRefusal(err.message)
          setScreen('rule')
          setFocusName(true)
        } else if (err instanceof ApiError) setRefusal(err.message)
        else toastError(err)
      },
    })
    saving.current = false
    if (!saved || !mounted.current) return
    // The preview shown is the saved definition's backtest, unless another edit landed first: the page reads it from the cache instead of running it again.
    if (body && preview.data && savedAsPreviewed(saved, body)) client.setQueryData(alertPreviewQuery(projectId, saved.id, definitionKey(saved)).queryKey, preview.data, { updatedAt: preview.dataUpdatedAt })
    toast.success('Saved')
    for (const w of warningsText(saved.warnings ?? [])) toast(w)
    closing.current = true
    onClose()
  }

  const submitRule = (e: FormEvent) => {
    e.preventDefault()
    if (!changed) return
    if (invalid) {
      setTries((n) => n + 1)
      return
    }
    // Back finds the rule as fine as it left: an input emptied then says nothing until the next try.
    setTries(0)
    if (defChanged) setScreen('preview')
    else void save()
  }

  const submitPreview = (e: FormEvent) => {
    e.preventDefault()
    void save()
  }

  const back = () => {
    setRefusal('')
    setScreen('rule')
  }

  const refusalLine = refusal && (
    <p role="alert" className="text-sm break-words text-destructive">
      {refusal}
    </p>
  )

  return (
    <>
      <DialogHeader className="gap-1 px-4 pt-5 pb-4 text-left sm:px-6 sm:pt-6">
        <DialogTitle>Edit alert</DialogTitle>
        <DialogDescription asChild>
          <h3 ref={heading} tabIndex={-1} className="text-sm font-medium text-muted-foreground outline-none">
            {broken ? 'Rename' : SCREEN_TITLES[screen]}
          </h3>
        </DialogDescription>
      </DialogHeader>
      {/* The one scrolling part: a phone check measures it (data-dialog-body), since the dialog itself clips. */}
      <div data-dialog-body className="min-h-0 flex-1 overflow-y-auto px-4 pt-1 pb-5 sm:px-6">
        {screen === 'rule' ? (
          <form
            ref={ruleForm}
            id={`${id}-rule`}
            aria-label="Alert settings"
            onSubmit={submitRule}
            onBlur={(e: FocusEvent<HTMLFormElement>) => {
              const key = e.target.getAttribute('name')
              if (key && !left.has(key)) setLeft(new Set([...left, key]))
            }}
            className="flex min-w-0 flex-col gap-5"
          >
            {/* Held while a save is on its way: what was typed meanwhile would not be sent. */}
            <fieldset disabled={actions.pending} className="contents">
              <Field id={`${id}-name`} label="Name" error={nameError}>
                <Input
                  ref={nameInput}
                  id={`${id}-name`}
                  name="name"
                  value={draft.name}
                  autoComplete="off"
                  onChange={(e) => edit({ name: e.target.value })}
                  {...errorProps(`${id}-name`, nameError)}
                />
              </Field>
              {broken ? (
                <p className="text-sm text-muted-foreground">This alert's definition no longer holds: only its name can change.</p>
              ) : (
                <div className="flex min-w-0 flex-col gap-3 border-t pt-5">
                  <RuleBuilder
                    projectId={projectId}
                    alert={alert}
                    draft={draft}
                    errors={shown}
                    onChange={edit}
                  />
                  {showsQuery(alert) && <ViewQuery alert={alert} />}
                </div>
              )}
            </fieldset>
            {refusalLine}
          </form>
        ) : (
          <form id={`${id}-save`} onSubmit={submitPreview} className="flex min-w-0 flex-col gap-5">
            <p className="text-sm [overflow-wrap:anywhere] text-muted-foreground">{ruleSentence(draftAlert(alert, draft))}</p>
            {/* The draft's condition, so a silence rule's gaps are said against the hours being previewed. */}
            <BacktestAnswer alert={draftAlert(alert, draft)} query={preview} what="the preview" />
            <dl className="flex min-w-0 flex-col gap-1 border-t pt-4">
              <dt className="text-sm font-medium">Name</dt>
              <dd className="[overflow-wrap:anywhere]">{draft.name.trim()}</dd>
            </dl>
            {refusalLine}
          </form>
        )}
      </div>
      <DialogFooter className="flex-row justify-between gap-2 border-t px-4 py-3 sm:justify-end sm:px-6 sm:py-4">
        {screen === 'rule' ? (
          <>
            <DialogClose asChild>
              <Button type="button" variant="outline" disabled={actions.pending}>
                Cancel
              </Button>
            </DialogClose>
            <Button type="submit" form={`${id}-rule`} disabled={!changed || actions.pending}>
              {/* What it will do next: a broken alert saves its name; a change of the name alone saves; anything else (nothing changed yet included) goes to the preview. */}
              {broken ? 'Save name' : changed && !defChanged ? 'Save changes' : 'Preview changes'}
            </Button>
          </>
        ) : (
          <>
            <Button type="button" variant="outline" disabled={actions.pending} onClick={back}>
              Back
            </Button>
            <Button type="submit" form={`${id}-save`} disabled={actions.pending || !previewed || invalid}>
              Save changes
            </Button>
          </>
        )}
      </DialogFooter>
    </>
  )
}

interface Props {
  open: boolean
  onOpenChange: (open: boolean) => void
  projectId: number
  alert: Alert
  /** The page's one set of alert actions, so a check a save asks for is the page's to report (`Checked: …`). */
  actions: AlertActions
}

/**
 * **Edit alert** (update_alert), on the New alert wizard's two screens: the
 * name and the rule (Cancel / Preview changes), then the historical preview
 * of the changed definition (Back / Save changes). A change of the name
 * alone saves from the first screen (Save changes), and a broken alert's
 * name is all it edits (Save name). Save sends only what changed
 * (`patchOf`), toasts `Saved` and the events the project never sent, and
 * closes; a new definition asks for a check, which the page follows. A 409
 * to a change of the name alone is said under Name; any other refusal under
 * the screen (a 409 may be a taken name or an edit that landed first), the
 * edit kept, and the alerts are read again. It does not close while the save
 * runs. Full width on a phone, its body scrolling under a footer in view.
 */
export default function EditAlertDialog({ open, onOpenChange, projectId, alert, actions }: Props) {
  const hold = (e: Event) => {
    if (actions.pending) e.preventDefault()
  }
  return (
    <Dialog open={open} onOpenChange={(next) => (next || !actions.pending) && onOpenChange(next)}>
      <DialogContent
        className="flex max-h-[90dvh] flex-col gap-0 overflow-hidden p-0 sm:max-w-xl"
        showCloseButton={!actions.pending}
        onEscapeKeyDown={hold}
        onInteractOutside={hold}
      >
        <Editor key={alert.id} projectId={projectId} alert={alert} actions={actions} onClose={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  )
}
