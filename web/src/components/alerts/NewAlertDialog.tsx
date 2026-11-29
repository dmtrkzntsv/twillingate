import { useEffect, useId, useRef, useState, type FocusEvent, type FormEvent } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useNavigate, useSearchParams } from 'react-router'
import { toast } from 'sonner'
import { Button } from '@/components/ui/button'
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import { useAlertActions, type AlertActions } from '@/hooks/use-alert-actions'
import { conditionOf, draftIssues, previewBody, shownIssues, type AlertDraft, type DraftEdits } from '@/lib/alert-draft'
import { blankAlert, blankDraft, createBody, nameError as checkName, suggestName, wizardAlert } from '@/lib/alert-wizard'
import { definitionKey, warningsText } from '@/lib/alerts'
import { ApiError, errorMessage, type Alert } from '@/lib/api'
import { alertPath, rangeParams } from '@/lib/project-tabs'
import { alertPreviewQuery, newAlertPreviewQuery } from '@/lib/queries'
import { BacktestAnswer } from './BacktestResult'
import { errorProps, Field } from './Field'
import RuleBuilder from './RuleBuilder'

type Template = NonNullable<Alert['template']>

const SCREEN_TITLES = { rule: 'Set the rule', preview: 'Historical preview' } as const

/**
 * The wizard, mounted only while the dialog is open, so closing it discards
 * what was entered. Two screens: **Set the rule** (Watch, which starts each
 * template from its blank, and the rule builder; Preview alert with
 * something missing or wrong sends nothing, says what in one line and
 * focuses the first such input) and **Historical preview** (the backtest of exactly
 * that rule, and its name). The name is the suggestion, following the rule,
 * until the user types one in **Edit name**; Back keeps it and every value.
 * Create alert waits for the preview of the current definition to have
 * answered (with or without data) and sends once. `actions` is the dialog's,
 * which keeps itself open while the create runs.
 */
