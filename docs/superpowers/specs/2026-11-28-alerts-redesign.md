# Alerts redesign: a simpler wizard and alert page

The owner's feedback on PRs #285 and #286: "the wizard is very complex right now", "the alert page seems overwhelming as it contains a lot of fields", "make it simple and good looking". This redesign was proposed by a design review (Codex, gpt-6.2-astra at max effort, reviewing screenshots of the current UI and the code) and adopted with the controller's decisions below. It changes the web console only; the server contract (docs/twillingate.md § Alerts) is unchanged.

## Decisions (controller)

- Adopt the review's design below, sections 2–5, as the spec.
- The rule builder is ONE shared component used by the wizard and by Edit alert, so both read the same.
- Edit alert is a dialog with the same two screens as the wizard (rule → preview), titled `Edit alert`, footers `Cancel / Preview changes` then `Back / Save changes`. A name-only change skips the preview (Save changes straight from screen 1 is allowed when only the name changed; the name lives on screen 2 in the wizard, and on screen 1 of Edit alert as a plain Name field at the top, since renaming is the commonest edit).
- The alert page is read mode only: no inline form.
- Fix the silence age formatting bug the review found (a history row reading `-556m`): ages floor at 0, as the server does.
- Keep everything the earlier reviews fixed: exactly-one-source bodies, the fraction round trip, the check polling and its toasts, refusals under their fields, never-sent warnings, double-submit protection, the snooze-expiry refresh, 360px phone fit, pointer cursor on everything clickable.
- Keep the visual language of the app (bordered rounded cards, muted metadata, the state colours of AlertStateBadge).

## The review (verbatim)

# Metric alerts redesign

Open **New alert** on a ready-to-fill event-count rule. The common path becomes **pick an event → enter a number → preview → create**. Open a saved alert in read mode. For the conversion alert in screenshot 2, the first screen should put **Breached**, **16.1%**, and **below 50% over 7 days** together, with the latest checks immediately underneath.

## 1. Diagnosis, ranked

| Rank | Problem | Screenshot evidence |
|---|---|---|
| 1 | Opening an alert feels like being asked to configure it again. | **2, 3.** The conversion page shows eleven inputs and disabled Save and Discard buttons. Someone following an inbox notification has to read through the editor to find the first history row. |
| 2 | The wizard gives every default the visual weight of a required decision. | **5, 6, 7.** First come four template cards. The next screen has ten controls. Between the empty and filled conversion examples, the user changes just three values: `signup`, `subscribed`, and `20`. |
| 3 | The backtest headline and the picture appear to disagree. | **2, 9.** “Would have fired 1 time” sits above thirty red cells. Both numbers are meaningful. The text counts breach periods, the strip counts days, and the screen never explains the relationship. |
| 4 | Simulated results push actual events out of reach. | **4.** Forty-four historical gaps appear before the latest real check. The silence history then spends three desktop columns on dashes for days, comparison, and volume. |
| 5 | The phone wizard loses its next action. | **8.** The visible sheet ends halfway through “Minimum volume.” After filling the threshold, the user still has to find the footer below several default settings. |
| 6 | The detail header spends scarce space on actions while cutting off the alert’s identity. | **3.** “Signup to activation conver…” is truncated. Check now, Pause, Snooze, and Archive receive equal emphasis, with Archive alone on a second row. The 50% threshold is far below the 16.1% result. |
| 7 | The silence page gives conflicting impressions of time. | **4.** “Last event 0m ago” appears beside “checked 21 min ago,” and the matching history row reads `-556m`. The owner needs the event’s age **at the check**, displayed consistently in both places. |

## 2. Wizard

Use **one dialog with two screens**. Keep its title **New alert**. The first screen builds the rule. The second shows what that rule would have done and offers **Create alert**. An explicit **Preview alert** action also avoids running a 90-day backtest on every keystroke.

### Screen 1 · Set the rule

Start with a compact select labelled **Watch**, set to **Event count**. Its four options are **Event count**, **Unique people**, **Conversion**, and **No events**. Under it, use **Alert me when** as the lead-in to the fields. Brackets below denote controls. The numbers `10` and `20` illustrate filled thresholds. Start threshold inputs empty, with an example placeholder, so the owner chooses the line that matters to their project.

