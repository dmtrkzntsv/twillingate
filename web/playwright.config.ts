import { defineConfig, devices } from '@playwright/test'

const PORT = 18080
const BASE_URL = `http://127.0.0.1:${PORT}`

/**
 * Drives a seeded `twillingate serve` in a real Chromium browser: login,
 * every system dashboard, tab selection, the standalone shell and the
 * widget grid (see e2e/app.spec.ts). `webServer` builds and seeds a fresh
 * instance per run (e2e/serve.sh) and this config waits for the line it
 * prints once the event files settle.
 *
 * e2e/arrange.spec.ts hides the whole system group 1 (Reports) from the
 * sidebar and shows it again as part of its flow, which every other spec
 * file assumes stays in the sidebar throughout (app.spec.ts's "Reports
 * renders" tests, for one). With `fullyParallel`, those files run
 * concurrently against this one shared server, so a mid-run hide would
 * make them flaky. The `arrange` project depends on `chromium` finishing
 * first — Playwright runs a dependency project to completion before
 * starting the dependent one, even under `fullyParallel` — so
 * arrange.spec.ts only runs once nothing else is touching the server;
 * `chromium` excludes it via `testIgnore` so it is not also run there.
 * `npm run e2e` still exercises every project. e2e/inbox.spec.ts runs
 * Archive all, which empties every spec's inbox items, so its `inbox`
 * project waits for `chromium` the same way.
 *
 * CI gives each part a server of its own and names the projects it runs
 * (the `e2e` job in .github/workflows/ci.yml): a new project goes there too.
 */
export default defineConfig({
  testDir: './e2e',
  fullyParallel: true,
  forbidOnly: !!process.env.CI,
  retries: process.env.CI ? 1 : 0,
  // Playwright's default is half the cores, and much of a test is waiting.
  workers: process.env.CI ? 4 : undefined,
  // One line per test with its duration, which is what the CI shards are
  // balanced by.
  reporter: 'list',
  use: {
    baseURL: BASE_URL,
    viewport: { width: 1280, height: 800 },
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [
    { name: 'chromium', use: { ...devices['Desktop Chrome'] }, testIgnore: ['e2e/arrange.spec.ts', 'e2e/inbox.spec.ts'] },
    { name: 'arrange', use: { ...devices['Desktop Chrome'] }, testMatch: 'e2e/arrange.spec.ts', dependencies: ['chromium'] },
    { name: 'inbox', use: { ...devices['Desktop Chrome'] }, testMatch: 'e2e/inbox.spec.ts', dependencies: ['chromium'] },
  ],
  webServer: {
    command: './e2e/serve.sh',
    // Ready when serve.sh says the boot pass has finished (it settles the
    // event files first); /healthz answers well before that. With no url,
    // a stale server on the port makes serve fail to bind, loudly, instead
    // of being reused.
    wait: { stdout: /e2e: event files settled/ },
    timeout: 360_000,
    stdout: 'pipe',
    stderr: 'pipe',
    // SIGTERM, not the default SIGKILL, so serve.sh removes its scratch
    // directory (binary and database) on the way out.
    gracefulShutdown: { signal: 'SIGTERM', timeout: 10_000 },
  },
})
