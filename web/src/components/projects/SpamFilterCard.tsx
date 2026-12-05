import { useId, useState, type ReactNode } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ChevronDownIcon } from 'lucide-react'
import { useLocation } from 'react-router'
import ConfirmDialog from '@/components/ConfirmDialog'
import LoadError from '@/components/projects/LoadError'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Switch } from '@/components/ui/switch'
import { rememberConnectReturn } from '@/lib/ai-connect'
import { endpoints, type AIStatus, type Project } from '@/lib/api'
import { currentAppPath } from '@/lib/auth'
import { aiStatusQuery } from '@/lib/queries'
import { toastError } from '@/lib/toast-error'

/** Small error text on the card's panels: darker than --destructive in the light theme, so it reads at 4.5:1 there. */
const ERROR_TEXT = 'text-red-700 dark:text-red-400'

/** What a check sends, as the card's "What gets sent" says it. */
export const SENT = 'Each check sends the site, form name and description, expected field names, page path, referring host, visitor country, and submitted field names and values.'

interface Props {
  project: Project
  pending?: boolean
  /** Saves the switch; resolves true when saved. */
  onSave: (body: { spam_filter: boolean }) => Promise<boolean>
  /** The instance's AI state (GET /api/ai); undefined while it loads. */
  status?: AIStatus
  /** Why reading it failed. */
  statusError?: Error | null
  /** Reads it again. */
  onRetry?: () => void
}

/** A cloud connection the cloud refused for good: it keeps its account, but is not connected. */
const broken = (s: AIStatus) => s.mode === 'cloud' && !s.connected && s.account !== ''

/** Whether checks run on this project now, in one line; undefined while the AI state is unknown. */
function effectiveState(on: boolean, status?: AIStatus): string | undefined {
  if (!on) return "This project's submissions are not checked."
  if (!status) return undefined
  if (!status.configured) return 'Checks will start when AI is configured.'
  if (broken(status)) return 'Spam checks are paused. Reconnect to twillingate cloud to resume them.'
  if (!status.connected) return 'Connect to twillingate cloud to start checking submissions.'
  if (status.paused) return 'Spam checks are paused while twillingate cloud is unreachable. New submissions go straight to the inbox.'
  return 'New submissions are checked for spam.'
}

/** Where a check goes: by the configured route once known. */
function recipients(status?: AIStatus): string {
  const route =
    status?.mode === 'cloud'
      ? 'Checks go through twillingate cloud to OpenRouter and the model provider it routes to.'
      : status?.mode === 'openrouter'
        ? 'Checks go to OpenRouter and the model provider it routes to.'
        : 'Checks go to OpenRouter and the model provider it routes to, through twillingate cloud when hosted.'
  return `${route} twillingate keeps none of it outside this instance; the providers' own retention policies apply.`
}

/** A labelled disclosure: a button that shows or hides `children`. */
function Disclosure({ label, children }: { label: string; children: ReactNode }) {
  return (
    <Collapsible className="group/disclosure flex flex-col gap-1">
      <CollapsibleTrigger asChild>
        <button type="button" className="inline-flex items-center gap-1 self-start rounded-sm text-sm font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring">
          {label}
          <ChevronDownIcon aria-hidden className="size-4 text-muted-foreground transition-transform group-data-[state=open]/disclosure:rotate-180" />
        </button>
      </CollapsibleTrigger>
      <CollapsibleContent className="text-sm text-muted-foreground">{children}</CollapsibleContent>
    </Collapsible>
  )
}

/**
 * Settings → Overview: whether the project's new form submissions are
 * checked for spam. Under the heading, whether checks actually run (the
 * switch and the instance's AI together); the switch stays editable, so a
 * project can be excluded before AI is connected. Then to whom a check goes,
 * what it sends behind **What gets sent**, and the AI connection all
 * projects share.
 */
export default function SpamFilterCard({ project, pending, onSave, status, statusError, onRetry }: Props) {
  const on = project.spam_filter ?? true
  const headingId = useId()
  const stateId = useId()
  const state = effectiveState(on, status)
  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-3 rounded-lg border p-4">
      <header className="flex items-start justify-between gap-3">
        <div className="flex min-w-0 flex-col gap-1">
          <h2 id={headingId} className="text-base font-semibold">
            Spam filter
          </h2>
          {state && (
            <p id={stateId} className="text-sm">
              {state}
            </p>
          )}
        </div>
        <Switch
          aria-labelledby={headingId}
          aria-describedby={state ? stateId : undefined}
          checked={on}
          disabled={pending}
          onCheckedChange={(spam_filter) => void onSave({ spam_filter })}
        />
      </header>
      <p className="text-sm text-muted-foreground">
        With this on, each new form submission is checked by AI and, if it looks like spam, held in the form's Spam view instead of notifying you.
      </p>
      <p className="text-sm text-muted-foreground">{recipients(status)}</p>
      <Disclosure label="What gets sent">
        <p>{SENT}</p>
      </Disclosure>
      <AIConnection status={status} error={statusError} onRetry={onRetry} />
    </section>
  )
}

/**
 * The instance's AI state, shared by every project: while it loads, a
 * failed read with Retry, not configured, OpenRouter with its models, or
 * the cloud with its connection (Connect, the account, Reconnect,
 * Disconnect). An error stays behind **Technical details**.
 */