| Watch | What the user sees | Under **More options** |
|---|---|---|
| **Event count** | The count of `[Pick an event]` `[is below]` `[10]` a day. | **Window**. **Page path** when the event is `$page_view`. |
| **Unique people** | The number of visitors doing `[Any event]` `[is below]` `[10]` a day. | **People**, **Window**. “Any event” is a valid selection. |
| **Conversion** | Conversion from `[From event]` to `[To event]` `[is below]` `[20]`% over 7 days. | **People**, **From page path**, **To page path**, **Window**, **Minimum volume**. Each path can narrow its own event. |
| **No events** | More than `[6]` hours pass without a `[Pick an event]` event. | **Page path** for `$page_view`. Otherwise the rule is complete and the disclosure disappears. |

**One condition selector** replaces Condition, Comparison, and Direction. Offer **is below**, **is above**, **drops by at least**, **rises by at least**, and **changes by at least**. The first two take a threshold in the metric’s unit. The last three take a relative percentage and reveal **Compared with** beside it. A filled change rule reads “The count of `signup` drops by at least 30% compared with the previous day.” The other comparison is “the same day a week earlier.” Pluralize both choices with the window. **Is below** also reads correctly on an alert’s very first check.

**Defaults and helper copy**

- Use **Visitors**, all paths, and **Minimum volume** `0`. Use one day for counts and people, seven for conversion, and six hours for silence. When someone selects a relative change, start at 30% against the previous period.
- Show the effective window in the sentence even with **More options** closed. Use “over 7 days” for a seven-day total. Under the rule, write **“Checked daily using complete UTC days through yesterday.”** For silence, use **“Checked hourly using the time events reach the server.”**
- Label paths **Page path** or **From page path** and **To page path**, with **Every page** as the placeholder. **People** offers **Visitors** and **Signed-in users**. Show active restrictions beside the closed disclosure, for example “Signed-in users · `/pricing` · minimum 25.”
- Offer **Minimum volume** wherever the draft supports it, including changes on counts. Explain what it counts. For a template conversion, use **“Skip checks with fewer than this many people at the first step. 0 turns this off.”** For a change on a count, use **“Applies to the comparison period. 0 turns this off.”**
- Footer buttons are **Cancel** and **Preview alert**. Use the existing field labels **Event**, **From event**, **To event**, **Condition**, **Threshold**, **Percent**, and **Hours without an event** as accessible names. Show **Pick an event** or **Enter a number** at the relevant field after interaction.

### Screen 2 · Historical preview

Lead with the answer. For screenshot 9, the exact headline is **“Breached on 30 of 30 days”** and the supporting line is **“1 breach period.”** Each cell represents the check for a window ending on that date. Count breached outcomes for the headline and use the server’s `fired` for periods. An OK day ends a period. A day without data leaves it open. This also avoids promising a particular number of notifications. [Backtest contract](docs/twillingate.md:1181) · [Server period counting](internal/alerts/backtest.go:133)

- **Metric preview.** Use the returned day count, normally 90 for a stat and 30 for a funnel. Keep a thin strip with first and last dates, a text key for **Breached**, **OK**, and **No data**, and accessible day, value, and outcome text. For mixed results, use wording such as **“Breached on 5 of 30 days”** and **“2 breach periods · 4 days without data.”** If every day lacks data, lead with **“No data for any of the last 30 days.”**
- **Silence preview.** For screenshot 4, use **“44 gaps longer than 6 hours in the last 30 days”**, followed by **“Estimated from past events. Live checks run hourly.”** Show the longest gap and a **Show 44 gaps** button. Expand timestamps and durations newest first. For zero gaps, say **“No gaps longer than 6 hours in the last 30 days.”**
- **Name.** Show **Name**, the generated text, and an **Edit name** button that turns it into a focused, labelled input. A suggestion such as **Count of signup below 10 a day** follows rule edits until the user supplies their own name. Preserve a custom name on **Back**. If it no longer describes the rule, show the actual rule sentence on review. Validate the trimmed name at 1–100 Unicode characters. A duplicate opens the input with the server’s message underneath.
- **Footer.** Use **Back** and **Create alert**. While loading, announce **Running preview…**. On failure, show **Couldn’t load the preview** and **Retry**. Enable creation after a successful preview of the current definition. A completed preview with no data qualifies. Changing just the name reuses the result.

**Desktop wizard** · Conversion selected, both screens shown in sequence

