import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'

import type { Topology, TopologyEdge } from '../lib/api'
import { HEALTH_VAR } from '../lib/health'
import { formatCount, formatDurationNs, formatPercent } from '../lib/format'
import { identify } from '../map/technology'
import { TechBadge } from '../map/TechBadge'
import { useI18n, useT } from '../i18n/I18nProvider'
import type { ClusterGroup } from './cluster'
import { GLStage } from './GLStage'
import { NODE_H, NODE_W, edgeKey, layoutTopology } from './layout'
import type { PlacedEdge, PlacedNode } from './layout'
import { edgeHealth, edgeText, edgeWidth, nodeHealth, shortName } from './text'
import './flowmap.css'

/*
 * The flow map: services and what they call, left to right, as cards.
 *
 * Laid out once per shape (layout.ts), so every card stays where it was on a
 * refresh: every card says what it is, how much it is asked, how often it
 * fails and how long it takes — the classic APM flow map, readable at a
 * glance. Where WebGL is available it is painted on the GPU (GLStage) with
 * the requests themselves moving along the lines, which is what lets a
 * thousand-node estate stay smooth; elsewhere — no WebGL, a lost GPU, the
 * tests — the same layout is painted as SVG, so the map never draws nothing.
 *
 * Interaction is what an operator does with a map: point at a node to light
 * its neighbours, click to select it (the page's side panel follows) or to
 * open a group, drag to pan, wheel or the buttons to zoom, and "fit" to see
 * all of it.
 */

export interface NodeMark {
  severity: 'critical' | 'warning' | 'info' | null
  deployed: boolean
}

const MAX_SCALE = 2.5
const READABLE_SCALE = 0.68
/** How far out each painter may zoom. The WebGL map draws a card too small to
 *  read as a coloured shape with its name beside it (GLStage), so it can show
 *  a whole estate at once; the SVG map has no such level of detail and stops
 *  where its cards stop being readable. */
const MIN_SCALE = { gl: 0.06, svg: 0.25 } as const
const FIT_FLOOR = { gl: 0.1, svg: READABLE_SCALE } as const

function canUseWebGL(): boolean {
  return typeof window !== 'undefined' && 'WebGL2RenderingContext' in window
}

