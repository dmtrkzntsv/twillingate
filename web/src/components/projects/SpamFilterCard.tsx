import type { ReactNode } from 'react'
import { Switch } from '@/components/ui/switch'
import type { AIStatus, Project } from '@/lib/api'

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
 * its models, or the cloud (whose Connect comes with the cloud connection),
 * and the latest failed check's error. Nothing while the status loads; a
 * short error line when it could not be read.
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
  return (
    <div className="flex min-w-0 flex-col gap-1 rounded-md bg-muted/50 p-3 text-sm">
      <p>
        {status.mode === 'openrouter' ? 'AI: OpenRouter, with this instance\'s key' : `AI: through twillingate cloud, ${status.connected ? 'connected' : 'not connected'}`}
        {status.account && <> as {status.account}</>}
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
    </div>
  )
}
