import { expect, test, type Page } from '@playwright/test'
import { attributesListed, trackWithAttributes } from './attributes'
import { createAlert, createProject, submitJSON } from './forms'
import { createShare } from './png'

// Matches web/e2e/serve.sh's CONSOLE_AUTH_DSN (token://e2e-token?password=e2e-pass&...).
const PASSWORD = 'e2e-pass'
const TOKEN = 'e2e-token'

// Every clickable thing shows the hand: src/index.css sets it once for
// these, in the base layer, and this fails on a visible, enabled control
// that ends up with another cursor. A deliberate exception goes in ALLOWED
// with the reason: a drag handle's grab, the sidebar's edge rail, whose
// resize cursor says it toggles the sidebar by its edge, and a widget's
// resize corner, whose cursor says it drags the corner. A disabled control is
// not clickable and shows not-allowed.
const CLICKABLE = [
  "button:not(:disabled):not([aria-disabled='true'])",
  "a[href]:not([aria-disabled='true'])",
  'summary',
  'select:not(:disabled)',
  'label[for]',
  "input[type='checkbox']:not(:disabled)",
  "input[type='radio']:not(:disabled)",
  "[role='button']:not([aria-disabled='true'])",
  "[role='tab']:not([aria-disabled='true'])",
  "[role='menuitem']:not([data-disabled])",
  "[role='option']:not([data-disabled])",
  "[role='switch']:not([aria-disabled='true']):not(:disabled)",
  "[role='checkbox']:not([aria-disabled='true'])",
  "[role='combobox']:not([aria-disabled='true'])",
].join(', ')
const ALLOWED = new Set(['grab', 'grabbing', 'w-resize', 'e-resize', 'ew-resize', 'col-resize', 'nwse-resize'])

async function login(page: Page): Promise<void> {
  await page.goto('/app/')
  await page.waitForURL(/\/oauth\/authorize\?/)
  await page.getByLabel('Password').fill(PASSWORD)
  await page.getByRole('button', { name: 'Connect' }).click()
  await page.waitForURL(/\/app\/projects$/)
}

/** The visible clickable elements on the page whose cursor is not the pointer. */
async function withoutPointer(page: Page): Promise<string[]> {
  return page.evaluate(
    ({ selector, allowed }) =>
      Array.from(document.querySelectorAll<HTMLElement>(selector))
        .filter((el) => {
          const r = el.getBoundingClientRect()
          const style = getComputedStyle(el)
          return r.width > 0 && r.height > 0 && style.visibility !== 'hidden' && style.pointerEvents !== 'none'
        })
        .filter((el) => {
          const cursor = getComputedStyle(el).cursor
          return cursor !== 'pointer' && !allowed.includes(cursor)
        })
        .map((el) => `${el.tagName.toLowerCase()} "${(el.getAttribute('aria-label') ?? el.textContent ?? '').trim().slice(0, 40)}": ${getComputedStyle(el).cursor}`),
    { selector: CLICKABLE, allowed: [...ALLOWED] }
  )
}

