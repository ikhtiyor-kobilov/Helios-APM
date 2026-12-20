import type { TierNodes, TopologyEdge, TopologyNode } from '../lib/api'
import { formatCount, formatDurationNs, formatPercent, formatPerMinute } from '../lib/format'
import { HEALTH_VAR } from '../lib/health'
import type { Health } from '../lib/health'
import { identify } from '../map/technology'
import { TechBadge } from '../map/TechBadge'
import { useI18n } from '../i18n/I18nProvider'
import type { ClusterGroup } from './cluster'
import { CENTER_Y, NODE_W, radiusOf } from './layout'
import type { PlacedNode } from './layout'
import { edgeFigures, middleName, nodeHealth } from './text'
import { useMapLens } from './lens'

/*
 * The words on the flow map, drawn as DOM over whichever painter is drawing
 * the shapes: crisp at every zoom, reachable by keyboard and read by a screen
 * reader, which no texture is.
 *
 * The anatomy is a classic APM's: the tier's icon inside its circle, its name
 * under it, and under that how many nodes it runs (or, for a backend, what it
 * is). On a line, calls a minute over the response time, and the error share
 * in red when there is one.
 */

export interface NodeMark {
  severity: 'critical' | 'warning' | 'info' | null
  deployed: boolean
}

/** Which figures the lines carry; the map's "show" menu sets them. */
export interface EdgeLabels {
  calls: boolean
  time: boolean
  errors: boolean
}

export interface View {
  x: number
  y: number
  k: number
}

/** A node's place in the selection's blast radius: hops from it, and which
 *  selection that was. */
export interface Wave {
  hop: number
  from: string
}

export function NodeLabel({
  placed,
  view,
  compact,
  maxChars = 18,
  group,
  tier,
  mark,
  dim,
  selected,
  wave,
  onActivate,
  label,
}: {
  placed: PlacedNode
  view: View
  compact: boolean
  /** A compact label's longest name: as many characters as its column holds. */
  maxChars?: number
  group?: ClusterGroup
  tier?: TierNodes
  mark?: NodeMark
  dim: boolean
  selected: boolean
  /** Hops from the selected node: a ring ripples out from it, one hop at a
   *  time, so the eye follows how far a failure travels. */
  wave?: Wave
  onActivate: (name: string) => void
  /** Printed instead of the node's name: an application map's label for its
   *  boundary or its databases (appDecor). */
  label?: string
}) {
  const { t, tn } = useI18n()
  const lens = useMapLens()
  const { node } = placed
  const health = lens.node(node)
  // appDecor's "name · owner" on two lines: cut as one string, the middle
  // fell out of it ("storefron…iriktirilmagan") and took both halves' sense.
  const detail = !group && label?.startsWith(`${node.name} · `) ? label.slice(node.name.length + 3) : ''
  const name = group ? group.label : detail ? node.name : (label ?? node.name)
  const r = radiusOf(node)
  // A classic APM writes how many nodes a tier runs inside its circle, and
  // moves what the tier is to a badge on the ring.
  const count = node.kind === 'service' && !group && tier && tier.total > 0 ? tier.total : null
  const sub = subline(node, group, tier, t, tn)
  const cx = view.x + (placed.x + NODE_W / 2) * view.k
  const cy = view.y + (placed.y + CENTER_Y) * view.k
  const classes = ['flow-label', compact ? 'is-compact' : '', dim ? 'is-dim' : '', group ? 'is-group' : '', selected ? 'is-selected' : '']
    .filter(Boolean)
    .join(' ')

  return (
    <button
      type="button"
      className={classes}
      // Anchored at the circle's centre. Scaled with the map while it can be
      // read; below that a name alone, at a size that can be.
      style={
        compact
          ? { transform: `translate(${cx}px, ${cy + (r + 6) * view.k}px) translateX(-50%)` }
          : { transform: `translate(${cx}px, ${cy}px) scale(${view.k})`, ['--r' as string]: `${r}px` }
      }
      aria-label={
        group
          ? `${t('map.group.aria', { name: group.label, count: group.members.length })}: ${t(`health.${health}`)}`
          : `${node.name}: ${t(`health.${health}`)}`
      }
      // The canvas below does the pointing; the button is here for the
      // keyboard and the screen reader.
      tabIndex={0}
      onClick={() => onActivate(node.name)}
    >
      {compact ? (
        <span className="flow-label-name">{middleName(name, maxChars)}</span>
      ) : (
        <>
          {wave !== undefined && (
            <span
              // Keyed by the selection, so picking another node replays it.
              key={wave.from}
              className="flow-label-wave"
              aria-hidden="true"
              style={{ width: r * 2, height: r * 2, ['--hop' as string]: wave.hop }}
            />
          )}
          <span className="flow-label-icon" style={{ width: r * 2, height: r * 2 }}>
            {count !== null ? (
              <span className="flow-label-count num">
                {count}
                <small>{tn('map.tier.unit', count)}</small>
              </span>
            ) : (
              <TierIcon node={node} size={Math.round(r * 0.95)} />
            )}
          </span>
          {count !== null && <TierBadge node={node} r={r} />}
          {/* The circle scales with the map; its name stops shrinking at
              about eleven pixels, because a fitted map of a dozen tiers is
              drawn at two-thirds size and its names went with it to eight. */}
          <span
            className="flow-label-text"
            style={{ top: r + 8, transform: `translateX(-50%) scale(${Math.max(1, 0.9 / view.k)})` }}
          >
            <span className="flow-label-name">{middleName(name, 24)}</span>
            {detail && <span className="flow-label-sub">{middleName(detail, 28)}</span>}
            {sub && <span className="flow-label-sub">{sub}</span>}
          </span>
          {mark?.severity && (
            <span
              className={`flow-label-badge flow-alert-${mark.severity}`}
              style={{ left: r * 0.62, top: -r * 1.02 }}
              title={t('map.node.alerting')}
            >
              !
            </span>
          )}
          {mark?.deployed && (
            <span
              className="flow-label-badge flow-deploy"
              style={{ left: -r * 0.62 - 16, top: -r * 1.02 }}
              title={t('map.node.deployed')}
            >
              ▲
            </span>
          )}
        </>
      )}
    </button>
  )
}

