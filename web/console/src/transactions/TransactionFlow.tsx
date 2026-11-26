import { useMemo, useState } from 'react'
import { Link, useLocation } from 'react-router'

import type { TransactionEdge, TransactionHotspot } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { formatCount, formatDurationNs, formatPercent, formatRate, formatDecimal } from '../lib/format'
import { HEALTH_VAR, healthOf } from '../lib/health'
import { NODE_H, NODE_W, layoutFlow, linkMidpoint, linkPath } from './flowLayout'
import { backendHref } from './status'
import type { FlowLink, FlowNode } from './flowLayout'
import './transactions.css'

/*
 * One transaction's own map.
 *
 * The service map draws the whole estate; this draws only what one checkout
 * touches, in the order it touches it, with the number that matters on every
 * hop: how many times per checkout, and how long each time. "Forty calls to
 * postgres per checkout at 3ms" is a loop somebody wrote, and on the estate
 * map it is one thick line among fifty.
 *
 * Each box carries its share of the transaction's own time — exclusive time,
 * from the same sample — so the slow box is the one with the big number in it
 * rather than the one a reader has to work out.
 */

interface Props {
  entry: string
  /** The transaction's own failure rate, for the entry box: nothing calls it
   *  from inside the estate, so it has no inbound edge to read one from. */
  entryErrorRate: number
  edges: TransactionEdge[]
  hotspots?: TransactionHotspot[]
  /** What a hop's number means. A transaction's map counts calls per
   *  transaction; an application's map has no single transaction to divide
   *  by, so its edges carry calls per second in `per_transaction` and are
   *  labelled as a rate. */
  mode?: 'transaction' | 'application'
  /** Services drawn as neighbours rather than members: another application's
   *  tiers, which this one calls or is called by. */
  external?: ReadonlySet<string>
}

const NO_HOTSPOTS: TransactionHotspot[] = []

