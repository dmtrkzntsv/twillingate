import { DndContext, closestCenter } from '@dnd-kit/core'
import { SortableContext, verticalListSortingStrategy } from '@dnd-kit/sortable'
import { useQuery } from '@tanstack/react-query'
import { ArchiveIcon, BellIcon, ChartColumnIcon, LayoutDashboardIcon, LogOutIcon, PlugIcon, Share2Icon } from 'lucide-react'
import { useState } from 'react'
import { Link, useLocation } from 'react-router'
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuBadge,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
  useSidebar,
} from '@/components/ui/sidebar'
import { useDashboardActions } from '@/hooks/use-dashboard-actions'
import { useReorder } from '@/hooks/use-reorder'
import { groupName, isLoneGroup, liveGroups, moveGroupBody, type Group } from '@/lib/arrange'
import type { DashboardInfo } from '@/lib/api'
import { logout } from '@/lib/auth'
import { inboxCountQuery } from '@/lib/queries'
import GroupNameField from './GroupNameField'
import IcebergLogo from './IcebergLogo'
import SidebarGallery from './SidebarGallery'
import SidebarGroupMenu from './SidebarGroupMenu'
import SidebarProjects from './SidebarProjects'
import SortableGroupItem from './SortableGroupItem'

interface Props {
  /** Every dashboard, in sidebar order: system ones, then the user's. Those with `sidebar` off are left out. */
  dashboards: DashboardInfo[]
  currentId: number
}

/**
 * Projects (a link to the list, opening to every live project, see
 * `SidebarProjects`) first, then "Dashboards": one entry per
 * dashboard group in the sidebar (`sidebar`, tabs D20), the system groups first with a "Built-in"
 * badge, then the user's. At the bottom, Inbox (with its active count,
 * polled every minute, hidden at 0), Shares, Connect agent (how to reach the
 * MCP endpoint, `/connect`),
 * Gallery (a menu of the components playground and the Dashboards gallery
 * of templates, D17, see `SidebarGallery`), then Archive (every user group
 * with an archived dashboard, D17a), above Log out. Each entry links to its group's first live
 * member and is named by its group's name (`groupName`); it is active on any live member of
 * the group. The user's entries drag to a new order (D14, D15); built-in
 * ones do not, and since the sortable list holds only user groups,
 * nothing drops above them. Icons only at 640–1023px, a drawer on phones
 * (D37).
 */