test('every link and button shows the pointer', async ({ page, request }) => {
  test.setTimeout(90_000)
  // A share of Views' first widget, so the Shares page always has a row's controls to check.
  const headers = { Authorization: `Bearer ${TOKEN}` }
  const views = await request.get('/api/dashboards/1', { headers })
  expect(views.ok(), await views.text()).toBeTruthy()
  const { widgets } = (await views.json()) as { widgets: { widget_id: number }[] }
  const to = new Date().toISOString().slice(0, 10)
  const from = new Date(Date.now() - 6 * 86_400_000).toISOString().slice(0, 10)
  await createShare(request, { widgetId: widgets[0].widget_id, projectId: 1, from, to })

  // A project with a draft form, for the Forms page's tabs and a form's page and table.
  const forms = await createProject(request, `cursor-forms-${Date.now()}`, [])
  await submitJSON(request, forms.key, 'contact', { email: 'ann@example.com', message: 'Hello' })

  // A project whose attributes show every control: a renamed key with its
  // alias chip, a blocked one, and a plain one for the menus and dialogs.
  const attrs = await createProject(request, `cursor-attrs-${Date.now()}`, ['https://monitored.example.com', 'https://off.example.com'])
  await trackWithAttributes(request, attrs.key, [{ name: 'signup', attributes: { planType: 'pro', plan: 'team', debug: '1' } }])
  await attributesListed(request, attrs.id, ['planType', 'plan', 'debug'])
  for (const [action, body] of [
    ['rename', { from: 'planType', to: 'plan_type' }],
    ['block', { key: 'debug' }],
  ] as const) {
    const rule = await request.post(`/api/projects/${attrs.id}/attribute-rules/${action}`, { headers, data: body })
    expect(rule.ok(), await rule.text()).toBeTruthy()
  }

  // One monitor on and one off, so the Monitoring rows show every control.
  const monitored = await request.patch(`/api/projects/${attrs.id}/monitors`, {
    headers,
    data: { enabled: true, origin: 'https://monitored.example.com', contains: 'Welcome' },
  })
  expect(monitored.ok(), await monitored.text()).toBeTruthy()

  await login(page)
  for (const path of [
    '/app/projects',
    '/app/projects/1/settings',
    // Every Settings tab; today, where the attributes above were received (the default range ends yesterday).
    ...['overview', 'domains', 'events', 'attributes', 'danger'].map((s) => `/app/projects/${attrs.id}/settings/${s}?range=today`),
    `/app/projects/${forms.id}/forms`,
    `/app/projects/${forms.id}/forms/contact`,
    '/app/dashboards',
    '/app/archive',
    '/app/shares',
    '/app/connect',
    // The forms project's new draft is an item here: its Open link and Archive button.
    '/app/inbox',
    '/app/gallery/components',
    '/app/gallery/dashboards',
  ]) {
    await page.goto(path)
    await page.waitForLoadState('networkidle')
    await expect(page.locator('main, [data-slot="sidebar-inset"]').first()).toBeVisible()
    expect(await withoutPointer(page), path).toEqual([])
  }

  // The Monitoring section's rows: the switches, Check now, the saved text and the row menu.
  await page.goto(`/app/projects/${attrs.id}/settings/domains?range=today`)
  const monitoring = page.getByRole('region', { name: 'Monitoring' })
  await expect(monitoring.getByRole('button', { name: 'Check https://monitored.example.com now' })).toBeVisible()
  await expect(monitoring.getByRole('button', { name: 'must contain "Welcome"' })).toBeVisible()
  expect(await withoutPointer(page), 'monitoring rows').toEqual([])
  await monitoring.getByRole('button', { name: 'More for https://monitored.example.com' }).click()
  await expect(page.getByRole('menuitem', { name: 'Look for text on the page' })).toBeVisible()
  expect(await withoutPointer(page), 'monitoring menu').toEqual([])
  await page.keyboard.press('Escape')

  // The Attributes section's row menu (a blocked key offers Unblock), its
  // alias remove and add buttons, and its merge, rename and confirm dialogs.
  await page.goto(`/app/projects/${attrs.id}/settings/attributes?range=today`)
  const attributes = page.getByRole('region', { name: 'Attributes' })
  await expect(attributes.getByRole('button', { name: 'Remove alias planType' })).toBeVisible()
  await expect(attributes.getByRole('button', { name: 'Add alias to plan_type' })).toBeVisible()
  await attributes.getByRole('button', { name: 'Actions for plan', exact: true }).click()
  await expect(page.getByRole('menuitem', { name: 'Merge into…' })).toBeVisible()
  expect(await withoutPointer(page), 'attribute menu').toEqual([])
  await page.getByRole('menuitem', { name: 'Merge into…' }).click()
  await expect(page.getByRole('dialog', { name: 'Merge plan into…' }).getByRole('option', { name: /plan_type/ })).toBeVisible()
  expect(await withoutPointer(page), 'merge attribute dialog').toEqual([])
  await page.keyboard.press('Escape')
  await attributes.getByRole('button', { name: 'Actions for plan', exact: true }).click()
  await page.getByRole('menuitem', { name: 'Rename…' }).click()
  await expect(page.getByLabel('New name')).toBeVisible()
  expect(await withoutPointer(page), 'rename attribute dialog').toEqual([])
  await page.keyboard.press('Escape')
  await attributes.getByRole('button', { name: 'Remove alias planType' }).click()
  await expect(page.getByRole('alertdialog', { name: 'Remove alias planType?' })).toBeVisible()
  expect(await withoutPointer(page), 'remove alias dialog').toEqual([])
  await page.keyboard.press('Escape')
  await attributes.getByRole('button', { name: 'Actions for debug' }).click()
  await expect(page.getByRole('menuitem', { name: 'Unblock' })).toBeVisible()
  expect(await withoutPointer(page), 'blocked attribute menu').toEqual([])
  await page.keyboard.press('Escape')

  // The empty Forms page's New form and copy buttons, a form's menu, the
  // Approve dialog's checkboxes, the New form and Find a person dialogs,
  // Setup unfolded, and a submission's drawer.
  const empty = await createProject(request, `cursor-no-forms-${Date.now()}`, [])
  await page.goto(`/app/projects/${empty.id}/forms`)
  await expect(page.getByRole('region', { name: 'Add a form' })).toBeVisible()
  expect(await withoutPointer(page), 'no forms').toEqual([])
  await page.goto(`/app/projects/${forms.id}/forms`)
  await page.getByRole('button', { name: 'Actions for contact' }).click()
  await expect(page.getByRole('menuitem', { name: 'Approve…' })).toBeVisible()
  expect(await withoutPointer(page), 'form menu').toEqual([])
  await page.getByRole('menuitem', { name: 'Approve…' }).click()
  await expect(page.getByRole('dialog', { name: 'Approve contact' }).getByRole('checkbox', { name: 'email' })).toBeVisible()
  expect(await withoutPointer(page), 'approve dialog').toEqual([])
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: 'New form' }).click()
  const newForm = page.getByRole('dialog', { name: 'New form' })
  await newForm.getByRole('textbox', { name: 'New field' }).fill('email')
  await newForm.getByRole('button', { name: 'Add field' }).click()
  await expect(newForm.getByRole('checkbox', { name: 'email' })).toBeVisible()
  expect(await withoutPointer(page), 'new form dialog').toEqual([])
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: 'Find a person' }).click()
  await expect(page.getByRole('dialog', { name: 'Find a person' }).getByRole('searchbox')).toBeVisible()
  expect(await withoutPointer(page), 'find a person dialog').toEqual([])
  await page.keyboard.press('Escape')
  await page.getByRole('region', { name: 'Setup' }).getByRole('button', { name: 'Setup' }).click()
  await expect(page.getByRole('button', { name: 'Copy form snippet' })).toBeVisible()
  expect(await withoutPointer(page), 'setup').toEqual([])
  await page.goto(`/app/projects/${forms.id}/forms/contact`)
  await page.locator('tbody tr').first().click()
  await expect(page.getByRole('dialog', { name: 'Submission' }).getByText('ann@example.com')).toBeVisible()
  expect(await withoutPointer(page), 'submission drawer').toEqual([])
  await page.keyboard.press('Escape')

  // The Share dialog's controls, before and after the link is made (Copy link, Copy embed code, Open, Archive after).
  await page.goto('/app/dashboards/1')
  await page.waitForLoadState('networkidle')
  const card = page.locator('[data-slot="widget-card"]').first()
  await card.hover()
  await card.getByRole('button', { name: 'Widget actions' }).click()
  await expect(page.getByRole('menuitem', { name: 'Share…' })).toBeEnabled()
  expect(await withoutPointer(page), 'widget menu').toEqual([])
  await page.getByRole('menuitem', { name: 'Share…' }).click()
  const dialog = page.getByRole('dialog', { name: 'Share widget' })
  await expect(dialog.getByRole('button', { name: 'Create and copy link' })).toBeEnabled({ timeout: 30_000 })
  expect(await withoutPointer(page), 'Share dialog').toEqual([])
  await dialog.getByRole('button', { name: 'Create and copy link' }).click()
  await expect(dialog.getByRole('link', { name: 'Open' })).toBeVisible()
  expect(await withoutPointer(page), 'Share dialog, link made').toEqual([])
  // A project's "+" and the dashboards its picker offers, on a dashboard
  // tab; one of our own, so the picker is never empty. Then that
  // dashboard's widget editor, and the visualizations its select offers.
  const title = `E2E cursor ${Date.now()}`
  const created = await request.post('/api/dashboards', { headers, data: { title } })
  expect(created.ok(), await created.text()).toBeTruthy()
  const { dashboard_id: id } = (await created.json()) as { dashboard_id: number }
  try {
    await page.goto('/app/projects/1/dashboards/1')
    await page.waitForLoadState('networkidle')
    await page.getByRole('button', { name: 'Add tab' }).click()
    await expect(page.getByRole('dialog', { name: 'Add tab' }).getByRole('button', { name: title })).toBeVisible()
    expect(await withoutPointer(page), 'add tab').toEqual([])
    await page.goto(`/app/dashboards/${id}`)
    await page.getByRole('button', { name: 'Add widget' }).first().click()
    const editor = page.getByRole('dialog', { name: 'Add widget' })
    await expect(editor.getByRole('combobox', { name: 'Visualization' })).toBeVisible()
    expect(await withoutPointer(page), 'widget editor').toEqual([])
    await editor.getByRole('combobox', { name: 'Visualization' }).click()
    await expect(page.getByRole('option', { name: 'line', exact: true })).toBeVisible()
    expect(await withoutPointer(page), 'visualization options').toEqual([])
  } finally {
    await request.post(`/api/dashboards/${id}/archive`, { headers, data: {} })
    await request.post(`/api/projects/${attrs.id}/archive`, { headers })
  }
})

