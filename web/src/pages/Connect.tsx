import { useQuery } from '@tanstack/react-query'
import AppShell, { TopBar } from '@/components/AppShell'
import Crumbs from '@/components/Crumbs'
import ConnectAgentGuide, { LEAD } from '@/components/projects/ConnectAgentGuide'
import LoadError from '@/components/projects/LoadError'
import { dashboardsQuery } from '@/lib/queries'

/**
 * `/connect`: how to connect an AI agent to this server's MCP address, at
 * any time; the Projects page shows the same steps only while it has no
 * project. The address waits for CONSOLE_URL rather than flash this page's,
 * and a failed load says so rather than fall back to this page's address.
 */
export default function Connect() {
  const dashQ = useQuery(dashboardsQuery)
  const dash = dashQ.data
  return (
    <AppShell dashboards={dash?.dashboards ?? []} currentId={0}>
      <TopBar>
        <Crumbs items={[{ label: 'Connect agent' }]} />
      </TopBar>
      <div className="mx-auto flex w-full max-w-[1600px] flex-1 flex-col gap-6 p-3 sm:p-4 lg:p-6">
        <header className="flex flex-col gap-1">
          <h1 className="text-xl font-semibold tracking-tight">Connect your AI agent</h1>
          <p className="text-sm text-muted-foreground">{LEAD}</p>
        </header>
        {dashQ.isError && !dash && <LoadError what="the server's address" error={dashQ.error} onRetry={() => void dashQ.refetch()} />}
        {dash && <ConnectAgentGuide consoleURL={dash.console_url} titled={false} />}
      </div>
    </AppShell>
  )
}