export function TransactionFlow({
  entry,
  entryErrorRate,
  edges,
  hotspots = NO_HOTSPOTS,
  mode = 'transaction',
  external,
}: Props) {
  const t = useT()
  const { search } = useLocation()
  const [focus, setFocus] = useState<string | null>(null)

  const layout = useMemo(() => layoutFlow(entry, edges, hotspots), [entry, edges, hotspots])

  // A focused box keeps its own links lit and dims the rest: on a map of
  // thirty hops, the question is always about one box's neighbours.
  const lit = (link: FlowLink) => !focus || link.from.id === focus || link.to.id === focus

  const nodeHealth = (node: FlowNode) =>
    node.entry
      ? healthOf({ calls: 1, error_rate: entryErrorRate })
      : healthOf({ calls: node.calls, error_rate: node.calls > 0 ? node.errors / node.calls : 0 })

  const href = (node: FlowNode) =>
    node.backend ? backendHref(node.name, search) : { pathname: `/services/${encodeURIComponent(node.name)}`, search }

  return (
    <div className="tx-flow">
      <div className="tx-flow-scroll">
        <svg
          className="tx-flow-svg"
          viewBox={`0 0 ${layout.width} ${layout.height}`}
          width={layout.width}
          height={layout.height}
          role="img"
          aria-label={t('txs.flow.label', { count: layout.nodes.length })}
        >
          <defs>
            {/* Sized in the drawing's own units rather than the stroke's: a thick
                edge is a busy one, and its arrow should not grow with it. */}
            <marker
              id="tx-flow-arrow"
              viewBox="0 0 8 8"
              refX="7"
              refY="4"
              markerWidth="9"
              markerHeight="9"
              markerUnits="userSpaceOnUse"
              orient="auto"
            >
              <path d="M0 0 L8 4 L0 8 z" className="tx-flow-arrowhead" />
            </marker>
          </defs>

          {layout.links.map((link) => {
            const ratio = link.edge.calls > 0 ? link.edge.errors / link.edge.calls : 0
            const health = healthOf({ calls: link.edge.calls, error_rate: ratio })
            // Width by calls per transaction on a log scale: one call and
            // forty must both be visible, and a linear scale hides the one.
            const width = 1.2 + Math.min(Math.log2(1 + link.edge.per_transaction) * 1.4, 7)
            const mid = linkMidpoint(link, layout.height)
            return (
              <g key={link.id} className={lit(link) ? 'tx-flow-link' : 'tx-flow-link is-dim'}>
                <path
                  d={linkPath(link, layout.height)}
                  fill="none"
                  stroke={health === 'ok' ? 'var(--line-strong)' : HEALTH_VAR[health]}
                  strokeWidth={width}
                  markerEnd="url(#tx-flow-arrow)"
                >
                  <title>
                    {t(mode === 'application' ? 'apps.flow.edge' : 'txs.flow.edge', {
                      from: link.edge.from,
                      to: link.edge.to,
                      calls: formatCount(link.edge.calls),
                      per: mode === 'application' ? formatRate(link.edge.per_transaction) : formatDecimal(link.edge.per_transaction, 1),
                      avg: formatDurationNs(link.edge.avg_ns),
                      errors: formatCount(link.edge.errors),
                    })}
                  </title>
                </path>
                <text x={mid.x} y={mid.y - 6} className="tx-flow-edge-label" textAnchor="middle">
                  {mode === 'application'
                    ? `${formatRate(link.edge.per_transaction)} · ${formatDurationNs(link.edge.avg_ns)}`
                    : `${formatDecimal(link.edge.per_transaction, link.edge.per_transaction < 10 ? 1 : 0)}× · ${formatDurationNs(link.edge.avg_ns)}`}
                </text>
              </g>
            )
          })}

          {layout.nodes.map((node) => {
            const health = nodeHealth(node)
            const dim = focus !== null && focus !== node.id &&
              !layout.links.some((link) => lit(link) && (link.from.id === node.id || link.to.id === node.id))
            return (
              <Link
                key={node.id}
                to={href(node)}
                className={dim ? 'tx-flow-node is-dim' : 'tx-flow-node'}
                onMouseEnter={() => setFocus(node.id)}
                onMouseLeave={() => setFocus(null)}
                onFocus={() => setFocus(node.id)}
                onBlur={() => setFocus(null)}
                aria-label={t(node.backend ? 'txs.flow.node.backend' : 'txs.flow.node.service', { name: node.name })}
              >
                <g transform={`translate(${node.x} ${node.y})`}>
                  <rect
                    width={NODE_W}
                    height={NODE_H}
                    rx={node.backend ? 14 : 8}
                    className={
                      node.entry ? 'tx-flow-box is-entry' : external?.has(node.name) && !node.backend ? 'tx-flow-box is-external' : 'tx-flow-box'
                    }
                    style={{ stroke: health === 'ok' || health === 'idle' ? undefined : HEALTH_VAR[health] }}
                  />
                  <circle cx={14} cy={18} r={4} fill={HEALTH_VAR[health]} />
                  <text x={26} y={22} className="tx-flow-name">
                    {truncate(node.name, 20)}
                    <title>{node.name}</title>
                  </text>
                  <text x={14} y={41} className="tx-flow-sub">
                    {external?.has(node.name) && !node.backend ? t('apps.flow.external') : subline(node, t)}
                  </text>
                  {node.share >= 0.005 && (
                    <text x={NODE_W - 10} y={22} className="tx-flow-share" textAnchor="end">
                      {formatPercent(node.share)}
                    </text>
                  )}
                </g>
              </Link>
            )
          })}
        </svg>
      </div>

      {/* The same facts as a table, for a reader who cannot see the picture
          and for one who wants to sort it. Hidden by a box around it, as the
          chart's table is (TimeSeriesChart). */}
      <div className="sr-only">
        <table>
          <caption>{t('txs.flow.title')}</caption>
          <thead>
            <tr>
              <th scope="col">{t('txs.flow.from')}</th>
              <th scope="col">{t('txs.flow.to')}</th>
              <th scope="col">{t('txs.flow.perTx')}</th>
              <th scope="col">{t('txs.flow.avg')}</th>
              <th scope="col">{t('txs.flow.errors')}</th>
            </tr>
          </thead>
          <tbody>
            {edges.map((edge) => (
              <tr key={`${edge.from}>${edge.to}>${edge.backend ? 'b' : 's'}`}>
                <td>{edge.from}</td>
                <td>{edge.to}</td>
                <td>{formatDecimal(edge.per_transaction, 1)}</td>
                <td>{formatDurationNs(edge.avg_ns)}</td>
                <td>{formatCount(edge.errors)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </div>
  )
}

function subline(node: FlowNode, t: (key: string, params?: Record<string, string | number>) => string): string {
  if (node.entry) return t('txs.flow.entry')
  const parts = [node.backend ? t('txs.flow.backend') : t('txs.flow.tier')]
  if (node.calls > 0) parts.push(formatDurationNs(node.avgNs))
  if (node.errors > 0) parts.push(t('txs.flow.failed', { count: formatCount(node.errors) }))
  return parts.join(' · ')
}

function truncate(text: string, max: number): string {
  return text.length > max ? `${text.slice(0, max - 1)}…` : text
}
