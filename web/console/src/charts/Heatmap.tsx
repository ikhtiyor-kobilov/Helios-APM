import { useMemo } from 'react'

import type { HeatmapCell, Heatmap as HeatmapData } from '../lib/api'
import { formatClock, formatCount } from '../lib/format'
import { formatBand, heatColor, legendStops } from './heat'
import './heat.css'
import { useT } from '../i18n/I18nProvider'

/*
 * The latency distribution over time.
 *
 * A percentile line is three points on a distribution that is usually two
 * humps — a fast path and a slow one — and it moves when the mix between them
 * changes without anything getting slower. The heatmap shows the humps, and a
 * cell is a way into the traces inside it rather than a picture to look at.
 *
 * Rows are logarithmic latency bands, slowest at the top, because that is
 * where the eye goes and where the problem is. Empty bands between two
 * occupied ones are kept: a gap in the distribution is a fact about the
 * service, usually a timeout or a cache.
 */

export interface HeatmapProps {
  data: HeatmapData
  selected?: HeatmapCell | null
  onSelect?: (cell: HeatmapCell) => void
}

interface Column {
  ts: string
  cells: Map<number, HeatmapCell>
}

export function Heatmap({ data, selected, onSelect }: HeatmapProps) {
  const t = useT()
  const grid = useMemo(() => buildGrid(data.cells ?? []), [data.cells])

  if (grid.columns.length === 0) {
    return null
  }

  return (
    <div className="heatmap">
      <div
        className="heatmap-grid"
        role="grid"
        aria-label={t('heatmap.label')}
        style={{
          gridTemplateColumns: `var(--heat-axis) repeat(${grid.columns.length}, minmax(4px, 1fr))`,
        }}
      >
        {grid.buckets.map((bucket) => (
          <Row
            key={bucket}
            bucket={bucket}
            columns={grid.columns}
            max={data.max_count}
            selected={selected ?? null}
            onSelect={onSelect}
            label={grid.labels.get(bucket) ?? ''}
          />
        ))}

        {/* The time axis is a row of the grid like any other. It used to be a
            corner and N ticks loose among the cells, which put unroled
            children directly inside a role="grid" — and a grid with children
            that are not rows is not a grid at all. */}
        <div className="heatmap-row" role="row">
          <div className="heatmap-axis heatmap-axis-corner" role="columnheader" />
          {grid.columns.map((column, index) => (
            <div className="heatmap-tick" role="columnheader" key={column.ts}>
              {/* Every column labelled is unreadable at a hundred columns, and
                  one label per column width is not something CSS can decide. */}
              {index % Math.ceil(grid.columns.length / 6) === 0 ? formatClock(column.ts) : ''}
            </div>
          ))}
        </div>
      </div>

      <div className="heatmap-legend">
        <span className="heatmap-legend-label">{t('heatmap.legend')}</span>
        {legendStops(data.max_count).map((stop) => (
          <span className="heatmap-legend-stop" key={stop}>
            <span className="heatmap-swatch" style={{ background: heatColor(stop, data.max_count) }} />
            {formatCount(stop)}
          </span>
        ))}
        <span className="heatmap-legend-stop">
          {/* Asked of the same function that fills the cells. It used to be a
              literal hsl() in the stylesheet holding a second copy of the
              scale's error hue, which is how a legend ends up disagreeing with
              the grid it explains. */}
          <span
            className="heatmap-swatch"
            style={{ background: heatColor(data.max_count, data.max_count, 1) }}
          />
          failures
        </span>
      </div>
    </div>
  )
}

function Row({
  bucket,
  label,
  columns,
  max,
  selected,
  onSelect,
}: {
  bucket: number
  label: string
  columns: Column[]
  max: number
  selected: HeatmapCell | null
  onSelect?: (cell: HeatmapCell) => void
}) {
  return (
    /*
     * A real element, not a fragment. The cells were direct children of the
     * grid because that is what CSS grid needs to lay them out in one
     * coordinate system — so the row a reader sees was a visual coincidence
     * and there was nothing in the markup a screen reader could call a row.
     * `subgrid` gets both: this is a grid box that borrows its parent's
     * columns, so the cells still line up across every row while the row
     * itself exists and can carry the role.
     */
    <div className="heatmap-row" role="row">
      <div className="heatmap-axis" role="rowheader">
        {label}
      </div>
      {columns.map((column) => {
        const cell = column.cells.get(bucket)
        if (!cell) {
          return <div className="heatmap-cell heatmap-cell-empty" key={column.ts} role="gridcell" />
        }

        const isSelected =
          selected !== null && selected.ts === cell.ts && selected.bucket === cell.bucket
        const errorRatio = cell.count > 0 ? cell.errors / cell.count : 0

        return (
          <button
            type="button"
            key={column.ts}
            role="gridcell"
            className={`heatmap-cell${isSelected ? ' is-selected' : ''}`}
            style={{ background: heatColor(cell.count, max, errorRatio) }}
            // The title is the whole cell in words: a heatmap read with a
            // screen reader, or squinted at, is otherwise colour alone.
            title={`${formatClock(cell.ts)} · ${label} · ${formatCount(cell.count)} spans${
              cell.errors > 0 ? `, ${formatCount(cell.errors)} failed` : ''
            }`}
            onClick={() => onSelect?.(cell)}
          >
            <span className="sr-only">
              {formatCount(cell.count)} spans between {label} at {formatClock(cell.ts)}
            </span>
          </button>
        )
      })}
    </div>
  )
}

/** Groups cells into columns by timestamp and rows by band, keeping every band
 *  between the fastest and the slowest so a gap stays visible. */
function buildGrid(cells: readonly HeatmapCell[]): {
  columns: Column[]
  buckets: number[]
  labels: Map<number, string>
} {
  const columns = new Map<string, Column>()
  const labels = new Map<number, string>()
  let lowest = Number.POSITIVE_INFINITY
  let highest = Number.NEGATIVE_INFINITY

  for (const cell of cells) {
    let column = columns.get(cell.ts)
    if (!column) {
      column = { ts: cell.ts, cells: new Map() }
      columns.set(cell.ts, column)
    }
    column.cells.set(cell.bucket, cell)

    labels.set(cell.bucket, formatBand(cell.low_ns, cell.high_ns))
    lowest = Math.min(lowest, cell.bucket)
    highest = Math.max(highest, cell.bucket)
  }

  const buckets: number[] = []
  if (Number.isFinite(lowest) && Number.isFinite(highest)) {
    // Slowest first: the top of the picture is where the problem is.
    for (let bucket = highest; bucket >= lowest; bucket -= 1) buckets.push(bucket)
  }

  return {
    columns: [...columns.values()].sort((a, b) => a.ts.localeCompare(b.ts)),
    buckets,
    labels,
  }
}