/** What a tier is, as a classic APM shows it on the ring's lower left: a
 *  round badge in the technology's colour with its short name. Nothing when
 *  the instrumentation did not say what the tier is. */
function TierBadge({ node, r }: { node: TopologyNode; r: number }) {
  const tech = identify(node)
  if (tech.id === 'service') return null
  // Wide enough for two letters at 10px; at 0.66 of the ring they were 8px.
  const size = Math.round(r * 0.8)
  return (
    <span
      className="flow-label-tech"
      style={{ left: -r * 0.76, top: r * 0.76, width: size, height: size, background: tech.accent }}
      title={tech.label}
    >
      {tech.mono}
    </span>
  )
}

/** The tier's icon: its technology when the instrumentation said what it is,
 *  and otherwise a classic APM's generic tier — a stack of servers — rather
 *  than an empty card that reads as "missing". */
function TierIcon({ node, size }: { node: TopologyNode; size: number }) {
  const tech = identify(node)
  if (tech.id !== 'service') return <TechBadge tech={tech} size={size} />
  return (
    <svg className="tier-glyph" width={size} height={size} viewBox="0 0 24 24" aria-hidden="true">
      <rect x="4" y="3.5" width="16" height="5" rx="1.6" />
      <rect x="4" y="9.5" width="16" height="5" rx="1.6" />
      <rect x="4" y="15.5" width="16" height="5" rx="1.6" />
      <circle cx="7.2" cy="6" r="0.9" />
      <circle cx="7.2" cy="12" r="0.9" />
      <circle cx="7.2" cy="18" r="0.9" />
    </svg>
  )
}

function subline(
  node: TopologyNode,
  group: ClusterGroup | undefined,
  tier: TierNodes | undefined,
  t: (key: string, params?: Record<string, string | number>) => string,
  tn: (key: string, count: number, params?: Record<string, string | number>) => string,
): string | null {
  if (group) return tn('map.group.count', group.members.length)
  if (node.kind !== 'service') return identify(node).label
  // The count is in the circle: the name alone under it, as on a classic APM.
  if (tier && tier.total > 0) return null
  if (node.calls === 0) return t('map.node.quiet')
  return identify(node).label
}

/** How big a line's label will be, in screen pixels, before it is drawn: for
 *  placement.ts to keep labels off each other. An estimate from the length of
 *  the text — tabular figures are all one width, which is what makes it close.
 *
 *  One line, not three. A label as tall as three lines was as big as the
 *  circles it sat between, and on a map of a dozen tiers the labels were
 *  stacked on each other wherever two lines met. */
