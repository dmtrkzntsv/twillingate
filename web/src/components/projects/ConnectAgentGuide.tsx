import type { ReactNode } from 'react'
import { currentAuthState } from '@/lib/auth'
import CodeBlock from './CodeBlock'

const PROMPT = 'Add twillingate analytics to my site.'
export const LEAD = 'Your agent can create projects, add the tracking code to your site and build dashboards.'
const DOCS = 'https://github.com/dmtrkzntsv/twillingate/blob/main/docs/deployment.md#connect-a-client'

interface Props {
  /** CONSOLE_URL; a server without one is reached at this page's own address. */
  consoleURL?: string
  /** Off where the page's own heading already says it (`/connect`). */
  titled?: boolean
  /** A closing line, below the steps. */
  children?: ReactNode
}

/**
 * How to connect an AI agent over MCP, which then does the rest: on the
 * `/connect` page, and on the Projects page while it has no project. A
 * browser holding a pasted token met no sign-in page here, so an agent may
 * not either.
 */
export default function ConnectAgentGuide({ consoleURL, titled = true, children }: Props) {
  const url = `${consoleURL || window.location.origin}/mcp`
  const signsIn = currentAuthState().kind !== 'token'
  // The steps sit under the card's h2, or straight under the page's h1.
  const Step = titled ? 'h3' : 'h2'
  return (
    <section aria-label="Connect your AI agent" className="flex max-w-2xl flex-col gap-4 rounded-lg border p-4">
      {titled && (
        <div className="flex flex-col gap-1">
          <h2 className="text-base font-semibold">Connect your AI agent</h2>
          <p className="text-sm text-muted-foreground">{LEAD}</p>
        </div>
      )}
      <div className="flex flex-col gap-2">
        <Step className="text-sm font-medium">1. Add this address to your agent</Step>
        <CodeBlock value={url} label="Copy MCP address" />
        {signsIn ? (
          <>
            <ul className="flex list-disc flex-col gap-2 pl-5 text-sm text-muted-foreground">
              <li><strong className="font-medium text-foreground">claude.ai, Claude Desktop:</strong> Settings → Connectors → Add custom connector. Leave the client ID and secret empty.</li>
              <li><strong className="font-medium text-foreground">ChatGPT:</strong> add it as a connector, with OAuth authentication.</li>
              <li><strong className="font-medium text-foreground">Gemini:</strong> Connect to an MCP server → Cloud MCP. Leave the client ID and secret empty.</li>
              <li><strong className="font-medium text-foreground">Claude Code:</strong> run this, then <code className="font-mono text-xs">/mcp</code> → Authenticate.</li>
            </ul>
            <CodeBlock value={`claude mcp add --transport http twillingate ${url}`} label="Copy Claude Code command" />
            <ul className="flex list-disc flex-col gap-2 pl-5 text-sm text-muted-foreground">
              <li><strong className="font-medium text-foreground">Codex and others:</strong> add it as an MCP server, then authenticate.</li>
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
      <div className="flex flex-col gap-2">
        <Step className="text-sm font-medium">2. Ask it to set up your site</Step>
        <CodeBlock value={PROMPT} label="Copy prompt" />
      </div>
      {children}
    </section>
  )
}