function Wizard({ projectId, actions, onClose }: { projectId: number; actions: AlertActions; onClose: () => void }) {
  const id = useId()
  const navigate = useNavigate()
  const [url] = useSearchParams()
  const client = useQueryClient()
  const [screen, setScreen] = useState<'rule' | 'preview'>('rule')
  const [blank, setBlank] = useState<Alert>(() => blankAlert(projectId, 'event_count'))
  const [draft, setDraft] = useState<AlertDraft>(() => blankDraft(blank))
  // The name the user typed; null while the name is the suggestion, which follows the rule.
  const [customName, setCustomName] = useState<string | null>(null)
  const [editingName, setEditingName] = useState(false)
  const [nameRefusal, setNameRefusal] = useState('')
  const [refusal, setRefusal] = useState('')
  // The Preview alert clicks that found the rule incomplete since it was last fine (0: none, so an empty input says nothing); each moves the focus to the first input it marked.
  const [tries, setTries] = useState(0)
  // The rule's inputs the user left, by each input's `name`: a value the server would refuse says why once its input is left.
  const [left, setLeft] = useState<ReadonlySet<string>>(new Set())
  const heading = useRef<HTMLHeadingElement>(null)
  const ruleForm = useRef<HTMLFormElement>(null)
  // Set from the first click of Create alert until its answer, so a double click sends one create.
  const creating = useRef(false)
  // False once this wizard is gone (the dialog closed), so a create answered after that neither closes nor navigates.
  const mounted = useRef(false)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])

  // Focus follows the screen: its heading, once the user moved to it (not on opening, where the dialog focuses Watch).
  const shownScreen = useRef(screen)
  useEffect(() => {
    if (shownScreen.current === screen) return
    shownScreen.current = screen
    heading.current?.focus()
  }, [screen])

  const issues = draftIssues(blank, draft)
  const ready = Object.keys(issues).length === 0
  // The backtest of the rule as a create would send it, run on the preview screen and cached by definition for five minutes.
  const body = previewBody(blank, draft)
  const preview = useQuery({ ...newAlertPreviewQuery(projectId, body), enabled: screen === 'preview' && ready })
  const previewed = screen === 'preview' && ready && preview.data !== undefined

  const suggestion = ready ? suggestName(blank, draft) : ''
  const name = customName ?? suggestion
  // What is wrong with the name before it is sent (empty, too long), which keeps Create alert off; else the server's refusal of it.
  const nameInvalid = checkName(name)
  const nameError = nameInvalid ?? (nameRefusal || undefined)

  const watch = (template: Template) => {
    if (template === blank.template) return
    const b = blankAlert(projectId, template)
    setBlank(b)
    setDraft(blankDraft(b))
    setTries(0)
    setLeft(new Set())
    setNameRefusal('')
  }

  const edit = (patch: DraftEdits) => {
    setDraft((d) => ({ ...d, ...patch, fields: { ...d.fields, ...patch.fields } }))
  }

  const shown = shownIssues(issues, tries > 0, left)

  // A try that found something: the first input it marked takes the focus, once More options opened for one inside.
  useEffect(() => {
    if (tries > 0) ruleForm.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
  }, [tries])

  const toPreview = (e: FormEvent) => {
    e.preventDefault()
    if (!ready) {
      setTries((n) => n + 1)
      return
    }
    // Back finds the rule as fine as it left: an input emptied then says nothing until the next Preview alert.
    setTries(0)
    setScreen('preview')
  }

  const back = () => {
    setRefusal('')
    setNameRefusal('')
    setScreen('rule')
  }

  const create = async (e: FormEvent) => {
    e.preventDefault()
    if (!previewed || nameInvalid || creating.current) return
    creating.current = true
    setNameRefusal('')
    setRefusal('')
    const made = await actions.create(createBody(blank, { ...draft, name }), {
      // A taken name and the live-alert limit (409) are said under the name, opened to change it; any other refusal under the preview.
      onRefusal: (err) => {
        if (err instanceof ApiError && err.status === 409) {
          setNameRefusal(err.message)
          setEditingName(true)
        } else setRefusal(errorMessage(err))
      },
    })
    if (!mounted.current) return
    if (!made) {
      creating.current = false
      return
    }
    // The preview shown is the new alert's backtest: its page reads it from the cache instead of running it again, as old as it was.
    if (preview.data) client.setQueryData(alertPreviewQuery(projectId, made.id, definitionKey(made)).queryKey, preview.data, { updatedAt: preview.dataUpdatedAt })
    toast.success('Alert created')
    for (const w of warningsText(made.warnings ?? [])) toast(w)
    onClose()
    void navigate(alertPath(projectId, made.id, rangeParams(url).toString()))
  }

  const ruleAlert = wizardAlert(blank, draft)

  return (
    <>
      <DialogHeader className="gap-1 px-4 pt-5 pb-4 text-left sm:px-6 sm:pt-6">
        <DialogTitle>New alert</DialogTitle>
        <DialogDescription asChild>
          <h3 ref={heading} tabIndex={-1} className="text-sm font-medium text-muted-foreground outline-none">
            {SCREEN_TITLES[screen]}
          </h3>
        </DialogDescription>
      </DialogHeader>
      {/* The one scrolling part: a phone check measures it (data-dialog-body), since the dialog itself clips. */}
      <div data-dialog-body className="min-h-0 flex-1 overflow-y-auto px-4 pt-1 pb-5 sm:px-6">
        {screen === 'rule' ? (
          <form
            ref={ruleForm}
            id={`${id}-rule`}
            onSubmit={toPreview}
            onBlur={(e: FocusEvent<HTMLFormElement>) => {
              const key = e.target.getAttribute('name')
              if (key && !left.has(key)) setLeft(new Set([...left, key]))
            }}
            className="min-w-0"
          >
            <RuleBuilder projectId={projectId} alert={ruleAlert} draft={draft} errors={shown} onChange={edit} watch={watch} />
          </form>
        ) : (
          <form id={`${id}-create`} onSubmit={(e) => void create(e)} className="flex min-w-0 flex-col gap-5">
            <fieldset disabled={actions.pending} className="contents">
              {/* The draft's condition, so a silence rule's gaps are said against the hours being previewed. */}
              <BacktestAnswer alert={{ ...ruleAlert, condition: conditionOf(blank, draft) }} query={preview} />
              <div className="flex min-w-0 flex-col gap-2 border-t pt-4">
                {editingName ? (
                  <Field id={`${id}-name`} label="Name" error={nameError}>
                    <Input
                      id={`${id}-name`}
                      value={name}
                      autoComplete="off"
                      autoFocus
                      onChange={(e) => {
                        setCustomName(e.target.value)
                        setNameRefusal('')
                        setRefusal('')
                      }}
                      {...errorProps(`${id}-name`, nameError)}
                    />
                  </Field>
                ) : (
                  // Edit name beside its label, so the name has the whole width.
                  <dl className="flex min-w-0 flex-col gap-1">
                    <dt className="flex items-baseline gap-3 text-sm font-medium">
                      Name
                      <Button type="button" variant="link" size="sm" className="h-auto p-0 font-normal" onClick={() => setEditingName(true)}>
                        Edit name
                      </Button>
                    </dt>
                    <dd className="[overflow-wrap:anywhere]">{name}</dd>
                  </dl>
                )}
                {customName !== null && customName.trim() !== suggestion && (
                  <p className="text-sm [overflow-wrap:anywhere] text-muted-foreground">
                    <span className="font-medium text-foreground">Rule: </span>
                    {suggestion}
                  </p>
                )}
              </div>
              {refusal && (
                <p role="alert" className="text-sm break-words text-destructive">
                  {refusal}
                </p>
              )}
            </fieldset>
          </form>
        )}
      </div>
      <DialogFooter className="flex-row justify-between gap-2 border-t px-4 py-3 sm:justify-end sm:px-6 sm:py-4">
        {screen === 'rule' ? (
          <>
            <DialogClose asChild>
              <Button type="button" variant="outline">
                Cancel
              </Button>
            </DialogClose>
            <Button type="submit" form={`${id}-rule`}>
              Preview alert
            </Button>
          </>
        ) : (
          <>
            <Button type="button" variant="outline" disabled={actions.pending} onClick={back}>
              Back
            </Button>
            <Button type="submit" form={`${id}-create`} disabled={actions.pending || !previewed || nameInvalid !== undefined}>
              Create alert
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
}

/**
 * New alert (create_alert), a project's alert made from one of the four
 * templates on two screens: the rule, then its historical preview and name.
 * Create alert sends it once, then the dialog closes, toasts `Alert created`
 * (and the events the project never sent), and opens the alert's page
 * keeping the range, whose backtest reads the preview from the cache. A taken
 * name or the live-alert limit (409) is said under the name, opened to
 * change it, any other refusal under the preview, the dialog keeping what
 * was entered. It does not close while the create runs (no Close, Escape or
 * click outside), so its answer always lands in the wizard that sent it.
 * Full width on a phone, its body scrolling within the screen's height
 * under a footer that stays in view.
 */
export default function NewAlertDialog({ open, onOpenChange, projectId }: Props) {
  const actions = useAlertActions(projectId)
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
        <Wizard projectId={projectId} actions={actions} onClose={() => onOpenChange(false)} />
      </DialogContent>
    </Dialog>
  )
}