```text
New alert                                                 [x]

Watch  [Conversion v]

Alert me when conversion from [signup v] to [subscribed v]
[is below v] [20] % over 7 days.
Checked daily using complete UTC days through yesterday.

[> More options]
                                     [Cancel] [Preview alert]


New alert                                                 [x]

Historical preview
Breached on 30 of 30 days
##############################
Oct 30                  Nov 28
1 breach period

Name                                              [Edit name]
Conversion from signup to subscribed below 20% over 7 days

                                        [Back] [Create alert]
```

**Phone wizard** · Full-width sheet, persistent footer

```text
New alert                       [x]
Watch
[Conversion                      v]

From event
[signup                          v]
To event
[subscribed                      v]

Alert me when conversion
[is below v] [20] % over 7 days.
[> More options]
-----------------------------------
[Cancel]             [Preview alert]


New alert                       [x]
Historical preview
Breached on 30 of 30 days
##############################
Oct 30                  Nov 28
1 breach period

Name                    [Edit name]
Conversion from signup to
subscribed below 20% over 7 days
-----------------------------------
[Back]                [Create alert]
```

Use the existing roughly 576px desktop dialog. At 360px, give the sheet 16px insets, one vertically scrolling body, and a footer that stays above the keyboard and safe area. Let a long operator or event take its own line. Give disclosures real buttons, visible focus, and expanded state. Move focus to the new screen heading on transition.

## 3. Alert page

Use one status card, three recent checks, and a closed **Backtest** disclosure. The project’s existing **Live** and **Archived** links already handle navigation. The Forms detail page provides the wrapping header and disclosure pattern, and Monitoring provides the compact bordered card and action menu. [Form page](web/src/components/forms/FormPage.tsx:252) · [Monitoring](web/src/components/projects/MonitoringSection.tsx:295)

**Header and status.** Let the full alert name wrap. Give **Edit alert** the primary button and the ellipsis the accessible name **More actions**. Inside the card, put the state badge first, the last value in large tabular numerals, and one complete rule sentence directly underneath. Finish with the UTC window, local check time, and a secondary **Check now** button. Use the app’s rounded border, 16px padding, semibold headings, muted metadata, and existing state colours.

For a change rule, show the comparison value from the matching evaluation. For silence, say **“At last check, the latest event was less than a minute old”** and separately **“Checked 21 min ago.”** Apply the server’s zero floor when formatting historical ages too. For **No data** or **Broken**, bring the returned reason into the card. For **Pending**, use **Waiting for a check**. Show **Breached since …** only when the actual recent checks establish a start date. [Alert state and value helpers](web/src/lib/alerts.ts) · [Server age formatting](internal/alerts/format.go:17)

**Actions.** Make **More actions** a flat menu with **Snooze for 1 hour**, **Snooze for 1 day**, **Snooze for 1 week**, **Pause**, and, after a separator, **Archive**. A paused alert promotes **Resume** to the primary button. A snoozed alert promotes **Wake** and shows its end time. In those states, put **Edit alert** in the menu and suppress inapplicable snooze choices. Keep the blocked reason beside **Check now** whenever checks are unavailable. A pending request reads **Checking…**. An archived alert shows the archive date, its rule and history, and **Restore** as its sole management action.

**Recent checks.** Show the latest three actual evaluations, newest first, with **When**, **Value**, and **Outcome**. Keep error reasons with their rows. **Show all checks** expands the loaded history and exposes **Load more** when a cursor exists. In expanded history, show the applicable window, comparison, and volume as desktop columns or secondary text below the value on phone. Silence needs just the three core columns. Place **Backtest** below history and fetch the saved preview when opened.

**Editing.** **Edit alert** opens the same rule builder, prefilled, with the existing name and fixed source type. Use **Cancel / Preview changes**, then **Back / Save changes**. A name-only edit can reuse the saved definition’s preview. Agent-made alerts show a source description and a **View query** disclosure for their read-only query or silence filters. Their condition, window, and eligible minimum volume use the same controls. A stored definition the server can no longer read (`kind === ''`) retains the existing rename-only path with **Save name**.

**Desktop alert page**

```text
Signup to activation conversion                  [Edit alert] [...]

+----------------------------------------------------------------+
| (Breached)                                                     |
| 16.1%                                                          |
| Alert when visitor conversion from signup to activated is      |
| below 50% over 7 days.                                         |
| Nov 22-28 UTC  /  Checked 21 min ago               [Check now] |
+----------------------------------------------------------------+

Recent checks
When                        Value                   Outcome
Nov 28, 21:48               16.1%                   Breached
Nov 27, 19:12               19.0%                   Breached
Nov 26, 19:12               19.3%                   Breached
[Show all checks]

[> Backtest]
```

