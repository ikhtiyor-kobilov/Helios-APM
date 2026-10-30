import { useMemo, useState } from 'react'
import type { MouseEvent, ReactNode } from 'react'
import { Link } from 'react-router'

import { useI18n } from '../i18n/I18nProvider'

import './DataTable.css'

/*
 * A sortable table.
 *
 * Sorting is client-side on purpose: a round trip to reorder a list already
 * in memory would make the console feel slower than the API it is reading.
 *
 * Rendering is not. An estate of a thousand services is a thousand rows of
 * links, dots and numbers, and mounting all of them costs the first paint
 * more than the request did. The table sorts every row and renders the first
 * `pageSize`, with the rest a click away — the order is always the order of
 * the whole list, so the worst row is on the first page whatever the size.
 */

export interface Column<T> {
  key: string
  header: ReactNode
  render: (row: T) => ReactNode
  /** Provide to make the column sortable. */
  compare?: (a: T, b: T) => number
  align?: 'left' | 'right'
  /** A CSS width for the column, when the content should not decide it. */
  width?: string
  /** Renders monospaced and tabular. */
  numeric?: boolean
  title?: string
  /*
   * How large this row is next to the others, drawn as a bar beside the value.
   *
   * 41.8k and 182k set in the same type at the same weight are the same size
   * to the eye; a reader has to read every row to find the one that matters.
   * The bar is the row's share of the largest in the list (not of the page),
   * so sorting by another column keeps the bars honest.
   */
  magnitude?: (row: T) => number
  /** The bar's colour for this row, when its size is also a verdict. */
  magnitudeColor?: (row: T) => string | undefined
}

export type SortDirection = 'asc' | 'desc'

export interface DataTableProps<T> {
  columns: Column<T>[]
  rows: T[]
  rowKey: (row: T) => string
  initialSort?: { key: string; direction: SortDirection }
  onRowClick?: (row: T) => void
  /*
   * A row that navigates.
   *
   * The service list and the trace list are the two ways into everything else
   * in this console, and both were a click handler on a focusable `<tr>`: no
   * ctrl-click, no middle-click, no "open in new tab", no address to copy, and
   * a focus stop that announced itself as a plain table row. Comparing four
   * traces means having four of them open.
   *
   * Given this, the first column's content becomes a real link and the rest of
   * the row stays clickable for the mouse.
   */
  rowHref?: (row: T) => string
  /** The link's accessible name, when the first cell is not plain text — a
   *  status dot and two spans read as one run-on string otherwise. */
  linkLabel?: (row: T) => string
  isRowActive?: (row: T) => boolean
  empty?: ReactNode
  caption?: string
  /** Rows rendered before "show more". */
  pageSize?: number
}

const PAGE = 100