export default function AppSidebar({ dashboards, currentId }: Props) {
  const { isMobile, setOpenMobile, state } = useSidebar()
  const { pathname } = useLocation()
  const { data: active = 0 } = useQuery(inboxCountQuery)
  const groups = liveGroups(dashboards.filter((d) => d.sidebar))
  const system = groups.filter((g) => g.owner === 'system')
  const serverYours = groups.filter((g) => g.owner === 'user')
  const { move, renameGroup, pending } = useDashboardActions()
  // The user group whose name is open as a field, in place of its entry (group names D9).
  const [renaming, setRenaming] = useState<number | null>(null)
  const { order, busy, context } = useReorder(
    serverYours.map((g) => g.groupId),
    // `busy` keeps a second drag off until the first's order is in the
    // props, so `to` and `serverYours` agree.
    async (groupId, to) => {
      const body = moveGroupBody(serverYours, groupId, to)
      const group = serverYours.find((g) => g.groupId === groupId)
      return body && group ? move(group.members[0].dashboard_id, body) : false
    },
    'y',
    (id) => {
      const g = serverYours.find((g) => g.groupId === id)
      return g ? groupName(g.members) : String(id)
    }
  )
  const yours = order.map((id) => serverYours.find((g) => g.groupId === id)!)
  const isActive = (g: Group) => g.members.some((m) => m.dashboard_id === currentId)
  const close = () => {
    if (isMobile) setOpenMobile(false)
  }
  const yourLink = (g: Group) => (
    <Link to={`/dashboards/${g.members[0].dashboard_id}`} onClick={close}>
      <LayoutDashboardIcon />
      <span>{groupName(g.members)}</span>
    </Link>
  )

  return (
    <Sidebar collapsible="icon">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" asChild tooltip="twillingate" className="hover:bg-transparent active:bg-transparent">
              <Link to="/" onClick={close}>
                <span className="size-8 shrink-0 overflow-hidden rounded-[22%] shadow-[0_6px_16px_-6px_rgba(0,0,0,0.7)] ring-1 ring-white/15">
                  <IcebergLogo className="size-full" />
                </span>
                <span className="truncate text-base font-semibold tracking-tight text-[#f8fcff]">twillingate</span>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent>
        <SidebarGroup>
          <SidebarGroupContent>
            <SidebarMenu>
              <SidebarProjects onNavigate={close} iconOnly={state === 'collapsed' && !isMobile} className={item} />
            </SidebarMenu>
          </SidebarGroupContent>
        </SidebarGroup>
        <SidebarGroup>
          <SidebarGroupLabel className="text-sidebar-foreground/60">Dashboards</SidebarGroupLabel>
          <SidebarGroupContent className="flex flex-col gap-1">
            {system.length > 0 && (
              <SidebarMenu aria-label="Built-in dashboards">
                {system.map((g) => (
                  <SidebarMenuItem key={g.groupId}>
                    <SidebarMenuButton asChild isActive={isActive(g)} tooltip={`${groupName(g.members)} · built-in, always listed first`} className={item}>
                      <Link to={`/dashboards/${g.members[0].dashboard_id}`} onClick={close}>
                        <ChartColumnIcon />
                        <span className="truncate">{groupName(g.members)}</span>
                        {/* Hidden from the link's name: the list says "Built-in dashboards". */}
                        <span
                          aria-hidden
                          title="Comes with twillingate and is always listed first"
                          className="ml-auto shrink-0 rounded-sm border border-sidebar-foreground/20 px-1 py-px text-[10px] leading-none font-medium tracking-wide text-sidebar-foreground/60 uppercase group-data-[collapsible=icon]:hidden"
                        >
                          Built-in
                        </span>
                      </Link>
                    </SidebarMenuButton>
                    <SidebarGroupMenu group={g} userGroups={yours} currentId={currentId} />
                  </SidebarMenuItem>
                ))}
              </SidebarMenu>
            )}
            <DndContext collisionDetection={closestCenter} {...context}>
              <SortableContext items={order} strategy={verticalListSortingStrategy}>
                <SidebarMenu>
                  {yours.map((g) =>
                    renaming === g.groupId ? (
                      <SidebarMenuItem key={g.groupId}>
                        <GroupNameField
                          name={groupName(g.members)}
                          named={isLoneGroup(g.members) || g.members.some((m) => !!m.group_title)}
                          pending={pending}
                          onRename={(title) => renameGroup(g.members[0].dashboard_id, title)}
                          onDone={() => setRenaming(null)}
                        />
                      </SidebarMenuItem>
                    ) : (
                      <SortableGroupItem
                        key={g.groupId}
                        groupId={g.groupId}
                        title={groupName(g.members)}
                        isActive={isActive(g)}
                        className={item}
                        disabled={busy}
                        link={yourLink(g)}
                        menu={
                          <SidebarGroupMenu
                            group={g}
                            userGroups={yours}
                            currentId={currentId}
                            onRename={() => setRenaming(g.groupId)}
                          />
                        }
                      />
                    )
                  )}
                </SidebarMenu>
              </SortableContext>
            </DndContext>
            {yours.length === 0 && (
              <p className="px-2 py-1 text-xs text-sidebar-foreground/55 group-data-[collapsible=icon]:hidden">
                {system.length > 0 ? 'None of your own yet. Ask your agent to make one.' : 'None yet. Ask your agent to make one.'}
              </p>
            )}
          </SidebarGroupContent>
        </SidebarGroup>
      </SidebarContent>
      <SidebarFooter>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton asChild isActive={pathname === '/inbox'} tooltip="Inbox" className={item}>
              <Link to="/inbox" onClick={close}>
                <BellIcon />
                <span>Inbox</span>
              </Link>
            </SidebarMenuButton>
            {active > 0 && (
              // The badge hides itself when the sidebar is collapsed to icons; a dot stands in.
              <span
                aria-hidden="true"
                data-testid="inbox-dot"
                className="pointer-events-none absolute right-1 top-1 hidden size-2 rounded-full bg-sidebar-primary group-data-[collapsible=icon]:block"
              />
            )}
            {active > 0 && (
              <SidebarMenuBadge title={`${active} active ${active === 1 ? 'notification' : 'notifications'}`}>
                {active > 99 ? '99+' : active}
              </SidebarMenuBadge>
            )}
          </SidebarMenuItem>
          <SidebarMenuItem>
            <SidebarMenuButton asChild isActive={pathname.startsWith('/shares')} tooltip="Shares" className={item}>
              <Link to="/shares" onClick={close}>
                <Share2Icon />
                <span>Shares</span>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
          <SidebarMenuItem>
            <SidebarMenuButton asChild isActive={pathname === '/connect'} tooltip="Connect agent" className={item}>
              <Link to="/connect" onClick={close}>
                <PlugIcon />
                <span>Connect agent</span>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
          <SidebarGallery onNavigate={close} className={item} />
          <SidebarMenuItem>
            <SidebarMenuButton asChild isActive={pathname === '/archive'} tooltip="Archive" className={item}>
              <Link to="/archive" onClick={close}>
                <ArchiveIcon />
                <span>Archive</span>
              </Link>
            </SidebarMenuButton>
          </SidebarMenuItem>
          <SidebarMenuItem>
            <SidebarMenuButton tooltip="Log out" onClick={logOut}>
              <LogOutIcon />
              <span>Log out</span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  )
}

/** The open entry: its icon in the logo's sky blue. */
const item = 'data-[active=true]:[&>svg]:text-sidebar-primary'

// A full page load rather than an in-app route, so the query cache (the
// last user's dashboards and data) goes with the credentials.
function logOut() {
  logout()
  window.location.assign('/app/login')
}
