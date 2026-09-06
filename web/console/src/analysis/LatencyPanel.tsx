import { useMemo, useState } from 'react'
import { Link } from 'react-router'

import { diffAttributes, getHeatmap } from '../lib/api'
import type { AttributeDiffResult, Heatmap as HeatmapData, HeatmapCell } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { Heatmap } from '../charts/Heatmap'
import { formatBand } from '../charts/heat'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { EmptyState, ErrorState, Panel, Spinner } from '../ui/primitives'
import { formatClock, formatCount, formatDurationNs, formatPercent, shortId } from '../lib/format'
import './analysis.css'

/*
 * The distribution, the traces inside it, and what makes them different.
 *
 * The three are one panel rather than three pages because they are one
 * question asked in three steps: the heatmap shows a slow hump, a cell in it
 * holds the traces that made it, and the diff says what those traces have in
 * common that the fast ones do not. Splitting them would mean carrying a
 * duration band and a window by hand between screens.
 */

export interface LatencyPanelProps {
  service: string
  operation?: string
}

export function LatencyPanel({ service, operation }: LatencyPanelProps) {
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()
  const [selected, setSelected] = useState<HeatmapCell | null>(null)

  const heatmap = useResource<HeatmapData>(
    (signal) =>
      getHeatmap({ ...resolveWindow(), service, ...(operation ? { operation } : {}) }, signal),
    [service, operation, range.id, env],
    refresh.ms,
  )

  // Selecting a cell is a question about a band, not about a moment: the
  // window stays the page's window, and the band is what the diff splits on.
  // Comparing a cell against "everything faster than this band" is the
  // comparison an operator is making in their head anyway.
  const selectionKey = selected ? `${selected.ts}:${selected.bucket}` : ''
  const diff = useResource<AttributeDiffResult | null>(
    (signal) => {
      if (!selected) return Promise.resolve(null)
      return diffAttributes(
        {
          ...resolveWindow(),
          service,
          ...(operation ? { operation } : {}),
          selection: { min_duration_ns: selected.low_ns, max_duration_ns: selected.high_ns },
          baseline: { max_duration_ns: selected.low_ns },
          limit: 12,
        },
        signal,
      )
    },
    [service, operation, range.id, env, selectionKey],
  )

  const exemplars = selected?.exemplars ?? []

  const columns = useMemo<Column<AttributeRow>[]>(
    () => [
      { key: 'attribute', header: 'Attribute', render: (row) => `${row.key}=${row.value}` },
      {
        key: 'selection',
        header: 'In this band',
        align: 'right',
        numeric: true,
        render: (row) => formatPercent(row.selection_share),
        compare: (a, b) => a.selection_share - b.selection_share,
      },
      {
        key: 'baseline',
        header: 'In the fast ones',
        align: 'right',
        numeric: true,
        render: (row) => formatPercent(row.baseline_share),
        compare: (a, b) => a.baseline_share - b.baseline_share,
      },
      {
        key: 'lift',
        header: 'Lift',
        align: 'right',
        numeric: true,
        render: (row) => `${row.lift.toFixed(1)}×`,
        compare: (a, b) => a.lift - b.lift,
      },
    ],
    [],
  )

  return (
    <Panel
      title="Latency distribution"
      subtitle="Every span, by how long it took. Pick a cell to see its traces."
    >
      {heatmap.loading ? (
        <Spinner label="Loading the distribution" />
      ) : heatmap.error ? (
        <ErrorState error={heatmap.error} onRetry={heatmap.reload} />
      ) : (heatmap.data?.cells ?? []).length === 0 ? (
        <EmptyState
          title="No spans in this window"
          hint="Widen the window, or clear the environment filter."
        />
      ) : (
        <div className="latency-panel">
          <Heatmap
            data={heatmap.data!}
            selected={selected}
            onSelect={(cell) => setSelected((current) => (sameCell(current, cell) ? null : cell))}
          />

          {selected && (
            <div className="latency-detail">
              <div className="latency-selection">
                <strong>{formatBand(selected.low_ns, selected.high_ns)}</strong>
                <span>at {formatClock(selected.ts)}</span>
                <span>{formatCount(selected.count)} spans</span>
                {selected.errors > 0 && (
                  <span className="latency-failed">{formatCount(selected.errors)} failed</span>
                )}
              </div>

              <div className="latency-exemplars">
                <h4>Traces in this cell</h4>
                {exemplars.length === 0 ? (
                  <p className="latency-note">
                    The cell holds spans whose traces have already aged out of the retention window.
                  </p>
                ) : (
                  <ul>
                    {exemplars.map((exemplar) => (
                      <li key={exemplar.trace_id}>
                        <Link to={`/traces/${exemplar.trace_id}`}>{shortId(exemplar.trace_id)}</Link>
                        <span>{formatDurationNs(exemplar.duration_ns)}</span>
                        {exemplar.error && <span className="latency-failed">failed</span>}
                      </li>
                    ))}
                  </ul>
                )}
              </div>

              <div className="latency-diff">
                <h4>What is different about them</h4>
                {diff.loading ? (
                  <Spinner label="Comparing" />
                ) : diff.error ? (
                  <ErrorState error={diff.error} onRetry={diff.reload} />
                ) : (diff.data?.attributes ?? []).length === 0 ? (
                  <p className="latency-note">
                    Nothing separates these spans from the faster ones: no attribute is more common
                    here than it is below this band.
                  </p>
                ) : (
                  <>
                    <p className="latency-note">
                      {formatCount(diff.data?.selection_total ?? 0)} spans in the band against{' '}
                      {formatCount(diff.data?.baseline_total ?? 0)} faster ones.
                    </p>
                    <DataTable
                      columns={columns}
                      rows={diff.data?.attributes ?? []}
                      rowKey={(row) => `${row.key}=${row.value}`}
                      caption="Attributes ranked by how much of the slow band they explain"
                    />
                  </>
                )}
              </div>
            </div>
          )}
        </div>
      )}
    </Panel>
  )
}

type AttributeRow = NonNullable<AttributeDiffResult['attributes']>[number]

function sameCell(a: HeatmapCell | null, b: HeatmapCell): boolean {
  return a !== null && a.ts === b.ts && a.bucket === b.bucket
}