export function FlowMap({
  topology,
  selected,
  onSelect,
  marks,
  highlight,
  height = 560,
  groups,
  onOpenGroup,
  selectedEdge,
  onSelectEdge,
}: {
  topology: Pick<Topology, 'nodes' | 'edges'>
  selected: string | null
  onSelect: (name: string | null) => void
  marks?: Map<string, NodeMark>
  /** Names to hold up, the rest dimmed: a transaction's path. */
  highlight?: readonly string[] | null
  height?: number
  /** Closed groups on the map, by node name (cluster.ts). */
  groups?: Map<string, ClusterGroup>
  /** A click on a closed group opens it rather than selecting it. */
  onOpenGroup?: (id: string) => void
  /** The picked line, as edgeKey(client, server). */
  selectedEdge?: string | null
  /** Given, lines between two real nodes can be picked. */
  onSelectEdge?: (edge: TopologyEdge | null) => void
}) {
  const t = useT()
  const box = useRef<HTMLDivElement>(null)
  const [hover, setHover] = useState<string | null>(null)
  const [view, setView] = useState({ x: 0, y: 0, k: 1 })
  const drag = useRef<{ x: number; y: number; vx: number; vy: number; moved: boolean } | null>(null)
  const [painter, setPainter] = useState<'gl' | 'svg'>(() => (canUseWebGL() ? 'gl' : 'svg'))
  const [size, setSize] = useState({ width: 0, height })

  // Measured before the first paint, and again whenever the stage changes
  // size (the side panel opening, the wide toggle). An element with no
  // layout reads 0, as fit() assumes, so the same fallback applies.
  useLayoutEffect(() => {
    const el = box.current
    if (!el) return
    const measure = () => setSize({ width: el.clientWidth || 900, height: el.clientHeight || height })
    measure()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(measure)
    observer.observe(el)
    return () => observer.disconnect()
  }, [height])

  // The wheel handler is attached once; it reads the floor through a ref.
  const minScale = useRef<number>(MIN_SCALE[painter])
  minScale.current = MIN_SCALE[painter]

  // A line between two groups is a sum of many edges and has no series of its
  // own, so only a line between two real nodes can be picked.
  const pickEdge = onSelectEdge
    ? (edge: TopologyEdge) => {
        if (groups?.has(edge.client) || groups?.has(edge.server)) return false
        onSelectEdge(edge)
        return true
      }
    : undefined

  const activate = (name: string) => {
    if (groups?.has(name) && onOpenGroup) onOpenGroup(name)
    else onSelect(name)
  }

  // The layout depends on the shape only; a refresh with new numbers keeps
  // every card where it was.
  const shape = useMemo(
    () =>
      `${topology.nodes.map((n) => n.name).sort().join(',')}|${topology.edges
        .map((e) => `${e.client}>${e.server}`)
        .sort()
        .join(',')}`,
    [topology],
  )
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const skeleton = useMemo(() => layoutTopology(topology), [shape])
  // Fresh numbers onto the stable positions.
  const layout = useMemo(() => {
    const byName = new Map(topology.nodes.map((n) => [n.name, n]))
    const edgeKey = (c: string, s: string) => `${c}>${s}`
    const byEdge = new Map(topology.edges.map((e) => [edgeKey(e.client, e.server), e]))
    return {
      ...skeleton,
      nodes: skeleton.nodes.map((p) => ({ ...p, node: byName.get(p.node.name) ?? p.node })),
      edges: skeleton.edges.map((p) => ({ ...p, edge: byEdge.get(edgeKey(p.edge.client, p.edge.server)) ?? p.edge })),
    }
  }, [skeleton, topology])

  const fit = useCallback(() => {
    const el = box.current
    if (!el) return
    const width = el.clientWidth || 900
    const tall = el.clientHeight || height
    const fits = Math.min(1.15, (width - 32) / layout.width, (tall - 32) / layout.height)
    // Below about two-thirds the cards stop being readable, which defeats a
    // map whose point is that every card can be read. A graph too wide for
    // that is shown readable from its front doors, and the rest is a drag
    // away.
    const floor = FIT_FLOOR[painter]
    const k = Math.max(floor, fits)
    const x = fits >= floor ? (width - layout.width * k) / 2 : 16
    setView({ k, x, y: Math.max(16, (tall - layout.height * k) / 2) })
  }, [layout.width, layout.height, height, painter])

  useLayoutEffect(fit, [shape]) // eslint-disable-line react-hooks/exhaustive-deps

  // Wheel zoom is attached by hand: React's onWheel is passive, and a map
  // that scrolls the page while it zooms is a map nobody can use.
  useEffect(() => {
    const el = box.current
    if (!el) return
    const onWheel = (event: WheelEvent) => {
      event.preventDefault()
      const rect = el.getBoundingClientRect()
      const px = event.clientX - rect.left
      const py = event.clientY - rect.top
      setView((v) => {
        const k = Math.min(MAX_SCALE, Math.max(minScale.current, v.k * Math.exp(-event.deltaY * 0.0015)))
        return { k, x: px - ((px - v.x) * k) / v.k, y: py - ((py - v.y) * k) / v.k }
      })
    }
    el.addEventListener('wheel', onWheel, { passive: false })
    return () => el.removeEventListener('wheel', onWheel)
  }, [])

  const zoomBy = (factor: number) => {
    const el = box.current
    const cx = (el?.clientWidth ?? 800) / 2
    const cy = (el?.clientHeight ?? height) / 2
    setView((v) => {
      const k = Math.min(MAX_SCALE, Math.max(MIN_SCALE[painter], v.k * factor))
      return { k, x: cx - ((cx - v.x) * k) / v.k, y: cy - ((cy - v.y) * k) / v.k }
    })
  }

  // What is lit: the hovered (or else selected) node and its direct
  // neighbours, or the highlighted path.
  const focus = hover ?? selected
  const lit = useMemo(() => {
    if (highlight && highlight.length > 0) return new Set(highlight)
    // A picked line lights its two ends, unless the pointer is on a node.
    if (!hover && selectedEdge) {
      const [client, server] = selectedEdge.split('>')
      if (client && server) return new Set([client, server])
    }
    if (!focus) return null
    const near = new Set([focus])
    for (const e of topology.edges) {
      if (e.client === focus) near.add(e.server)
      if (e.server === focus) near.add(e.client)
    }
    return near
  }, [focus, hover, selectedEdge, highlight, topology.edges])

  const maxCalls = layout.edges.reduce((max, p) => Math.max(max, p.edge.calls), 1)
  // Labels on every line only for a small map: on a big one they pile up
  // between the columns, and the lit neighbourhood shows its own anyway.
  const showAllLabels = layout.edges.length <= 8

  return (
    <div className="flowmap" ref={box} style={{ height }}>
      {painter === 'gl' ? (
        <GLStage
          layout={layout}
          view={view}
          setView={setView}
          size={size}
          lit={lit}
          selected={selected}
          hover={hover}
          setHover={setHover}
          marks={marks}
          groups={groups}
          onActivate={activate}
          onPickEdge={pickEdge}
          selectedEdge={selectedEdge ?? null}
          onClear={() => {
            onSelect(null)
            onSelectEdge?.(null)
          }}
          onFail={() => setPainter('svg')}
        />
      ) : (
      <svg
        className="flowmap-svg"
        role="group"
        aria-label={t('map.aria')}
        onPointerDown={(event) => {
          if (event.button !== 0) return
          drag.current = { x: event.clientX, y: event.clientY, vx: view.x, vy: view.y, moved: false }
        }}
        onPointerMove={(event) => {
          const d = drag.current
          if (!d) return
          const dx = event.clientX - d.x
          const dy = event.clientY - d.y
          if (!d.moved && Math.hypot(dx, dy) < 4) return
          d.moved = true
          setView((v) => ({ ...v, x: d.vx + dx, y: d.vy + dy }))
        }}
        onPointerUp={(event) => {
          const d = drag.current
          drag.current = null
          // A click on the empty canvas clears the selection; a drag does not.
          if (d && !d.moved && event.target === event.currentTarget) onSelect(null)
        }}
        onPointerLeave={() => {
          drag.current = null
        }}
      >
        <defs>
          {(['ok', 'warn', 'error', 'critical', 'idle'] as const).map((h) => (
            <marker
              key={h}
              id={`flow-arrow-${h}`}
              viewBox="0 0 10 10"
              refX="9"
              refY="5"
              markerWidth="7"
              markerHeight="7"
              orient="auto-start-reverse"
            >
              <path d="M0,1 L9,5 L0,9 z" fill={h === 'ok' || h === 'idle' ? 'var(--fg-faint)' : HEALTH_VAR[h]} />
            </marker>
          ))}
        </defs>
        <g transform={`translate(${view.x},${view.y}) scale(${view.k})`}>
          {layout.edges.map((placed) => (
            <Edge
              key={`${placed.edge.client}>${placed.edge.server}`}
              placed={placed}
              picked={selectedEdge === edgeKey(placed.edge.client, placed.edge.server)}
              onPick={pickEdge}
              maxCalls={maxCalls}
              dim={lit !== null && !(lit.has(placed.edge.client) && lit.has(placed.edge.server))}
              label={showAllLabels || (lit !== null && lit.has(placed.edge.client) && lit.has(placed.edge.server))}
            />
          ))}
          {layout.nodes.map((placed) => (
            <Node
              key={placed.node.name}
              placed={placed}
              selected={placed.node.name === selected}
              dim={lit !== null && !lit.has(placed.node.name)}
              mark={marks?.get(placed.node.name)}
              group={groups?.get(placed.node.name)}
              // A pan that started on a card is a pan, not a click on it.
              onSelect={(name) => {
                if (!drag.current?.moved) activate(name)
              }}
              onHover={setHover}
            />
          ))}
        </g>
      </svg>
      )}

      <div className="flowmap-zoom">
        <button type="button" onClick={() => zoomBy(1.25)} aria-label={t('map.zoomIn')} title={t('map.zoomIn')}>
          +
        </button>
        <button type="button" onClick={() => zoomBy(0.8)} aria-label={t('map.zoomOut')} title={t('map.zoomOut')}>
          −
        </button>
        <button type="button" onClick={fit} aria-label={t('map.fit')} title={t('map.fit')}>
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <path d="M2 6V2h4M10 2h4v4M14 10v4h-4M6 14H2v-4" />
          </svg>
        </button>
      </div>

      <ul className="flowmap-legend" aria-label={t('map.legend')}>
        {(['ok', 'warn', 'error', 'idle'] as const).map((h) => (
          <li key={h}>
            <i style={{ background: HEALTH_VAR[h] }} />
            {t(`health.${h}`)}
          </li>
        ))}
      </ul>
    </div>
  )
}

