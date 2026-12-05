import type { ReactNode } from 'react'
import { Switch } from '@/components/ui/switch'
import type { Project } from '@/lib/api'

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
