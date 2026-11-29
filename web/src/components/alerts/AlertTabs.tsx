import { useQuery } from '@tanstack/react-query'
import { ArrowLeftIcon } from 'lucide-react'
import { Link, useSearchParams } from 'react-router'
import { linkTab } from '@/components/projects/SettingsTabs'
import { ALERTS_ID, tabPath } from '@/lib/project-tabs'
import { alertsQuery } from '@/lib/queries'

interface Props {
  projectId: number
  /** The alert on screen (`/alerts/:alertId`); none on the list. */
  alertId?: string
  /** The page's range, kept across the tabs. */
  search: string
}

/** The list of a project's alerts, the archived ones with `show=archived`, keeping the range. */
function listPath(projectId: number, archived: boolean, search: string): string {
  if (!archived) return tabPath(projectId, ALERTS_ID, search)
  return tabPath(projectId, ALERTS_ID, search ? `show=archived&${search}` : 'show=archived')
}

/**
 * The Alerts page's tab row. On a list it holds Live and Archived, the
 * project's two lists of alerts, as links shown as tabs (as `SettingsTabs`
 * are), each always opening its list, the current one included: the one
 * `?show` picks is current. Two short words, they fit a phone's row as they
 * are. On an alert's page (the Edit alert dialog opens there too) the row
 * holds no tabs but one quiet back link, "← Alerts" to the live list or
 * "← Archived alerts" to `?show=archived`, keeping the range. The list is
 * the one the alert is in, read from the lists the alert's page reads (their
 * cache shared): the archived one once it (read only when the live one lacks
 * the alert) holds it, else the live one, also while they load and when
 * neither holds the alert (a purged alert, a wrong link).
 */
export default function AlertTabs({ projectId, alertId, search }: Props) {
  const [url] = useSearchParams()
  const onAlert = alertId !== undefined
  // The alert's id as the page reads it (`012` is alert 12); an address that is no id has none, and no list to look in.
  const id = onAlert && /^\d+$/.test(alertId) ? Number(alertId) : null
  // Only an alert's page asks: on a list, that list's own query is the one to read.
  const live = useQuery({ ...alertsQuery(projectId, false), enabled: id !== null })
  const inLive = live.data?.alerts.some((a) => a.id === id) ?? false
  const archived = useQuery({ ...alertsQuery(projectId, true), enabled: id !== null && live.data !== undefined && !inLive })

  if (onAlert) {
    const inArchived = !inLive && (archived.data?.alerts.some((a) => a.id === id) ?? false)
    return (
      <div className="flex h-full min-w-0 items-center">
        <Link
          to={listPath(projectId, inArchived, search)}
          aria-label={inArchived ? 'Back to archived alerts' : 'Back to alerts'}
          className="inline-flex h-[calc(100%-1px)] min-w-0 items-center gap-1.5 rounded-md border border-transparent px-3 py-1 text-sm font-medium whitespace-nowrap text-foreground/60 transition-all hover:text-foreground focus-visible:border-ring focus-visible:ring-[3px] focus-visible:ring-ring/50 focus-visible:outline-1 focus-visible:outline-ring dark:text-muted-foreground dark:hover:text-foreground [&_svg]:size-4 [&_svg]:shrink-0"
        >
          <ArrowLeftIcon aria-hidden />
          {inArchived ? 'Archived alerts' : 'Alerts'}
        </Link>
      </div>
    )
  }
  const current: 'live' | 'archived' = url.get('show') === 'archived' ? 'archived' : 'live'

  const tabs = [
    { id: 'live', title: 'Live', to: listPath(projectId, false, search) },
    { id: 'archived', title: 'Archived', to: listPath(projectId, true, search) },
  ] as const
  return (
    <nav aria-label="Alert lists" className="flex h-full min-w-0 items-center overflow-x-auto overflow-y-hidden [scrollbar-width:none]">
      <ul className="inline-flex h-9 w-max items-center gap-1 p-[3px]">
        {tabs.map((t) => (
          <li key={t.id} className="h-full">
            <Link to={t.to} className={linkTab} aria-current={t.id === current ? 'page' : undefined}>
              {t.title}
            </Link>
          </li>
        ))}
      </ul>
    </nav>
  )
}
