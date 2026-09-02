import { useMemo, useState } from 'react'
import type { ReactNode } from 'react'

import './DataTable.css'

/*
 * A sortable table.
 *
 * Sorting is client-side on purpose: the rollups this console shows are tens
 * to hundreds of rows, and a round trip to reorder a list already in memory
 * would make the console feel slower than the API it is reading.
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
}

export type SortDirection = 'asc' | 'desc'

export interface DataTableProps<T> {
  columns: Column<T>[]
  rows: T[]
  rowKey: (row: T) => string
  initialSort?: { key: string; direction: SortDirection }
  onRowClick?: (row: T) => void
  isRowActive?: (row: T) => boolean
  empty?: ReactNode
  caption?: string
}

export function DataTable<T>({
  columns,
  rows,
  rowKey,
  initialSort,
  onRowClick,
  isRowActive,
  empty = 'Nothing in this window.',
  caption,
}: DataTableProps<T>) {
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
                {empty}
              </td>
            </tr>
          ) : (
            sorted.map((row) => (
              <tr
                key={rowKey(row)}
                className={[
                  onRowClick ? 'clickable' : '',
                  isRowActive?.(row) ? 'active' : '',
                ]
                  .filter(Boolean)
                  .join(' ')}
                onClick={onRowClick ? () => onRowClick(row) : undefined}
                tabIndex={onRowClick ? 0 : undefined}
                onKeyDown={
                  onRowClick
                    ? (event) => {
                        if (event.key === 'Enter' || event.key === ' ') {
                          event.preventDefault()
                          onRowClick(row)
                        }
                      }
                    : undefined
                }
              >
                {columns.map((column) => (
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
                    {column.render(row)}
                  </td>
                ))}
              </tr>
            ))
          )}
        </tbody>
      </table>
    </div>
  )
}
