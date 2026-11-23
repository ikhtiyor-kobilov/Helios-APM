import { useMemo, useState } from 'react'

import { getCallGraph } from '../lib/api'
import type { CallGraph, CallGraphNode } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { formatDurationNs, formatPercent } from '../lib/format'
import { EmptyState, ErrorState, Spinner } from '../ui/primitives'
import { hotPathKeys, UNEXPLAINED_HINT_SHARE, visibleCallRows } from './callgraph'
import '../ui/DataTable.css'
import './callgraph.css'

/*
 * A trace as a call tree: where the time went, rather than when.
 *
 * Asked for only when the tab is open, so the waterfall's own load is
 * unchanged. A profiler-made row says so twice — a marker and an "≈" before
 * its times — because its time is a sample, and a sampled 300 ms beside a
 * measured 300 ms must never read as the same kind of number.
 */

interface Props {
  traceId: string
  selectedId: string | null
  onSelect: (spanId: string) => void
}

export function CallGraphView({ traceId, selectedId, onSelect }: Props) {
  const t = useT()
  const graph = useResource<CallGraph>((signal) => getCallGraph(traceId, signal), [traceId])

  if (graph.error) return <ErrorState error={graph.error} onRetry={graph.reload} />
  if (!graph.data) return <Spinner label={t('callgraph.loading')} />
  if (graph.data.roots.length === 0) return <EmptyState title={t('trace.empty.title')} />
  return <CallGraphTree graph={graph.data} selectedId={selectedId} onSelect={onSelect} />
}

function CallGraphTree({ graph, selectedId, onSelect }: { graph: CallGraph } & Omit<Props, 'traceId'>) {
  const t = useT()
  const [open, setOpen] = useState<ReadonlySet<string>>(() => hotPathKeys(graph.roots))
  const rows = useMemo(() => visibleCallRows(graph.roots, open), [graph.roots, open])
  const largestSelf = useMemo(() => Math.max(1, ...rows.map((r) => r.node.self_ns)), [rows])

  const toggle = (key: string) =>
    setOpen((previous) => {
      const next = new Set(previous)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })

  // No profiler rows and a service whose own entry spans hold a large part of
  // the trace: the instrumentation cannot see inside, and the fix is to turn
  // on something that can.
  const blind = !graph.inferred && graph.unexplained.some((u) => u.share >= UNEXPLAINED_HINT_SHARE)

  return (
    <div className="cg">
      <section className="cg-summary" aria-label={t('callgraph.where')}>
        <h3 className="cg-summary-title">{t('callgraph.where')}</h3>
        <ol className="cg-heavy">
          {graph.heaviest.map((h) => (
            <li key={h.span_id}>
              <button type="button" className="cg-link" onClick={() => onSelect(h.span_id)}>
                {h.name}
                {h.count > 1 && <span className="cg-count">×{h.count}</span>}
              </button>
              <span className="cell-sub">{h.service}</span>
              <span className="cg-num">
                {h.inferred && '≈'}
                {formatDurationNs(h.self_ns)}
                {/* Calls that overlapped: their sum is not how long they held
                    the trace up, and the share is of the latter. */}
                {h.wall_ns !== undefined && h.wall_ns < h.self_ns && (
                  <> · {t('callgraph.wall', { time: formatDurationNs(h.wall_ns) })}</>
                )}{' '}
                · {formatPercent(h.share)}
              </span>
            </li>
          ))}
        </ol>
        {graph.unexplained.length > 0 && (
          <p className="section-hint">
            {t('callgraph.unexplained')}{' '}
            {graph.unexplained
              .map((u) => `${u.service} ${formatDurationNs(u.self_ns)} (${formatPercent(u.share)})`)
              .join(' · ')}
          </p>
        )}
        {blind && (
          <p className="section-hint" role="note">
            {t('callgraph.blind')}
          </p>
        )}
        {graph.folded > 0 && <p className="section-hint">{t('callgraph.folded', { count: graph.folded })}</p>}
      </section>

      <div className="table-scroll">
        <table className="data-table cg-table">
          <thead>
            <tr>
              <th>{t('callgraph.col.call')}</th>
              <th className="align-right">{t('callgraph.col.total')}</th>
              <th className="align-right">{t('callgraph.col.self')}</th>
              <th className="align-right">{t('callgraph.col.share')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map(({ key, node, depth, hasChildren, open: isOpen }) => (
              <tr
                key={key}
                className={[
                  node.span_id && node.span_id === selectedId ? 'active' : '',
                  node.hot_path ? 'cg-hot' : '',
                  node.error ? 'cg-error' : '',
                ]
                  .filter(Boolean)
                  .join(' ')}
              >
                <td>
                  <span className="cg-name" style={{ paddingLeft: `${depth * 16}px` }}>
                    {hasChildren ? (
                      <button
                        type="button"
                        className="cg-toggle"
                        aria-expanded={isOpen}
                        aria-label={t(isOpen ? 'trace.collapse' : 'trace.expand', { operation: node.name })}
                        onClick={() => toggle(key)}
                      >
                        {isOpen ? '▾' : '▸'}
                      </button>
                    ) : (
                      <span className="cg-toggle" aria-hidden="true" />
                    )}
                    <NodeName node={node} onSelect={onSelect} />
                  </span>
                </td>
                <td className="align-right cg-num">{time(node, node.total_ns)}</td>
                <td className="align-right">
                  <span className="cell-magnitude">
                    <span className="magnitude-track" aria-hidden="true">
                      <span className="magnitude-fill" style={{ width: `${(node.self_ns / largestSelf) * 100}%` }} />
                    </span>
                    <span className="magnitude-value cg-num">{time(node, node.self_ns)}</span>
                  </span>
                </td>
                <td className="align-right cg-num">{formatPercent(node.share)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

function time(node: CallGraphNode, ns: number): string {
  return `${node.inferred ? '≈' : ''}${formatDurationNs(ns)}`
}

function NodeName({ node, onSelect }: { node: CallGraphNode; onSelect: (spanId: string) => void }) {
  const t = useT()
  if (node.other) return <span className="cell-sub">{t('callgraph.fold', { count: node.other })}</span>
  return (
    <>
      {node.span_id ? (
        <button type="button" className="cg-link" onClick={() => onSelect(node.span_id!)} title={node.code}>
          {node.name}
        </button>
      ) : (
        <span>{node.name}</span>
      )}
      {node.count > 1 && <span className="cg-count">×{node.count}</span>}
      {node.inferred && (
        <span className="cg-badge" title={t('callgraph.inferred.hint')}>
          {t('callgraph.inferred')}
        </span>
      )}
      {node.detached && <span className="cg-badge">{t('trace.detached')}</span>}
      <span className="cell-sub">{node.service}</span>
    </>
  )
}