export function DataTable<T>({
  columns,
  rows,
  rowKey,
  initialSort,
  onRowClick,
  rowHref,
  linkLabel,
  isRowActive,
  empty,
  caption,
  pageSize = PAGE,
}: DataTableProps<T>) {
  const { t, tn } = useI18n()
  const [shown, setShown] = useState(pageSize)
  const [sort, setSort] = useState<{ key: string; direction: SortDirection } | null>(
    initialSort ?? null,
  )

  const sorted = useMemo(() => {
    if (!sort) return rows
    const column = columns.find((c) => c.key === sort.key)
    if (!column?.compare) return rows
    const factor = sort.direction === 'asc' ? 1 : -1
    return [...rows].sort((a, b) => factor * column.compare!(a, b))
  }, [rows, sort, columns])
  const visible = sorted.length > shown ? sorted.slice(0, shown) : sorted

  const largest = useMemo(() => {
    const out: Record<string, number> = {}
    for (const column of columns) {
      if (!column.magnitude) continue
      let max = 0
      for (const row of rows) {
        const value = column.magnitude(row)
        if (Number.isFinite(value) && value > max) max = value
      }
      out[column.key] = max
    }
    return out
  }, [columns, rows])

  function toggle(column: Column<T>) {
    if (!column.compare) return
    setSort((current) => {
      if (current?.key !== column.key) {
        // First click on a new column shows the largest values first: on this
        // screen those are the ones worth looking at.
        return { key: column.key, direction: column.numeric ? 'desc' : 'asc' }
      }
      return { key: column.key, direction: current.direction === 'asc' ? 'desc' : 'asc' }
    })
  }

  return (
    <div className="table-scroll">
      <table className="data-table">
        {caption && <caption className="sr-only">{caption}</caption>}
        <thead>
          <tr>
            {columns.map((column) => {
              const active = sort?.key === column.key
              return (
                <th
                  key={column.key}
                  scope="col"
                  style={column.width ? { width: column.width } : undefined}
                  className={[
                    column.align === 'right' ? 'align-right' : '',
                    column.numeric ? 'num' : '',
                    column.compare ? 'sortable' : '',
                  ]
                    .filter(Boolean)
                    .join(' ')}
                  aria-sort={active ? (sort.direction === 'asc' ? 'ascending' : 'descending') : 'none'}
                >
                  {column.compare ? (
                    <button type="button" className="th-button" onClick={() => toggle(column)}>
                      <span>{column.header}</span>
                      <span className={active ? 'sort-mark sort-active' : 'sort-mark'} aria-hidden="true">
                        {active ? (sort.direction === 'asc' ? '↑' : '↓') : '↕'}
                      </span>
                    </button>
                  ) : (
                    column.header
                  )}
                </th>
              )
            })}
          </tr>
        </thead>
        <tbody>
          {sorted.length === 0 ? (
            <tr>
              <td className="table-empty" colSpan={columns.length}>
                {empty ?? t('state.empty.default')}
              </td>
            </tr>
          ) : (
            visible.map((row) => {
              const href = rowHref?.(row)
              return (
                <tr
                  key={rowKey(row)}
                  className={[
                    onRowClick || href ? 'clickable' : '',
                    isRowActive?.(row) ? 'active' : '',
                  ]
                    .filter(Boolean)
                    .join(' ')}
                  onClick={
                    href
                      ? (event) => {
                          if (!isPlainClick(event)) return
                          // Forwarded to the row's own link rather than routed
                          // from here. A `useNavigate` at the top of this file
                          // would put every table in the console inside a
                          // Router, including the ones that do not navigate,
                          // and the hook throws where there is none.
                          event.currentTarget
                            .querySelector<HTMLAnchorElement>('a.row-link')
                            ?.click()
                        }
                      : onRowClick
                        ? () => onRowClick(row)
                        : undefined
                  }
                  // Only a row that is not a link is a focus stop of its own.
                  // Where there is a link, that is the stop — and a `<tr>` with
                  // a tabindex and no role announces nothing at all.
                  tabIndex={!href && onRowClick ? 0 : undefined}
                  onKeyDown={
                    !href && onRowClick
                      ? (event) => {
                          if (event.key === 'Enter' || event.key === ' ') {
                            event.preventDefault()
                            onRowClick(row)
                          }
                        }
                      : undefined
                  }
                >
                  {columns.map((column, index) => (
                    <td
                      key={column.key}
                      title={column.title}
                      className={[
                        column.align === 'right' ? 'align-right' : '',
                        column.numeric ? 'num' : '',
                      ]
                        .filter(Boolean)
                        .join(' ')}
                    >
                      {href && index === 0 ? (
                        <Link className="row-link" to={href} aria-label={linkLabel?.(row)}>
                          {column.render(row)}
                        </Link>
                      ) : column.magnitude ? (
                        <span className="cell-magnitude">
                          <span className="magnitude-track" aria-hidden="true">
                            <span
                              className="magnitude-fill"
                              style={{
                                width: `${share(column.magnitude(row), largest[column.key] ?? 0) * 100}%`,
                                ...(column.magnitudeColor?.(row) ? { background: column.magnitudeColor(row) } : {}),
                              }}
                            />
                          </span>
                          <span className="magnitude-value">{column.render(row)}</span>
                        </span>
                      ) : (
                        column.render(row)
                      )}
                    </td>
                  ))}
                </tr>
              )
            })
          )}
        </tbody>
      </table>
      {sorted.length > visible.length && (
        <div className="table-more">
          <span className="cell-sub">{t('table.showing', { shown: visible.length, total: sorted.length })}</span>
          <button type="button" className="button" onClick={() => setShown((n) => n + pageSize)}>
            {tn('table.more', Math.min(pageSize, sorted.length - visible.length))}
          </button>
          <button type="button" className="button" onClick={() => setShown(sorted.length)}>
            {t('table.all', { count: sorted.length })}
          </button>
        </div>
      )}
    </div>
  )
}

/** A row's part of the largest, never quite nothing: a row that is in the list
 *  had some, and a bar of zero width reads as "none" rather than "little". */
function share(value: number, largest: number): number {
  if (!(largest > 0) || !Number.isFinite(value) || value <= 0) return 0
  return Math.max(0.02, Math.min(1, value / largest))
}

/*
 * Whether this console should act on a click, or leave it to the browser.
 *
 * The link in the first cell handles its own clicks — including the ones that
 * mean "somewhere else": ctrl and meta open a tab, shift opens a window, the
 * middle button opens a tab. Navigating here as well would open the row in a
 * new tab and move the current one at the same time.
 */
function isPlainClick(event: MouseEvent): boolean {
  if (event.defaultPrevented) return false
  if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return false
  if (event.button !== 0) return false
  // The anchor is already navigating; this would be the second one.
  return !(event.target instanceof Element) || event.target.closest('a') === null
}
