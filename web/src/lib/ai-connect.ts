import { sanitizeReturnTo } from './auth'

/**
 * The page a cloud AI connect started from, kept in this tab's session
 * storage, so a callback that fails before the server names it (a cancel at
 * the cloud, a refused finish) can still go back there with the error.
 */
const KEY = 'twillingate:ai-connect-return'

export function rememberConnectReturn(path: string): void {
  try {
    sessionStorage.setItem(KEY, sanitizeReturnTo(path))
  } catch {
    // Without storage a failure shows on the callback page instead.
  }
}

/** The page remembered by rememberConnectReturn, once: it is forgotten as it is read. */
export function takeConnectReturn(): string | undefined {
  try {
    const v = sessionStorage.getItem(KEY)
    sessionStorage.removeItem(KEY)
    return v ? sanitizeReturnTo(v) : undefined
  } catch {
    return undefined
  }
}
