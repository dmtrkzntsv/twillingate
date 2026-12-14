import type { ReactNode } from 'react'
import { currentAuthState } from '@/lib/auth'
import CodeBlock from './CodeBlock'

const PROMPT = 'Add twillingate analytics to my site.'
export const LEAD = 'Your agent can create projects, add the tracking code to your site and build dashboards.'
const STEP = 'text-base font-semibold'
const DOCS = 'https://github.com/dmtrkzntsv/twillingate/blob/main/docs/deployment.md#connect-a-client'

interface Props {
  /** CONSOLE_URL; a server without one is reached at this page's own address. */
  consoleURL?: string
  /** Off where the page's own heading already says it (`/mcp`). */
  titled?: boolean
  /** A closing line, below the steps. */
  children?: ReactNode
}

/**
 * How to connect an AI agent over MCP, which then does the rest: on the
 * `/mcp` page, and on the Projects page while it has no project. A
 * browser holding a pasted token met no sign-in page here, so an agent may
 * not either.
 */
export default function ConnectAgentGuide({ consoleURL, titled = true, children }: Props) {
  const url = `${consoleURL || window.location.origin}/mcp`
  const signsIn = currentAuthState().kind !== 'token'
  // Web connectors refuse a plain-http server (an `insecure=1` console).
  const plainHTTP = url.startsWith('http:')
  // The steps sit under the card's h2, or straight under the page's h1.
  const Step = titled ? 'h3' : 'h2'
  return (
    <section aria-label="Connect your AI agent" className="flex max-w-2xl flex-col gap-5 rounded-lg border p-4">
      {titled && (
        <div className="flex flex-col gap-1">
          <h2 className="text-base font-semibold">Connect your AI agent</h2>
          <p className="text-sm text-muted-foreground">{LEAD}</p>
        </div>
      )}
      <div className="flex flex-col gap-2">
        <Step className={STEP}>1. Add this address to your agent</Step>
        <CodeBlock value={url} label="Copy MCP address" />
        {plainHTTP && (
          <p role="note" className="rounded-md border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-sm">
            This address is plain http: claude.ai, ChatGPT and Gemini connect only over https. Agents on your own computer, such as Claude Code and Codex, can use it.
          </p>
        )}
        {signsIn ? (
          <>
            <ul className="flex list-disc flex-col gap-2 pl-5 text-sm text-muted-foreground">
              <li><strong className="font-medium text-foreground">claude.ai, Claude Desktop:</strong> Settings → Connectors → Add custom connector. Leave the client ID and secret empty.</li>
              <li><strong className="font-medium text-foreground">ChatGPT:</strong> add it as a connector, with OAuth authentication.</li>
              <li><strong className="font-medium text-foreground">Gemini:</strong> Connect to an MCP server → Cloud MCP. Leave the client ID and secret empty.</li>
              <li>
                <div className="flex flex-col gap-2">
                  <span><strong className="font-medium text-foreground">Claude Code:</strong> run this, then <code className="font-mono text-xs">/mcp</code> → Authenticate.</span>
                  <CodeBlock value={`claude mcp add --transport http twillingate ${url}`} label="Copy Claude Code command" />
                </div>
              </li>
              <li>
                <div className="flex flex-col gap-2">
                  <span><strong className="font-medium text-foreground">Codex:</strong> run this. If it opens no sign-in, run <code className="font-mono text-xs">codex mcp login twillingate</code>.</span>
                  <CodeBlock value={`codex mcp add twillingate --url ${url}`} label="Copy Codex command" />
                </div>
              </li>
              <li><strong className="font-medium text-foreground">Others:</strong> add it as an MCP server, then authenticate.</li>
            </ul>
            <p className="text-sm text-muted-foreground">When your agent asks you to sign in, use the same login as this page.</p>
          </>
        ) : (
          <p className="text-sm text-muted-foreground">
            You signed in here with a token, so your agent may need one too: send it as an{' '}
            <code className="font-mono text-xs">Authorization: Bearer</code> header. See{' '}
            <a href={DOCS} target="_blank" rel="noopener" className="underline underline-offset-2 hover:text-foreground">Connect a client</a>.
          </p>
        )}
      </div>
      <div className="flex flex-col gap-2 border-t pt-4">
        <Step className={STEP}>2. Ask it to set up your site</Step>
        <CodeBlock value={PROMPT} label="Copy prompt" />
      </div>
      {children}
    </section>
  )
}