test("a dashboard's selector and its checklist show the pointer", async ({ page, request }) => {
  const headers = { Authorization: `Bearer ${TOKEN}` }
  const created = await request.post('/api/dashboards', {
    headers,
    data: { title: `cursor-selectors-${Date.now()}`, selectors: [{ name: 'deployment', label: 'Deployment', column: 'browser' }] },
  })
  expect(created.ok(), await created.text()).toBeTruthy()
  const { dashboard_id: id } = (await created.json()) as { dashboard_id: number }
  try {
    await login(page)
    // Every live project's values, since no widget fixes or shows one: a picked value keeps the list from being empty.
    await page.goto(`/app/dashboards/${id}?s.deployment=picked`)
    await page.getByRole('button', { name: 'Deployment: picked' }).click()
    await expect(page.getByRole('checkbox', { name: 'picked' })).toBeVisible()
    expect(await withoutPointer(page), 'selector checklist').toEqual([])
  } finally {
    await request.post(`/api/dashboards/${id}/archive`, { headers, data: {} })
  }
})

test("the Alerts pages show the pointer: the list, an alert's page, its menu and its edit dialog", async ({ page, request }) => {
  // A template alert, so its page shows the template's rule and the edit dialog its fields.
  const project = await createProject(request, `cursor-alerts-${Date.now()}`, [])
  const { id: alertId } = await createAlert(request, project.id, {
    name: 'Page views',
    template: 'event_count',
    fields: { event: '$page_view' },
    condition: { type: 'threshold', op: 'below', value: 1 },
  })
  try {
    await login(page)
    await page.goto(`/app/projects/${project.id}/alerts`)
    await expect(page.getByRole('list', { name: 'Alerts' }).getByRole('link', { name: /^Page views/ })).toBeVisible()
    expect(await withoutPointer(page), 'alerts list').toEqual([])
    await page.goto(`/app/projects/${project.id}/alerts/${alertId}`)
    await expect(page.getByRole('region', { name: 'Rule' })).toBeVisible()
    await page.getByRole('button', { name: 'Backtest' }).click()
    expect(await withoutPointer(page), 'alert page, read mode').toEqual([])
    await page.getByRole('button', { name: 'More actions' }).click()
    await expect(page.getByRole('menuitem').first()).toBeVisible()
    expect(await withoutPointer(page), 'more actions menu').toEqual([])
    await page.keyboard.press('Escape')
    await expect(page.getByRole('menuitem')).toHaveCount(0)
    await page.getByRole('button', { name: 'Edit alert', exact: true }).click()
    const editor = page.getByRole('dialog', { name: 'Edit alert' })
    await expect(editor.getByLabel('Threshold', { exact: true })).toBeVisible()
    expect(await withoutPointer(page), 'edit alert dialog').toEqual([])
    await page.keyboard.press('Escape')
  } finally {
    await request.post(`/api/projects/${project.id}/archive`, { headers: { Authorization: `Bearer ${TOKEN}` } })
  }
})

