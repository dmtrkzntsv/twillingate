import { useState, type ReactNode } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import ConfirmDialog from '@/components/ConfirmDialog'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { endpoints, type AIStatus, type Project } from '@/lib/api'
import { currentAppPath } from '@/lib/auth'
import { aiStatusQuery } from '@/lib/queries'
import { toastError } from '@/lib/toast-error'

interface Props {
  project: Project
  pending?: boolean
  /** Saves the switch; resolves true when saved. */
  onSave: (body: { spam_filter: boolean }) => Promise<boolean>
  /** The instance-wide AI state (the models, or Connect and Disconnect); nothing until a parent supplies it. */
  aiStatus?: ReactNode
}

/**
 * Settings → Overview: whether the project's new form submissions are
 * checked for spam. The switch is always editable, so a project can be
 * excluded before AI is connected. The card says exactly what a check
 * sends and to whom; `aiStatus` is where the instance's AI state goes.
 */
export default function SpamFilterCard({ project, pending, onSave, aiStatus }: Props) {
  const on = project.spam_filter ?? true
  return (
    <section aria-label="Spam filter" className="flex flex-col gap-3 rounded-lg border p-4">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <h2 className="text-base font-semibold">Spam filter</h2>
        <Switch aria-label="Check new form submissions for spam" checked={on} disabled={pending} onCheckedChange={(spam_filter) => void onSave({ spam_filter })} />
      </header>
      <p className="text-sm text-muted-foreground">
        With this on, each new form submission is checked by AI and, if it looks like spam, held in the form's Spam view instead of notifying you.
      </p>
      <p className="text-sm text-muted-foreground">
        A check sends the site, the form name and description, the page path, the referrer host, the country, and the field names and values of the submission.
        It goes to OpenRouter and the model provider it routes to, through twillingate cloud when hosted. twillingate keeps none of it outside this instance;
        the providers' own retention policies apply.
      </p>
      {aiStatus}
    </section>
  )
}

/**
 * The instance's AI state under the card: not configured, OpenRouter with
 * its models, or the cloud with its connection (Connect, the connected
 * account, Disconnect), and the latest error. Nothing while the status
 * loads; a short error line when it could not be read.
 */
export function AIStatusNote({ status, error }: { status?: AIStatus; error?: unknown }) {
  if (error && !status) {
    return <p className="text-sm text-destructive">Could not read this instance's AI state.</p>
  }
  if (!status) return null
  if (!status.configured) {
    return (
      <p className="text-sm text-muted-foreground">
        AI is not configured on this instance, so nothing is checked. The switch still applies once it is (AI_DSN).
      </p>
    )
  }
  const models = [
    { label: 'Decision model', name: status.models.decision },
    { label: 'Chat model', name: status.models.chat },
  ].filter((m) => m.name)
  const cloud = status.mode === 'cloud'
  return (
    <div className="flex min-w-0 flex-col gap-1 rounded-md bg-muted/50 p-3 text-sm">
      <p className="min-w-0 break-words">
        {cloud ? <CloudState status={status} /> : 'AI: OpenRouter, with this instance\'s key'}
        {' · '}
        <span className="text-muted-foreground">applies to every project on this instance</span>
      </p>
      {models.length > 0 && (
        <dl className="grid grid-cols-1 gap-x-3 sm:grid-cols-[auto_1fr]">
          {models.map((m) => (
            <div key={m.label} className="contents">
              <dt className="text-muted-foreground">{m.label}</dt>
              <dd className="min-w-0 break-all font-mono text-xs leading-5">{m.name}</dd>
            </div>
          ))}
        </dl>
      )}
      {status.last_error && <p className="break-words text-destructive">Last error: {status.last_error}</p>}
      {cloud && <CloudActions status={status} />}
    </div>
  )
}

/** The cloud connection in words: not connected, connected as an account, or disconnected by the cloud (an account, not connected). */
function CloudState({ status }: { status: AIStatus }) {
  if (status.connected) {
    return (
      <>
        AI: through twillingate cloud, connected as <span className="break-all font-mono text-xs">{status.account}</span>
      </>
    )
  }
  if (status.account) {
    return (
      <>
        AI: through twillingate cloud, disconnected by the cloud (it was connected as{' '}
        <span className="break-all font-mono text-xs">{status.account}</span>)
      </>
    )
  }
  return <>AI: through twillingate cloud, not connected</>
}

/**
 * Connect sends the browser to the cloud, which signs the user in and asks
 * them to approve AI billed to their account, then comes back to
 * /ai/callback and on to this page. Disconnect asks first.
 */
function CloudActions({ status }: { status: AIStatus }) {
  const client = useQueryClient()
  const [confirm, setConfirm] = useState(false)
  const connect = useMutation({
    mutationFn: () => endpoints.aiConnect(currentAppPath()),
    onSuccess: ({ authorize_url }) => window.location.assign(authorize_url),
    onError: toastError,
  })
  const disconnect = useMutation({
    mutationFn: () => endpoints.aiDisconnect(),
    onSettled: () => client.invalidateQueries({ queryKey: aiStatusQuery.queryKey }),
    onError: toastError,
  })
  const pending = connect.isPending || disconnect.isPending
  return (
    <div className="flex flex-wrap items-center gap-2 pt-1">
      {!status.connected && (
        <Button size="sm" disabled={pending} onClick={() => connect.mutate()}>
          {status.account ? 'Connect again' : 'Connect'}
        </Button>
      )}
      {status.account && (
        <Button size="sm" variant="outline" disabled={pending} onClick={() => setConfirm(true)}>
          Disconnect
        </Button>
      )}
      {!status.connected && (
        <span className="text-xs text-muted-foreground">You sign in at twillingate cloud; AI use is billed to your account.</span>
      )}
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