export function edgeLabelSize(edge: TopologyEdge, show: EdgeLabels, unit: string): { w: number; h: number } {
  const text = edgeSegments(edge, show, unit).join(' · ')
  return { w: text.length * 6 + 18, h: 20 }
}

function edgeSegments(edge: TopologyEdge, show: EdgeLabels, unit: string): string[] {
  const figures = edgeFigures(edge)
  const out: string[] = []
  if (show.calls) out.push(`${figures.calls}${unit}`)
  if (show.time) out.push(figures.time)
  if (show.errors && figures.errors) out.push(figures.errors)
  return out
}

export function EdgeLabel({
  edge,
  show,
  dim,
  x,
  y,
}: {
  edge: TopologyEdge
  show: EdgeLabels
  dim: boolean
  x: number
  y: number
}) {
  const { t } = useI18n()
  const lens = useMapLens()
  const figures = edgeFigures(edge)
  const health = lens.edge(edge)
  const bad = health === 'error' || health === 'critical'
  return (
    <span
      className={['flow-edge-label', bad ? 'is-bad' : '', dim ? 'is-dim' : ''].filter(Boolean).join(' ')}
      style={{ transform: `translate(${x}px, ${y}px) translate(-50%, -50%)` }}
    >
      {show.calls && (
        <span className="flow-edge-calls">
          {figures.calls}
          <small>{t('map.unit.perMin')}</small>
        </span>
      )}
      {show.time && <span className="flow-edge-time">{figures.time}</span>}
      {show.errors && figures.errors && <span className="flow-edge-errors">{figures.errors}</span>}
    </span>
  )
}

/** The card a hovered tier shows beside it: a classic APM's tier popup. */
export function HoverCard({
  node,
  tier,
  x,
  y,
  label,
}: {
  node: TopologyNode
  tier?: TierNodes
  x: number
  y: number
  label?: string
}) {
  const { t } = useI18n()
  const health = nodeHealth(node)
  const tech = identify(node)
  const perMin = node.calls_per_sec * 60
  const errorsPerMin = perMin * node.error_rate
  return (
    <div
      className="flow-hover"
      style={{ transform: `translate(${x}px, ${y}px)` }}
      role="tooltip"
    >
      <header>
        <TechBadge tech={tech} size={18} />
        <strong>{label ?? node.name}</strong>
        <span className="flow-hover-health" style={{ color: HEALTH_VAR[health] }}>
          {t(`health.${health}`)}
        </span>
      </header>
      <dl>
        <div>
          <dt>{t('map.hover.calls')}</dt>
          <dd className="num">{formatPerMinute(perMin)}</dd>
        </div>
        <div>
          <dt>{t('map.hover.time')}</dt>
          <dd className="num">
            {formatDurationNs(node.latency.p50_ns)}
            <small> · p95 {formatDurationNs(node.latency.p95_ns)}</small>
          </dd>
        </div>
        <div>
          <dt>{t('map.hover.errors')}</dt>
          <dd className={node.error_rate > 0 ? 'num is-bad' : 'num'}>
            {formatCount(errorsPerMin)}
            <small> · {formatPercent(node.error_rate)}</small>
          </dd>
        </div>
      </dl>
      {node.kind === 'service' && tier && tier.total > 0 && (
        <div className="flow-hover-nodes">
          <span>{t('map.hover.nodes')}</span>
          <RingBar tier={tier} />
        </div>
      )}
    </div>
  )
}

const RING_ORDER: [keyof TierNodes, Health][] = [
  ['ok', 'ok'],
  ['warn', 'warn'],
  ['error', 'error'],
  ['critical', 'critical'],
  ['idle', 'idle'],
]

/** A tier's nodes as one bar, in the ring's order, with the counts. */
function RingBar({ tier }: { tier: TierNodes }) {
  const { t } = useI18n()
  return (
    <span className="ring-bar">
      <span className="ring-bar-track">
        {RING_ORDER.map(([key, health]) =>
          tier[key] > 0 ? (
            <i key={key} style={{ flexGrow: tier[key], background: HEALTH_VAR[health] }} title={`${t(`health.${health}`)}: ${tier[key]}`} />
          ) : null,
        )}
      </span>
      <span className="ring-bar-counts num">
        {RING_ORDER.filter(([key]) => tier[key] > 0).map(([key, health]) => (
          <span key={key} style={{ color: HEALTH_VAR[health] }}>
            {tier[key]}
          </span>
        ))}
      </span>
    </span>
  )
}