test('the New alert wizard shows the pointer on both screens', async ({ page, request }) => {
  test.setTimeout(90_000)
  const project = await createProject(request, `cursor-wizard-${Date.now()}`, [])
  try {
    await login(page)
    await page.goto(`/app/projects/${project.id}/alerts`)
    await page.getByRole('button', { name: 'New alert' }).click()
    const dialog = page.getByRole('dialog', { name: 'New alert' })
    await expect(dialog.getByRole('heading', { name: 'Set the rule' })).toBeVisible()
    await dialog.getByLabel('Event', { exact: true }).selectOption('$page_view')
    await dialog.getByLabel('Threshold', { exact: true }).fill('0.5')
    await dialog.getByRole('button', { name: 'More options' }).click()
    await expect(dialog.getByRole('button', { name: 'More options' })).toHaveAttribute('aria-expanded', 'true')
    // Filled first, so Preview alert goes on to the preview screen.
    await expect(dialog.getByRole('button', { name: 'Preview alert' })).toBeEnabled()
    expect(await withoutPointer(page), 'rule screen, more options open').toEqual([])
    await dialog.getByRole('button', { name: 'Preview alert' }).click()
    await expect(dialog.getByRole('heading', { name: 'Historical preview' })).toBeVisible()
    // Create alert is enabled once the preview has answered.
    await expect(dialog.getByRole('button', { name: 'Create alert' })).toBeEnabled({ timeout: 30_000 })
    expect(await withoutPointer(page), 'preview screen: Edit name, Back and Create alert').toEqual([])
    await page.keyboard.press('Escape')
  } finally {
    await request.post(`/api/projects/${project.id}/archive`, { headers: { Authorization: `Bearer ${TOKEN}` } })
  }
})
