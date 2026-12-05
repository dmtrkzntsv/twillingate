import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react'
import { ArrowDownIcon, ArrowUpIcon } from 'lucide-react'
import { useCardMode } from '@/components/share/card-mode'
import { FilterBar, PageFooter } from '@/components/table-filters'
import { Checkbox } from '@/components/ui/checkbox'
import { Table as ShadcnTable, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { approx, approximate, formatValue, type Format } from '@/lib/format'
import {
  applyView,
  distinctValues,
  emptyView,
  isDecimal,
  liveFilters,
  type OptionLoader,
  type Sort,
  type TableView,
} from '@/lib/table-view'
import type { Contract, Example, SqlData, WidgetProps } from './types'

interface TableProps {
  formats?: Record<string, Format>
  colorscale?: string[]
  mode?: 'local' | 'remote'
}

export const contract: Contract = {
  description:
    'Every column the query returns, in order; a raw drill-down table for a card that lists rows. Viewers sort it by clicking a header. Viewers filter it by column; with mode "remote" filters, sort and paging run on the server over the whole result.',
  accepts: ['sql', 'query'],
  inputs: { open: true, columns: [] },
  props: {
    type: 'object',
    properties: {
      formats: { type: 'object', additionalProperties: { enum: ['number', 'percent', 'duration'] } },
      colorscale: { type: 'array', items: { type: 'string' } },
      mode: { enum: ['local', 'remote'] },
    },
    additionalProperties: false,
  },
  defaultWidth: 6,
  defaultHeight: 10,
}

export const examples: Example[] = [
  {
    title: 'Top referrers',
    props: { formats: { visitors: 'number', bounce_rate: 'percent' }, colorscale: ['visitors'] },
    data: {
      columns: ['referrer', 'visitors', 'bounce_rate'],
      rows: [
        ['google.com', '620', '0.38'],
        ['(direct)', '410', '0.30'],
        ['bing.com', '180', '0.44'],
        ['github.com', '140', '0.27'],
        ['twitter.com', '95', '0.52'],
        ['duckduckgo.com', '60', '0.41'],
      ],
      truncated: false,
    },
  },
  {
    title: 'Filterable rows',
    props: { formats: { Count: 'number' } },
    data: {
      columns: ['Attribute', 'Day', 'Value', 'Count'],
      rows: [
        ['$os', '2026-09-30', 'iOS', '1240'],
        ['$os', '2026-09-30', 'Android', '860'],
        ['plan', '2026-09-30', 'pro', '410'],
        ['plan', '2026-09-30', 'free', '1690'],
        ['$os', '2026-09-29', 'iOS', '1180'],
        ['$os', '2026-09-29', 'Android', '905'],
        ['plan', '2026-09-29', 'pro', '395'],
        ['plan', '2026-09-29', 'free', '1720'],
      ],
      truncated: false,
    },
  },
]

const LOCAL_PAGE = 1000

/** The most rows a share card shows before "and N more"; fewer when fewer fit. */
export const CARD_ROWS = 8

export default function Table({
  data,
  props,
  view: controlled,
  onView,
  fetchDistinct,
  page,
  viewError,
  reloading,
  onRow,
  selection,
  checking,
  rowIds,
}: WidgetProps<TableProps>) {
  const sql = data as SqlData
  const card = useCardMode()
  const uid = useId()
  // On a card, drop a row at a time until the table fits its box: each
  // pass runs before paint, so only the fitted table is ever drawn. jsdom
  // measures nothing, so a test sees all CARD_ROWS.
  const box = useRef<HTMLDivElement>(null)
  const [fit, setFit] = useState(CARD_ROWS)
  useLayoutEffect(() => {
    const el = box.current
    if (card && el && fit > 1 && el.scrollHeight > el.clientHeight + 1) setFit(fit - 1)
  })
  // Without view and onView (the gallery), the table keeps its own, in memory.
  const [ownView, setOwnView] = useState<TableView>(emptyView)
  const [view, setView] = controlled !== undefined && onView !== undefined ? [controlled, onView] : [ownView, setOwnView]

  const remote = props.mode === 'remote'
  // A sort on a column the query no longer returns is kept but not applied: query order.
  const sort = view.sort && sql.columns.includes(view.sort.column) ? view.sort : null
  const local = remote ? null : applyView(sql.rows, sql.columns, { ...view, sort }, LOCAL_PAGE)

  // Rows can drop away under the page shown (a refresh, a refetch): move back
  // to the last page that has rows rather than show an empty one. A remote
  // answer counts only once it is the answer for this page.
  const shown = local
    ? { offset: view.offset, limit: LOCAL_PAGE, matched: local.matched }
    : page?.offset === view.offset
      ? page
      : undefined
  const pastEnd = shown !== undefined && shown.matched > 0 && shown.offset >= shown.matched
  useEffect(() => {
    if (pastEnd) setView({ ...view, offset: Math.floor((shown.matched - 1) / shown.limit) * shown.limit })
    // Only a new answer or page can end up past the end.
  }, [pastEnd, shown?.matched, shown?.offset])

  // An unfiltered empty result is the card's empty state; a filtered one keeps the bar.
  if (sql.rows.length === 0 && liveFilters(view, sql.columns).length === 0) return null

  const formats = props.formats ?? {}
  const colorscale = new Set(props.colorscale ?? [])

  const numericColumns = new Set(
    sql.columns.filter((_, i) => sql.rows.every((row) => (row[i] ?? '') === '' || isDecimal(row[i])))
  )

  const ranges = new Map<string, { min: number; max: number }>()
  sql.columns.forEach((col, i) => {
    if (!colorscale.has(col)) return
    const values = sql.rows
      .map((row) => row[i])
      .filter((v) => v !== '')
      .map(Number)
    if (values.length === 0) return
    ranges.set(col, { min: Math.min(...values), max: Math.max(...values) })
  })

  const loaded = local ? local.rows : sql.rows
  // A card has no pager: its first rows, then how many it leaves out. A
  // cut-short answer with no server count (sql.truncated, no page.matched)
  // has more rows than were loaded, so the count is only a floor: "and N+
  // more", or "and more" when every loaded row is shown.
  const rows = card ? loaded.slice(0, fit) : loaded
  const more = card ? (page?.matched ?? local?.matched ?? sql.rows.length) - rows.length : 0
  const moreUnknown = card && sql.truncated === true && page?.matched === undefined
  const moreText = moreUnknown
    ? more > 0
      ? `and ${more.toLocaleString('en-US')}+ more`
      : 'and more'
    : `and ${more.toLocaleString('en-US')} more`
  const options: OptionLoader =
    remote && fetchDistinct
      ? fetchDistinct
      : (column, filters) =>
          Promise.resolve(distinctValues(sql.rows, sql.columns, column, filters).map((v) => ({ ...v, capped: false })))

  // Numbers read biggest first, text A to Z; the third click is query order again. A new sort starts on page one.
  const cycle = (col: string) => {
    const first: Sort['dir'] = numericColumns.has(col) ? 'desc' : 'asc'
    const next: Sort | null =
      sort?.column !== col
        ? { column: col, dir: first }
        : sort.dir === first
          ? { column: col, dir: first === 'asc' ? 'desc' : 'asc' }
          : null
    setView({ ...view, sort: next, offset: 0 })
  }

  // Row checkboxes only where rows are server rows: a remote table's page, off a card.
  const selecting = selection && onRow && remote && !card ? selection : undefined
  const allSelected = selecting !== undefined && rows.length > 0 && rows.every((_, ri) => selecting.selected.has(ri))
  const someSelected = selecting !== undefined && rows.some((_, ri) => selecting.selected.has(ri))
  const toggle = (ri: number) => {
    if (!selecting) return
    const next = new Set(selecting.selected)
    if (next.has(ri)) next.delete(ri)
    else next.add(ri)
    selecting.onChange(next)
  }
  const span = sql.columns.length + (selecting ? 1 : 0)

  return (
    <div className="flex h-full flex-col">
      {!card && (
        <FilterBar
          columns={sql.columns}
          numeric={numericColumns}
          formats={formats}
          view={view}
          onView={setView}
          options={options}
          error={viewError}
        />
      )}
      {rows.length === 0 ? (
        <p className="py-6 text-center text-sm text-muted-foreground">No rows match these filters</p>
      ) : (
        <div ref={box} className={`min-h-0 flex-1 ${card ? 'overflow-hidden' : 'overflow-auto'}`}>
          <ShadcnTable>
            <TableHeader>
              <TableRow>
                {selecting && (
                  <TableHead className="h-8 w-8 pr-0">
                    <Checkbox
                      aria-label="Select all rows"
                      checked={allSelected ? true : someSelected ? 'indeterminate' : false}
                      onCheckedChange={() => selecting.onChange(allSelected ? new Set() : new Set(rows.map((_, ri) => ri)))}
                    />
                  </TableHead>
                )}
                {sql.columns.map((col) => {
                  const dir = sort?.column === col ? sort.dir : undefined
                  const Arrow = dir === 'asc' ? ArrowUpIcon : ArrowDownIcon
                  return (
                    <TableHead
                      key={col}
                      aria-sort={dir && (dir === 'asc' ? 'ascending' : 'descending')}
                      className={`${card ? 'h-11 text-[length:var(--card-type)]' : 'h-8 text-xs'} font-medium text-muted-foreground ${numericColumns.has(col) ? 'text-right' : ''}`}
                    >
                      {card ? (
                        col
                      ) : (
                        <button
                          type="button"
                          onClick={() => cycle(col)}
                          className={`inline-flex items-center gap-1 rounded-sm outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring ${
                            numericColumns.has(col) ? 'flex-row-reverse' : ''
                          } ${dir ? 'text-foreground' : ''}`}
                        >
                          {col}
                          <Arrow aria-hidden className={`size-3 ${dir ? '' : 'invisible'}`} />
                        </button>
                      )}
                    </TableHead>
                  )
                })}
              </TableRow>
            </TableHeader>
            <TableBody className={`transition-opacity ${reloading ? 'opacity-60' : ''}`}>
              {rows.map((row, ri) => (
                <TableRow
                  key={ri}
                  {...(onRow && remote && !card && !selecting
                    ? {
                        role: 'button',
                        tabIndex: 0,
                        'data-row-id': rowIds?.[ri],
                        'aria-describedby': checking?.has(ri) ? `${uid}-checking-${ri}` : undefined,
                        className: 'outline-none focus-visible:bg-muted/50 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset',
                        onClick: () => onRow(ri),
                        onKeyDown: (e: KeyboardEvent<HTMLTableRowElement>) => {
                          if (e.key !== 'Enter' && e.key !== ' ') return
                          e.preventDefault()
                          onRow(ri)
                        },
                      }
                    : // With checkboxes the row cannot be a button (a button holds no
                      // controls): its first cell holds one, stretched over the row.
                      selecting
                      ? { className: 'relative' }
                      : {})}
                  data-state={selecting?.selected.has(ri) ? 'selected' : undefined}
                >
                  {selecting && (
                    // Above the stretched button; the cell takes the click, so
                    // missing the box by a little never opens the row.
                    <TableCell className="relative z-10 w-8 py-1.5 pr-0" onClick={() => toggle(ri)}>
                      <Checkbox
                        aria-label={`Select row ${ri + 1}`}
                        checked={selecting.selected.has(ri)}
                        onClick={(e) => e.stopPropagation()}
                        onCheckedChange={() => toggle(ri)}
                      />
                    </TableCell>
                  )}
                  {sql.columns.map((col, ci) => {
                    const raw = row[ci] ?? ''
                    const format = formats[col]
                    const text = approx(
                      format ? formatValue(raw === '' ? null : Number(raw), format) : raw,
                      approximate(sql, col)
                    )
                    const range = ranges.get(col)
                    const style =
                      range && raw !== ''
                        ? {
                            backgroundColor: `color-mix(in oklab, var(--chart-1) ${
                              // Capped below full strength, so the cell's own text stays readable on it.
                              ((Number(raw) - range.min) / (range.max - range.min || 1)) * 45
                            }%, transparent)`,
                          }
                        : undefined
                    return (
                      <TableCell
                        key={col}
                        className={`${card ? 'py-1 text-[19px]' : 'py-1.5'} ${numericColumns.has(col) ? 'text-right tabular-nums' : ''}`}
                        style={style}
                      >
                        {selecting && ci === 0 ? (
                          <button
                            type="button"
                            aria-label={row.join(' ')}
                            aria-describedby={checking?.has(ri) ? `${uid}-checking-${ri}` : undefined}
                            data-row-id={rowIds?.[ri]}
                            onClick={() => onRow?.(ri)}
                            className="text-left outline-none after:absolute after:inset-0 focus-visible:after:ring-2 focus-visible:after:ring-ring focus-visible:after:ring-inset"
                          >
                            {text}
                          </button>
                        ) : (
                          text
                        )}
                        {ci === 0 && remote && !card && checking?.has(ri) && (
                          <span id={`${uid}-checking-${ri}`} className="ml-2 text-xs font-normal text-muted-foreground">
                            <span aria-hidden>Checking…</span>
                            <span className="sr-only">Checking for spam</span>
                          </span>
                        )}
                      </TableCell>
                    )
                  })}
                </TableRow>
              ))}
              {(more > 0 || moreUnknown) && (
                <TableRow className="hover:bg-transparent">
                  <TableCell colSpan={span} className="py-1.5 text-[length:var(--card-type)] text-muted-foreground">
                    {moreText}
                  </TableCell>
                </TableRow>
              )}
            </TableBody>
          </ShadcnTable>
        </div>
      )}
      {card ? null : local ? (
        <PageFooter
          offset={view.offset}
          limit={LOCAL_PAGE}
          matched={local.matched}
          onOffset={(offset) => setView({ ...view, offset })}
          note={sql.truncated ? 'Filters apply to the loaded rows; this table needs mode "remote"' : undefined}
        />
      ) : (
        page && (
          <PageFooter
            offset={page.offset}
            limit={page.limit}
            matched={page.matched}
            onOffset={(offset) => setView({ ...view, offset })}
          />
        )
      )}
    </div>
  )
}