function Edge({
  placed,
  maxCalls,
  dim,
  label,
  picked,
  onPick,
}: {
  placed: PlacedEdge
  maxCalls: number
  dim: boolean
  label: boolean
  picked: boolean
  onPick?: (edge: TopologyEdge) => boolean
}) {
  const { edge } = placed
  const health = edgeHealth(edge)
  const width = edgeWidth(edge, maxCalls)
  const stroke = health === 'ok' || health === 'idle' ? 'var(--flow-edge)' : HEALTH_VAR[health]
  const text = edgeText(edge)
  const textWidth = text.length * 6.1 + 14

  return (
    <g className={['flow-edge', dim ? 'is-dim' : '', picked ? 'is-picked' : '', onPick ? 'is-pickable' : ''].filter(Boolean).join(' ')}>
      <path d={placed.path} fill="none" stroke={stroke} strokeWidth={picked ? width + 2 : width} markerEnd={`url(#flow-arrow-${health})`} />
      {onPick && (
        // A wide invisible stroke to aim at: a two-pixel line is not a target.
        <path
          className="flow-edge-hit"
          d={placed.path}
          fill="none"
          stroke="transparent"
          strokeWidth={14}
          onPointerUp={(event) => {
            event.stopPropagation()
            onPick(edge)
          }}
        />
      )}
      {label && edge.calls > 0 && (
        <g transform={`translate(${placed.mid.x - textWidth / 2},${placed.mid.y - 9})`} className="flow-edge-label">
          <rect width={textWidth} height={18} rx={9} />
          <text x={textWidth / 2} y={12.5} textAnchor="middle" className={health === 'error' || health === 'critical' ? 'is-bad' : undefined}>
            {text}
          </text>
        </g>
      )}
      <title>{`${edge.client} → ${edge.server}\n${text}`}</title>
    </g>
  )
}

