import { useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Link, useLocation, useNavigate } from 'react-router'
import SeaLoading from '@/components/SeaLoading'
import StatusCard from '@/components/StatusCard'
import { Button } from '@/components/ui/button'
import { endpoints, errorMessage } from '@/lib/api'
import { ensureAccess, sanitizeReturnTo } from '@/lib/auth'
import { takeConnectReturn } from '@/lib/ai-connect'
import { aiStatusQuery } from '@/lib/queries'

/**
 * One finish per state, shared by a remount (StrictMode runs effects twice):
 * an attempt is single use, so a second post would be refused. A failed one
 * is forgotten, so a retry after signing in again can post it.
 */
const finishing = new Map<string, Promise<{ return_to: string }>>()

function finishOnce(code: string, state: string, iss: string | null) {
  let p = finishing.get(state)
  if (!p) {
    // The page was just loaded from the cloud's redirect: its access token is redeemed first, so finish goes out once.
    p = ensureAccess().then(() => endpoints.aiConnectFinish(iss ? { code, state, iss } : { code, state }))
    p.catch(() => finishing.delete(state))
    finishing.set(state, p)
  }
  return p
}

/** What the cloud's error parameter means to the person who clicked Connect. */
function cloudError(code: string): string {
  return code === 'access_denied' ? 'Connection cancelled.' : 'twillingate cloud did not connect this instance (' + code + ').'
}

/**
 * /ai/callback: where twillingate cloud sends the browser back after a
 * Connect. It finishes the connect with the code and state (and iss), then
 * goes back to the page the connect was started from. A failure (a cancel
 * at the cloud included) goes back there too, with the error for the Spam
 * filter card to show beside **Try again**; only when that page is unknown
 * does it stay here.
 */
export default function AICallback() {
  const navigate = useNavigate()
  const client = useQueryClient()
  const { search } = useLocation()
  const [error, setError] = useState<string | null>(null)

  useEffect(() => {
    const q = new URLSearchParams(search)
    const code = q.get('code')
    const state = q.get('state')
    let cancelled = false
    const fail = (message: string) => {
      if (cancelled) return
      const back = takeConnectReturn()
      if (back) navigate(back, { replace: true, state: { aiConnectError: message } })
      else setError(message)
    }
    if (q.get('error')) fail(cloudError(q.get('error')!))
    else if (!code || !state) fail('The answer from twillingate cloud holds no code; connect again.')
    else
      finishOnce(code, state, q.get('iss'))
        .then(({ return_to }) => {
          void client.invalidateQueries({ queryKey: aiStatusQuery.queryKey })
          takeConnectReturn()
          if (!cancelled) navigate(sanitizeReturnTo(return_to), { replace: true })
        })
        .catch((e: unknown) => fail(errorMessage(e)))
    return () => {
      cancelled = true
    }
  }, [search, navigate, client])

  if (!error) return <SeaLoading />
  return (
    <StatusCard title="Could not connect AI" description={error}>
      <Button asChild variant="outline" className="w-full">
        <Link to="/projects">Back to projects</Link>
      </Button>
    </StatusCard>
  )
}
