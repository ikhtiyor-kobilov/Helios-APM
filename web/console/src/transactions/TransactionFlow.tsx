import { useMemo, useState } from 'react'
import { Link, useLocation } from 'react-router'

import type { TransactionEdge, TransactionHotspot } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { formatCount, formatDurationNs, formatPercent, formatRate, formatDecimal } from '../lib/format'
import { HEALTH_VAR, healthOf } from '../lib/health'
import { TechBadge } from '../map/TechBadge'
import { identify, technologyOf } from '../map/technology'
import { CIRCLE_Y, NODE_W, layoutFlow, linkMidpoint, linkPath, radiusOf } from './flowLayout'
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
            const path = linkPath(link, layout.height)
            return (
              <g key={link.id} className={lit(link) ? 'tx-flow-link' : 'tx-flow-link is-dim'}>
                <path
                  d={path}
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
                {/* The requests along it: dots flowing from caller to callee,
                    faster on a quick hop, red where calls fail. CSS stops them
                    for a reader who asked for less motion. */}
                <path
                  d={path}
                  fill="none"
                  className={health === 'ok' || health === 'idle' ? 'tx-flow-pulse' : 'tx-flow-pulse is-bad'}
                  style={{ animationDuration: `${pulseSeconds(link.edge.avg_ns)}s` }}
                />
                <text x={mid.x} y={mid.y - 7} className="tx-flow-edge-label" textAnchor="middle">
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
                  <Disc node={node} health={health} external={!node.backend && external?.has(node.name) === true} />
                  <text x={NODE_W / 2} y={CIRCLE_Y + radiusOf(node) + 17} className="tx-flow-name" textAnchor="middle">
                    {truncate(node.name, 22)}
                    <title>{node.name}</title>
                  </text>
                  <text x={NODE_W / 2} y={CIRCLE_Y + radiusOf(node) + 32} className="tx-flow-sub" textAnchor="middle">
                    {external?.has(node.name) && !node.backend ? t('apps.flow.external') : subline(node, t)}
                  </text>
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

/** A node as a classic APM draws it: a disc with a ring in the node's health
 *  colour. A tier carries its share of the transaction's time inside, large;
 *  a backend carries what it is, and its share as a badge on the ring. The
 *  entry point has a second, accent ring; another application's tier a
 *  dashed one. */
function Disc({ node, health, external }: { node: FlowNode; health: ReturnType<typeof healthOf>; external: boolean }) {
  const r = radiusOf(node)
  const cx = NODE_W / 2
  const share = node.share >= 0.005 ? formatPercent(node.share) : null
  const ring = health === 'idle' ? 'var(--line-strong)' : HEALTH_VAR[health]
  return (
    <>
      {node.entry && <circle cx={cx} cy={CIRCLE_Y} r={r + 7} className="tx-flow-entry-ring" />}
      <circle
        cx={cx}
        cy={CIRCLE_Y}
        r={r}
        className={external ? 'tx-flow-disc is-external' : 'tx-flow-disc'}
        style={{ stroke: ring, strokeWidth: node.backend ? 3 : 5 }}
      />
      {node.backend ? (
        <g transform={`translate(${cx - 10} ${CIRCLE_Y - 10})`}>
          <TechBadge tech={technologyOf(node.name) ?? identify({ kind: 'infrastructure' })} size={20} />
        </g>
      ) : share ? (
        <text x={cx} y={CIRCLE_Y + 4.5} className="tx-flow-share" textAnchor="middle">
          {share}
        </text>
      ) : (
        <g transform={`translate(${cx - 9} ${CIRCLE_Y - 9})`} className="tx-flow-glyph">
          <TechBadge tech={identify({ kind: 'service' })} size={18} />
        </g>
      )}
      {node.backend && share && (
        <g transform={`translate(${cx + r * 0.8} ${CIRCLE_Y - r * 0.8})`}>
          <rect x={-17} y={-8} width={34} height={16} rx={8} className="tx-flow-badge" />
          <text y={3.5} className="tx-flow-badge-text" textAnchor="middle">
            {share}
          </text>
        </g>
      )}
    </>
  )
}

/** Seconds for one dot to cross a hop: quicker for a fast call, never so
 *  quick it flickers nor so slow it looks stuck. */
function pulseSeconds(avgNs: number): number {
  const ms = avgNs / 1e6
  return Math.round(Math.min(3.2, Math.max(0.9, 0.9 + Math.log10(1 + ms) * 0.8)) * 10) / 10
}

function subline(node: FlowNode, t: (key: string, params?: Record<string, string | number>) => string): string {
  // The circle already says tier or backend, as on a classic APM: under it only
  // what a reader compares, the time and the failures.
  if (node.entry) return t('txs.flow.entry')
  const parts: string[] = []
  if (node.calls > 0) parts.push(formatDurationNs(node.avgNs))
  if (node.errors > 0) parts.push(t('txs.flow.failed', { count: formatCount(node.errors) }))
  return parts.join(' · ')
}

function truncate(text: string, max: number): string {
  return text.length > max ? `${text.slice(0, max - 1)}…` : text
}