function Node({
  placed,
  selected,
  dim,
  mark,
  group,
  onSelect,
  onHover,
}: {
  placed: PlacedNode
  selected: boolean
  dim: boolean
  mark?: NodeMark
  group?: ClusterGroup
  onSelect: (name: string) => void
  onHover: (name: string | null) => void
}) {
  const { t, tn } = useI18n()
  const { node, x, y } = placed
  const health = nodeHealth(node)
  const tech = identify(node)
  const backend = node.kind !== 'service'
  const name = group ? `${shortName(group.label, 14)} · ${tn('map.group.count', group.members.length)}` : shortName(node.name)
  const perMin = node.calls_per_sec * 60
  const classes = ['flow-node', selected ? 'is-selected' : '', dim ? 'is-dim' : '', backend ? 'is-backend' : '', group ? 'is-group' : '']
    .filter(Boolean)
    .join(' ')

  return (
    <g
      className={classes}
      transform={`translate(${x},${y})`}
      tabIndex={0}
      role="button"
      aria-pressed={selected}
      aria-label={
        group
          ? `${t('map.group.aria', { name: group.label, count: group.members.length })}: ${t(`health.${health}`)}`
          : `${node.name}: ${t(`health.${health}`)}`
      }
      onPointerEnter={() => onHover(node.name)}
      onPointerLeave={() => onHover(null)}
      onPointerUp={(event) => {
        event.stopPropagation()
        onSelect(node.name)
      }}
      onKeyDown={(event) => {
        if (event.key === 'Enter' || event.key === ' ') {
          event.preventDefault()
          onSelect(node.name)
        }
      }}
      style={{ ['--health' as string]: HEALTH_VAR[health] }}
    >
      {group && (
        // A closed group is a pile of the cards in it.
        <>
          <rect className="flow-node-stack" x={8} y={8} width={NODE_W} height={NODE_H} rx={backend ? 18 : 12} />
          <rect className="flow-node-stack" x={4} y={4} width={NODE_W} height={NODE_H} rx={backend ? 18 : 12} />
        </>
      )}
      <rect className="flow-node-card" width={NODE_W} height={NODE_H} rx={backend ? 18 : 12} />
      <rect className="flow-node-stripe" x={0} y={10} width={3} height={NODE_H - 20} rx={1.5} />
      <g transform="translate(14,16)">
        <circle className="flow-node-icon-ring" cx={16} cy={16} r={16} />
        <g transform="translate(5,5)">
          <TechBadge tech={tech} size={22} />
        </g>
      </g>
      <text className="flow-node-name" x={56} y={27}>
        {name}
      </text>
      <text className="flow-node-stats" x={56} y={46}>
        {node.calls > 0 ? (
          <>
            <tspan>{formatCount(perMin)}/min</tspan>
            <tspan className={node.error_rate > 0 ? 'is-bad' : undefined}>{` · ${formatPercent(node.error_rate)}`}</tspan>
            <tspan>{` · ${formatDurationNs(node.latency.p95_ns)}`}</tspan>
          </>
        ) : (
          t('map.node.quiet')
        )}
      </text>
      {mark?.severity && (
        <g transform={`translate(${NODE_W - 14},-6)`} className={`flow-node-alert flow-node-alert-${mark.severity}`}>
          <circle r={9} cx={0} cy={6} />
          <text x={0} y={10} textAnchor="middle">
            !
          </text>
          <title>{t('map.node.alerting')}</title>
        </g>
      )}
      {mark?.deployed && (
        <g transform={`translate(${NODE_W - (mark.severity ? 36 : 14)},-6)`} className="flow-node-deploy">
          <circle r={9} cx={0} cy={6} />
          <path d="M-3.5,8 L0,2 L3.5,8 z" />
          <title>{t('map.node.deployed')}</title>
        </g>
      )}
      <title>{node.name}</title>
    </g>
  )
}