**Phone alert page**

```text
Signup to activation conversion
[Edit alert]                 [...]

+--------------------------------+
| (Breached)                     |
| 16.1%                          |
| Alert when visitor conversion  |
| from signup to activated is    |
| below 50% over 7 days.         |
| Nov 22-28 UTC                  |
| Checked 21 min ago [Check now] |
+--------------------------------+

Recent checks
When           Value    Outcome
Nov 28, 21:48  16.1%    Breached
Nov 27, 19:12  19.0%    Breached
Nov 26, 19:12  19.3%    Breached
[Show all checks]

[> Backtest]
```

## 4. List page

Two small changes to screenshot 1 earn their space. Put **Alerts** at the left of the **New alert** row so the bell destination has a visible name. Give the desktop value, sparkline, and state consistent column positions so a long snooze badge can wrap within its column. Keep each row a single link beginning with the alert name, the server’s alphabetical order, and the existing phone layout with the sparkline folded away.

## 5. Implementation tonight

1. **Share the rule inputs.** Reshape `TemplateFields` and `ConditionFields` into the visible sentence and **More options**. Reuse `Field`, the existing event-name lookup, `$page_view` fallback, and saved events missing from the lookup. In `alert-wizard.ts`, keep the template IDs, default construction, and name cap. In `alert-draft.ts`, retain validation, touched-field merging, `previewBody`, and `patchOf`. Apply the name-length check to edits too. Preserve fractional count thresholds such as `0.5`, conversion input `20%` → API `0.2`, relative change above 0 through 1000%, windows of 1–30 whole days, and silence of 1–720 whole hours. [Templates contract](docs/twillingate.md:1312)
2. **Wire the two screens and preview result.** Rewrite the step layout in `NewAlertDialog` and the copy and gap presentation in `BacktestResult`. Reuse the definition-keyed preview queries in `AlertBacktest`. Both create and definition edits should require a successful result matching the exact draft being submitted. Preserve the five-minute cache, double-submit protection, inline refusals, never-sent warnings, and navigation to the created alert. The current Create button checks the name and mutation state, so the preview-success check is a real behaviour change. [NewAlertDialog](web/src/components/alerts/NewAlertDialog.tsx:38)
3. **Recompose the detail page.** `AlertPage` owns read mode and the edit dialog. `AlertDefinition` supplies the rule sentence, `AlertEditor` the shared editor, `AlertActions` the visible action and menu, and `AlertHistory` the three-row and expanded views. Reuse `AlertStateBadge`, `useAlertActions`, pending-check polling, snooze expiry refresh, and history invalidation. Keep `AlertSparkline` on the list. On a 409, retain the draft and refetch the saved alert. If the effective definition changes underneath the draft, require its matching preview.
4. **Update the Playwright flows.** Keep the assertions about what reached the server, which route opened, and whether controls fit and work.

| Spec | Selector and copy changes |
|---|---|
| `alerts.spec.ts` | Replace the three step counters, template-card click, and **Next** with the default **Watch** selection and **Preview alert**. Assert the historical result, then **Edit name** to inspect the suggested **Name**. Replace **Watches** with the **Rule** region, open **Edit alert** before filling **Threshold**, and use **Preview changes → Save changes**. **History** becomes **Recent checks**. Reach snooze and archive through **More actions**. Retain the check poll, **Saved**, **Alert created**, archive/restore navigation, and list-link assertions. [Alerts spec](web/e2e/alerts.spec.ts:16) |
| `phone.spec.ts` | Run the existing document and dialog overflow checks on both screens at **360 × 740**. Exercise Conversion with **More options** open and assert the footer is in the viewport. Keep the 100-character duplicate-name case through **Edit name**, the live and archived long-name rows, and the first **Recent checks** row. Check expanded history at the same width. [Phone spec](web/e2e/phone.spec.ts:535) |
| `cursor.spec.ts` | Start the detail check in read mode, then open **Edit alert**, **More actions**, and **Backtest** explicitly. Replace the three wizard scans with the rule screen, expanded **More options**, and the completed preview with **Create alert** enabled. Include **Edit name** and the flat snooze menu items in the existing pointer scan. [Cursor spec](web/e2e/cursor.spec.ts:254) |