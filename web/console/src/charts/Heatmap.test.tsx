import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { Heatmap } from './Heatmap'
import type { Heatmap as HeatmapData } from '../lib/api'

/*
 * The heatmap is a CSS grid that calls itself an ARIA grid, and those two want
 * opposite shapes: CSS grid wants every cell as a flat child of one container,
 * ARIA wants cells inside rows inside the grid. The flat shape won, so a
 * screen reader was handed a grid with no rows in it — which is not a grid,
 * and is announced as nothing in particular.
 *
 * What is asserted here is the structure, because it is the part that silently
 * stopped being true the moment the layout was written.
 */

function cell(ts: string, bucket: number, count: number, errors = 0) {
  return {
    ts,
    bucket,
    low_ns: 1_000_000 * 2 ** bucket,
    high_ns: 1_000_000 * 2 ** (bucket + 1),
    count,
    errors,
    exemplars: null,
  }
}

const data: HeatmapData = {
  step_seconds: 60,
  max_count: 40,
  total: 66,
  cells: [
    cell('2026-09-02T10:00:00Z', 1, 40),
    cell('2026-09-02T10:01:00Z', 1, 6),
    cell('2026-09-02T10:00:00Z', 3, 20, 4),
  ],
}

describe('the latency heatmap', () => {
  it('puts its cells in rows, so it is a grid and not a heap of cells', () => {
    render(<Heatmap data={data} />)

    const grid = screen.getByRole('grid', { name: 'Latency distribution over time' })
    const rows = within(grid).getAllByRole('row')
    // One per occupied latency band, plus the row of time ticks along the
    // bottom. A band with no cells between two that have them is kept.
    expect(rows.length).toBeGreaterThanOrEqual(3)

    // Every cell belongs to one of them; before this they were all siblings of
    // the rows they looked like they were in.
    for (const gridcell of within(grid).getAllByRole('gridcell')) {
      expect(rows.some((row) => row.contains(gridcell))).toBe(true)
    }
  })

  it('names each band once, on its row', () => {
    render(<Heatmap data={data} />)

    const grid = screen.getByRole('grid')
    const headers = within(grid).getAllByRole('rowheader')
    expect(headers.length).toBe(within(grid).getAllByRole('row').length - 1)
  })

  it('spells out a cell for a reader who cannot see the colour', () => {
    render(<Heatmap data={data} />)

    expect(screen.getByText(/40 spans between/)).toBeInTheDocument()
  })
})
