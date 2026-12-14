import { useEffect, type ReactNode } from 'react'
import { WifiOffIcon } from 'lucide-react'
import { BrowserRouter, Navigate, Route, Routes, useNavigate } from 'react-router'
import ScrollToTop from '@/components/ScrollToTop'
import StatusCard from '@/components/StatusCard'
import { Toaster } from '@/components/ui/sonner'
import { TooltipProvider } from '@/components/ui/tooltip'
import { useOnline } from '@/hooks/use-online'
import { currentAppPath, onUnauthorized } from '@/lib/auth'
import Archive from '@/pages/Archive'
import Callback from '@/pages/Callback'
import Connect from '@/pages/Connect'
import Dashboard from '@/pages/Dashboard'
import ComponentsGallery from '@/pages/gallery/ComponentsGallery'
import DashboardsGallery from '@/pages/gallery/DashboardsGallery'
import Home from '@/pages/Home'
import Inbox from '@/pages/Inbox'
import Login from '@/pages/Login'
import NoSuchPage from '@/pages/NoSuchPage'
import Project from '@/pages/Project'
import Projects from '@/pages/Projects'
import Shares from '@/pages/Shares'

/** Sends a request the API refused with 401 to the login page, in-app, coming back here after. */
function LoginOnUnauthorized() {
  const navigate = useNavigate()
  useEffect(() => {
    onUnauthorized(() => {
      const returnTo = currentAppPath()
      // Several requests can fail at once: only the first one navigates.
      if (returnTo.startsWith('/login') || returnTo.startsWith('/callback')) return
      navigate(`/login?returnTo=${encodeURIComponent(returnTo)}`, { replace: true })
    })
  }, [navigate])
  return null
}

/** Offline, the installed app opens but shows no data (D42). */
function OnlineOnly({ children }: { children: ReactNode }) {
  const online = useOnline()
  if (online) return children
  return (
    <StatusCard title="Offline" description="Offline — showing nothing until the connection is back">
      <WifiOffIcon className="mx-auto size-6 text-muted-foreground" />
    </StatusCard>
  )
}

function App() {
  return (
    <BrowserRouter basename="/app">
      <LoginOnUnauthorized />
      <ScrollToTop />
      <TooltipProvider>
        {/* Archive and refusal toasts for the page's write layer (D12). */}
        <Toaster richColors={false} position="bottom-right" />
        <Routes>
          <Route
            path="/"
            element={<Navigate to="/projects" replace />}
          />
          <Route
            path="/dashboards"
            element={
              <OnlineOnly>
                <Home />
              </OnlineOnly>
            }
          />
          <Route
            path="/dashboards/:id"
            element={
              <OnlineOnly>
                <Dashboard />
              </OnlineOnly>
            }
          />
          <Route
            path="/archive"
            element={
              <OnlineOnly>
                <Archive />
              </OnlineOnly>
            }
          />
          <Route
            path="/projects"
            element={
              <OnlineOnly>
                <Projects />
              </OnlineOnly>
            }
          />
          <Route
            path="/projects/:id"
            element={
              <OnlineOnly>
                <Project landing />
              </OnlineOnly>
            }
          />
          <Route
            path="/projects/:id/settings"
            element={
              <OnlineOnly>
                <Project />
              </OnlineOnly>
            }
          />
          <Route
            path="/projects/:id/settings/:section"
            element={
              <OnlineOnly>
                <Project />
              </OnlineOnly>
            }
          />
          <Route
            path="/projects/:id/dashboards/:dashId"
            element={
              <OnlineOnly>
                <Project />
              </OnlineOnly>
            }
          />
          <Route
            path="/projects/:id/forms"
            element={
              <OnlineOnly>
                <Project tab="forms" />
              </OnlineOnly>
            }
          />
          <Route
            path="/projects/:id/forms/:name"
            element={
              <OnlineOnly>
                <Project tab="forms" />
              </OnlineOnly>
            }
          />
          <Route
            path="/projects/:id/alerts"
            element={
              <OnlineOnly>
                <Project tab="alerts" />
              </OnlineOnly>
            }
          />
          <Route
            path="/projects/:id/alerts/:alertId"
            element={
              <OnlineOnly>
                <Project tab="alerts" />
              </OnlineOnly>
            }
          />
          <Route
            path="/inbox"
            element={
              <OnlineOnly>
                <Inbox />
              </OnlineOnly>
            }
          />
          <Route
            path="/shares"
            element={
              <OnlineOnly>
                <Shares />
              </OnlineOnly>
            }
          />
          <Route
            path="/connect"
            element={
              <OnlineOnly>
                <Connect />
              </OnlineOnly>
            }
          />
          <Route path="/gallery/components" element={<ComponentsGallery />} />
          <Route
            path="/gallery/dashboards"
            element={
              <OnlineOnly>
                <DashboardsGallery />
              </OnlineOnly>
            }
          />
          <Route path="/gallery" element={<Navigate to="/gallery/components" replace />} />
          <Route path="/gallery/*" element={<Navigate to="/gallery/components" replace />} />
          <Route path="/callback" element={<Callback />} />
          <Route path="/login" element={<Login />} />
          <Route path="*" element={<NoSuchPage />} />
        </Routes>
      </TooltipProvider>
    </BrowserRouter>
  )
}

export default App
