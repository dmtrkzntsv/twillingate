import type { ReactElement } from 'react'
import { render } from '@testing-library/react'
import { useLocation } from 'react-router'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { TooltipProvider } from '@/components/ui/tooltip'

/** A fresh query client that never retries, so failures show at once. */
export function testClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } })
}

/** Renders `ui` with the providers every page has: queries and tooltips. */
export function renderWithProviders(ui: ReactElement, client: QueryClient = testClient()) {
  return {
    client,
    ...render(
      <QueryClientProvider client={client}>
        <TooltipProvider>{ui}</TooltipProvider>
      </QueryClientProvider>
    ),
  }
}

/** Shows the router's location (path and query) under the test id `location`, for a test to read where a page went. */
export function LocationProbe() {
  const location = useLocation()
  return <output data-testid="location">{location.pathname + location.search}</output>
}