export function AIConnection({ status, error, onRetry }: { status?: AIStatus; error?: Error | null; onRetry?: () => void }) {
  const titleId = useId()
  return (
    <section aria-labelledby={titleId} className="flex min-w-0 flex-col gap-2 rounded-md bg-muted/50 p-3 text-sm">
      <h3 id={titleId} className="text-sm font-medium">
        AI connection for all projects
      </h3>
      {!status ? (
        error ? (
          <LoadError what="the AI connection" error={error} onRetry={() => onRetry?.()} />
        ) : (
          <p className="text-muted-foreground">Checking AI connection…</p>
        )
      ) : (
        <>
          {error && (
            <p role="alert" className={ERROR_TEXT}>
              Couldn't refresh the AI connection; this may be out of date.
            </p>
          )}
          <AIState status={status} />
        </>
      )}
    </section>
  )
}

function AIState({ status }: { status: AIStatus }) {
  if (!status.configured) {
    return <p className="text-muted-foreground">AI is not configured on this instance (AI_DSN), so nothing is checked.</p>
  }
  const cloud = status.mode === 'cloud'
  const rows: { label: string; value: string }[] = [
    ...(cloud && status.account ? [{ label: 'Account', value: status.account }] : []),
    { label: 'Decision model', value: status.models.decision },
    { label: 'Chat model', value: status.models.chat },
  ].filter((r) => r.value)
  return (
    <>
      <p className="min-w-0 break-words">
        {!cloud
          ? "OpenRouter, with this instance's key"
          : status.connected
            ? 'Connected to twillingate cloud'
            : broken(status)
              ? 'Disconnected by twillingate cloud'
              : 'Not connected to twillingate cloud'}
      </p>
      {rows.length > 0 && (
        <dl className="grid grid-cols-1 gap-x-3 sm:grid-cols-[auto_1fr]">
          {rows.map((r) => (
            <div key={r.label} className="contents">
              <dt className="text-muted-foreground">{r.label}</dt>
              <dd className="min-w-0 font-mono text-xs leading-5 break-all">{r.value}</dd>
            </div>
          ))}
        </dl>
      )}
      {status.last_error && (
        <div className="flex flex-col gap-1">
          <p className={ERROR_TEXT}>{broken(status) ? 'twillingate cloud refused this instance\'s connection.' : 'The last check failed.'}</p>
          <Disclosure label="Technical details">
            <p className="font-mono text-xs break-words">{status.last_error}</p>
          </Disclosure>
        </div>
      )}
      {cloud && <CloudActions status={status} />}
    </>
  )
}

/** What the connect came back with, when it failed: AICallback puts it in the navigation state. */
function connectError(state: unknown): string | undefined {
  const v = (state as { aiConnectError?: unknown } | null)?.aiConnectError
  return typeof v === 'string' && v !== '' ? v : undefined
}

/**
 * Connect sends the browser to the cloud, which signs the user in and asks
 * them to approve AI use attributed to their account, then comes back to
 * /ai/callback and on to this page; a failed or cancelled one comes back
 * here with why, and **Try again** starts afresh. Disconnect asks first.
 */
function CloudActions({ status }: { status: AIStatus }) {
  const client = useQueryClient()
  const location = useLocation()
  const [confirm, setConfirm] = useState(false)
  // From the answer until the browser leaves: the mutation is no longer pending, the page not gone yet.
  const [leaving, setLeaving] = useState(false)
  const connect = useMutation({
    mutationFn: () => {
      const back = currentAppPath()
      rememberConnectReturn(back)
      return endpoints.aiConnect(back)
    },
    onSuccess: ({ authorize_url }) => {
      setLeaving(true)
      window.location.assign(authorize_url)
    },
    onError: toastError,
  })
  const disconnect = useMutation({
    mutationFn: () => endpoints.aiDisconnect(),
    onSettled: () => client.invalidateQueries({ queryKey: aiStatusQuery.queryKey }),
    onError: toastError,
  })
  const connecting = connect.isPending || leaving
  const pending = connecting || disconnect.isPending
  const failed = status.connected ? undefined : connectError(location.state)
  return (
    <div className="flex flex-col gap-2 pt-1">
      {failed && (
        <p role="alert" className={ERROR_TEXT}>
          {failed}
        </p>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {!status.connected && (
          <Button size="sm" disabled={pending} onClick={() => connect.mutate()}>
            {connecting ? 'Connecting…' : failed ? 'Try again' : broken(status) ? 'Reconnect' : 'Connect'}
          </Button>
        )}
        {status.account && (
          <Button size="sm" variant="outline" disabled={pending} onClick={() => setConfirm(true)}>
            Disconnect
          </Button>
        )}
      </div>
      {!status.connected && <p className="text-xs text-muted-foreground">You sign in at twillingate cloud; AI use is attributed to your account.</p>}
      <ConfirmDialog
        open={confirm}
        onOpenChange={setConfirm}
        title="Disconnect AI?"
        description="Form submissions on every project of this instance stop being checked for spam until someone connects again. The cloud is asked to revoke the grant."
        action="Disconnect AI"
        onAction={() => disconnect.mutate()}
      />
    </div>
  )
}
