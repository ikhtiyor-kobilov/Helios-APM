import { useState } from 'react'
import type { ReactNode } from 'react'

import './DataTable.css'

/*
 * Sorting for a table that is not a DataTable.
 *
 * The admin tables are written by hand — checkboxes, inline forms, rows that
 * open — and run to sixty rows with no way to bring the oldest or the failing
 * ones to the top. This gives one the DataTable's header: a button per column
 * with aria-sort, the same marks, and the same first click (numbers largest
 * first, words from A). The rows are sorted before any paging, so page one is
 * the top of the whole list.
 */

type Compare<T> = (a: T, b: T) => number

interface Sort {
  key: string
  direction: 'asc' | 'desc'
}

export function useSort<T>(rows: readonly T[], columns: Record<string, { compare: Compare<T>; numeric?: boolean }>) {
  const [sort, setSort] = useState<Sort | null>(null)
  const by = sort ? columns[sort.key] : undefined
  const sorted = by && sort ? [...rows].sort((a, b) => (sort.direction === 'asc' ? 1 : -1) * by.compare(a, b)) : rows

  function header(key: string, label: ReactNode, className?: string) {
    const active = sort?.key === key
    const toggle = () =>
      setSort((current) =>
        current?.key === key ? { key, direction: current.direction === 'asc' ? 'desc' : 'asc' } : { key, direction: columns[key]?.numeric ? 'desc' : 'asc' },
      )
    return (
      <th scope="col" className={['sort-th', className].filter(Boolean).join(' ')} aria-sort={active ? (sort!.direction === 'asc' ? 'ascending' : 'descending') : 'none'}>
        <button type="button" className="th-button" onClick={toggle}>
          <span>{label}</span>
          <span className={active ? 'sort-mark sort-active' : 'sort-mark'} aria-hidden="true">
            {active ? (sort!.direction === 'asc' ? '↑' : '↓') : '↕'}
          </span>
        </button>
      </th>
    )
  }

  return { sorted, header }
}
