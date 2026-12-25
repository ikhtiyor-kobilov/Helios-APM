import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'

import type { TierNodes, Topology, TopologyEdge } from '../lib/api'
import { HEALTH_VAR } from '../lib/health'
import { useI18n, useT } from '../i18n/I18nProvider'
import { useTheme } from '../shell/ThemeProvider'
import type { ClusterGroup } from './cluster'
import { GLStage } from './GLStage'
import { EdgeLabel, HoverCard, NodeLabel, edgeLabelSize } from './labels'
import { placeEdgeLabels } from './placement'
import type { EdgeLabels, NodeMark, View, Wave } from './labels'
import { CENTER_Y, NODE_W, centerOf, edgeKey, freeSpot, layoutTopology, nodeAt, radiusOf, relink, withPlaces } from './layout'
import type { FlowLayout, PlacedEdge, PlacedNode } from './layout'
import { useGlide, usePlaces, useReducedMotion } from './places'
import { edgeWidth, isAsync, ringOf } from './text'
import { useMapLens } from './lens'
import { blastRadius } from './reach'
import './flowmap.css'

export type { EdgeLabels, NodeMark } from './labels'

/** A press on the map: on a tier it moves the tier, on the field it pans. */
export interface Grab {
  x: number
  y: number
  vx: number
  vy: number
  moved: boolean
  /** The tier being moved, and where on its slot it was taken. */
  node?: string
  ox?: number
  oy?: number
}
/** A tier's nodes by state: the ring drawn around it. */
export type TierRing = TierNodes

/*
 * The flow map: a classic APM's application flow map, drawn for an estate of any
 * size.
 *
 * Tiers are circles ringed by the health of their nodes, backends are smaller
 * discs drawn as what they are (a database, a queue, a cache), and every line
 * says how many calls a minute it carries and how long they take. Laid out
 * once per shape (layout.ts), left to right in the direction requests travel,
 * so every tier stays where it was on a refresh and the eye learns the map.
 *
 * Where WebGL is available it is painted on the GPU (GLStage) with the
 * requests themselves moving along the lines, which is what lets a
 * thousand-node estate stay smooth; elsewhere — no WebGL, a lost GPU, the
 * tests — the same layout is painted as SVG, so the map never draws nothing.
 * The words on it are DOM in both cases (labels.tsx), so the two can never
 * disagree about a number.
 *
 * Interaction is what an operator does with a map: point at a tier for its
 * popup and to light its neighbours, click to select it (the page's side
 * panel follows) or to open a group, drag a tier to move it (it stays there,
 * as on a classic APM, until "auto-arrange"), drag the field to pan, wheel or
 * the buttons to zoom, "fit" to see all of it, and full screen for the wall.
 */

const MAX_SCALE = 2.5
const READABLE_SCALE = 0.62
/** How far out each painter may zoom. The WebGL map draws a tier too small to
 *  read as a coloured disc with its name beside it, so it can show a whole
 *  estate at once; the SVG map stops where its labels stop being readable. */
const MIN_SCALE = { gl: 0.06, svg: 0.25 } as const
const FIT_FLOOR = { gl: 0.1, svg: READABLE_SCALE } as const

const LABELS_KEY = 'sirius.map.labels'
/** The hover card's width, as flowmap.css sets it. */
const HOVER_W = 244

function canUseWebGL(): boolean {
  return typeof window !== 'undefined' && 'WebGL2RenderingContext' in window
}

function storedLabels(): EdgeLabels {
  try {
    const raw = window.localStorage.getItem(LABELS_KEY)
    if (raw) {
      const parsed = JSON.parse(raw) as Partial<EdgeLabels>
      return { calls: parsed.calls !== false, time: parsed.time !== false, errors: parsed.errors !== false }
    }
  } catch {
    // A private window, or storage switched off: the default is fine.
  }
  return { calls: true, time: true, errors: true }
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
  tiers,
  fitHeight = false,
  nodeLabels,
  muted,
  placesKey,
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
  /** Each tier's nodes by state, for its ring. */
  tiers?: Map<string, TierRing>
  /** Shrink to the drawing when it is shorter than `height`, so a small
   *  estate is not a band of empty field above and below it. */
  fitHeight?: boolean
  /** Names printed instead of a node's own, by node name (appDecor). The
   *  node's name stays what selection and links use. */
  nodeLabels?: ReadonlyMap<string, string>
  /** Names always drawn dimmed, whatever is hovered or picked: another
   *  application's services at the edge of this one's map. */
  muted?: readonly string[] | null
  /** Which map this is, for remembering where the reader moved its tiers
   *  (places.ts): e.g. the environment and application. Without it tiers can
   *  still be moved, for as long as the page is open. */
  placesKey?: string
}) {
  const t = useT()
  const { theme } = useTheme()
  const box = useRef<HTMLDivElement>(null)
  const [hover, setHover] = useState<string | null>(null)
  const [view, setView] = useState<View>({ x: 0, y: 0, k: 1 })
  const drag = useRef<Grab | null>(null)
  const [painter, setPainter] = useState<'gl' | 'svg'>(() => (canUseWebGL() ? 'gl' : 'svg'))
  const [size, setSize] = useState({ width: 0, height })
  const [labels, setLabelsState] = useState<EdgeLabels>(storedLabels)
  const [menu, setMenu] = useState<'show' | 'legend' | null>(null)
  const [full, setFull] = useState(false)

  const setLabels = (next: EdgeLabels) => {
    setLabelsState(next)
    try {
      window.localStorage.setItem(LABELS_KEY, JSON.stringify(next))
    } catch {
      // Not remembered, still applied.
    }
  }

  // Measured before the first paint, and again whenever the stage changes
  // size (the side panel opening, the wide toggle, full screen).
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

  // Full screen follows the browser's own state, so Esc leaves it cleanly.
  useEffect(() => {
    const onChange = () => setFull(document.fullscreenElement === box.current)
    document.addEventListener('fullscreenchange', onChange)
    return () => document.removeEventListener('fullscreenchange', onChange)
  }, [])
  const toggleFull = () => {
    const el = box.current
    if (!el) return
    if (document.fullscreenElement) void document.exitFullscreen?.()
    else void el.requestFullscreen?.()
  }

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
  // every tier where it was.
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
  // Where the reader moved tiers, over the automatic arrangement.
  const [places, setPlaces] = usePlaces(placesKey)
  const arranged = useMemo(() => withPlaces(skeleton, places), [skeleton, places])
  // Fresh numbers onto the stable positions.
  const target = useMemo<FlowLayout>(() => {
    const byName = new Map(topology.nodes.map((n) => [n.name, n]))
    const byEdge = new Map(topology.edges.map((e) => [edgeKey(e.client, e.server), e]))
    const nodes = arranged.nodes.map((p) => ({ ...p, node: byName.get(p.node.name) ?? p.node }))
    const at = new Map(nodes.map((p) => [p.node.name, p]))
    return {
      ...arranged,
      nodes,
      edges: arranged.edges.map((p) => ({
        ...p,
        from: at.get(p.from.node.name) ?? p.from,
        to: at.get(p.to.node.name) ?? p.to,
        edge: byEdge.get(edgeKey(p.edge.client, p.edge.server)) ?? p.edge,
      })),
    }
  }, [arranged, topology])
  // Tiers glide to new places rather than jump (places.ts).
  const reduced = useReducedMotion()
  const glided = useGlide(target, !reduced)
  // The tier under the pointer while it is being dragged: drawn where the
  // pointer is, the rest left alone until it is dropped.
  const [moving, setMoving] = useState<{ name: string; x: number; y: number } | null>(null)
  const layout = useMemo(
    () => (moving ? relink(glided, glided.nodes.map((p) => (p.node.name === moving.name ? { ...p, x: moving.x, y: moving.y } : p))) : glided),
    [glided, moving],
  )
  const dropNode = (name: string, x: number, y: number) => {
    setMoving(null)
    // On the grid, and off any other tier: the nearest free place.
    const spot = freeSpot(target.nodes, name, x, y)
    const next = new Map(places)
    next.set(name, spot)
    setPlaces(next)
  }
  const autoArrange = () => {
    setMoving(null)
    setPlaces(new Map())
  }

  // The height the drawing needs at the zoom its width allows, with room for
  // the toolbar: a small estate gets a short map, a big one the full height.
  const stageHeight = fitHeight
    ? Math.round(Math.min(height, Math.max(360, target.height * Math.min(1.15, ((size.width || 900) - 48) / target.width) + 110)))
    : height

  const fit = useCallback(() => {
    const el = box.current
    if (!el) return
    const width = el.clientWidth || 900
    const tall = el.clientHeight || stageHeight
    const fits = Math.min(1.15, (width - 48) / target.width, (tall - 72) / target.height)
    // Below about two-thirds the labels stop being readable, which defeats a
    // map whose point is that every tier can be read. A graph too wide for
    // that is shown readable from its front doors, and the rest is a drag
    // away.
    const floor = FIT_FLOOR[painter]
    const k = Math.max(floor, fits)
    const x = fits >= floor ? (width - target.width * k) / 2 : 16
    // The drawing's box need not start at zero: a tier moved by hand can sit
    // left of or above the rest.
    setView({ k, x: x - target.left * k, y: Math.max(52, (tall - target.height * k) / 2 + 20) - target.top * k })
  }, [target.width, target.height, target.left, target.top, stageHeight, painter])

  // Again whenever the stage's width changes, not only its height: the side
  // panel and the wide toggle change the width alone, and at estate scale the
  // height is already at its cap, so the old view would push the last column
  // (the databases) past the right edge. A resize resets a hand-made pan —
  // the drawing the reader panned no longer has the same edges.
  useLayoutEffect(fit, [shape, full, stageHeight, size.width]) // eslint-disable-line react-hooks/exhaustive-deps
  // Auto-arrange shows the whole new arrangement.
  const arrangedOnce = useRef(false)
  useEffect(() => {
    if (!arrangedOnce.current) {
      arrangedOnce.current = true
      return
    }
    if (places.size === 0) fit()
  }, [places]) // eslint-disable-line react-hooks/exhaustive-deps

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

  // A selected node (pointer elsewhere) lights its whole blast radius, each
  // node keeping its hop count for the ripple; a hover stays a quick look at
  // the direct neighbours.
  const waves = useMemo(() => {
    if (hover || !selected || selectedEdge || (highlight && highlight.length > 0)) return null
    const { up, down } = blastRadius(topology.edges, selected)
    const waves = new Map<string, Wave>([[selected, { hop: 0, from: selected }]])
    for (const [name, hop] of [...up, ...down])
      waves.set(name, { hop: Math.min(hop, waves.get(name)?.hop ?? hop), from: selected })
    return waves
  }, [hover, selected, selectedEdge, highlight, topology.edges])

  // What is lit: the blast radius above, the hovered node and its direct
  // neighbours, or the highlighted path.
  const focus = hover ?? selected
  const lit = useMemo(() => {
    const base = (() => {
      if (highlight && highlight.length > 0) return new Set(highlight)
      // A picked line lights its two ends, unless the pointer is on a node.
      if (!hover && selectedEdge) {
        const [client, server] = selectedEdge.split('>')
        if (client && server) return new Set([client, server])
      }
      // shortcut: an edge lights when both ends are lit, so a direct call
      // between a caller and a dependency also shows; fine at map scale.
      if (waves) return new Set(waves.keys())
      if (!focus) return null
      const near = new Set([focus])
      for (const e of topology.edges) {
        if (e.client === focus) near.add(e.server)
        if (e.server === focus) near.add(e.client)
      }
      return near
    })()
    if (!muted || muted.length === 0) return base
    // The muted stay dark inside whatever else is lit, and everything else
    // is lit when nothing is.
    const off = new Set(muted)
    const from = base ?? new Set(topology.nodes.map((node) => node.name))
    return new Set([...from].filter((name) => !off.has(name)))
  }, [focus, hover, selectedEdge, highlight, muted, waves, topology.edges, topology.nodes])

  const hovered = hover && !groups?.has(hover) ? layout.nodes.find((p) => p.node.name === hover) : undefined

  return (
    <div className={full ? 'flowmap is-full' : 'flowmap'} ref={box} style={{ height: full ? undefined : stageHeight }}>
      {painter === 'gl' ? (
        <GLStage
          // The painter reads the palette once, at mount: a new theme is a
          // new painter, not a shader re-fed every colour.
          key={theme}
          layout={layout}
          view={view}
          setView={setView}
          size={size}
          lit={lit}
          waves={waves}
          selected={selected}
          hover={hover}
          setHover={setHover}
          marks={marks}
          nodeLabels={nodeLabels}
          groups={groups}
          tiers={tiers}
          labels={labels}
          onActivate={activate}
          onPickEdge={pickEdge}
          selectedEdge={selectedEdge ?? null}
          onClear={() => {
            onSelect(null)
            onSelectEdge?.(null)
          }}
          onFail={() => setPainter('svg')}
          onMoveNode={(name, x, y) => setMoving({ name, x, y })}
          onDropNode={dropNode}
        />
      ) : (
        <SVGStage
          layout={layout}
          view={view}
          setView={setView}
          drag={drag}
          lit={lit}
          waves={waves}
          selected={selected}
          selectedEdge={selectedEdge ?? null}
          marks={marks}
          nodeLabels={nodeLabels}
          groups={groups}
          tiers={tiers}
          labels={labels}
          onActivate={activate}
          onPickEdge={pickEdge}
          onHover={setHover}
          onClear={() => onSelect(null)}
          onMoveNode={(name, x, y) => setMoving({ name, x, y })}
          onDropNode={dropNode}
        />
      )}

      {hovered && !moving &&
        (() => {
          // Beside the tier, on whichever side has room for the card.
          const cx = view.x + (hovered.x + NODE_W / 2) * view.k
          const reach = (radiusOf(hovered.node) + 14) * view.k
          const flip = cx + reach + HOVER_W + 12 > size.width
          return (
            <HoverCard
              node={hovered.node}
              label={nodeLabels?.get(hovered.node.name)}
              tier={tiers?.get(hovered.node.name)}
              x={flip ? cx - reach - HOVER_W : cx + reach}
              y={view.y + (hovered.y + CENTER_Y) * view.k - 40}
            />
          )
        })()}

      <div className="flowmap-bar" role="toolbar" aria-label={t('map.toolbar')}>
        <div className="flowmap-bar-group">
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
          <button
            type="button"
            onClick={autoArrange}
            disabled={places.size === 0}
            aria-label={t('map.arrange')}
            title={places.size === 0 ? t('map.arrange.none') : t('map.arrange')}
          >
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <circle cx="3.5" cy="8" r="1.8" />
              <circle cx="12.5" cy="3.5" r="1.8" />
              <circle cx="12.5" cy="12.5" r="1.8" />
              <path d="M5.2 7.2l5.6-3M5.2 8.8l5.6 3" />
            </svg>
          </button>
        </div>
        <div className="flowmap-bar-group">
          <button
            type="button"
            className="flowmap-bar-text"
            aria-expanded={menu === 'show'}
            onClick={() => setMenu(menu === 'show' ? null : 'show')}
          >
            {t('map.show.label')}
          </button>
          <button
            type="button"
            className="flowmap-bar-text"
            aria-expanded={menu === 'legend'}
            onClick={() => setMenu(menu === 'legend' ? null : 'legend')}
          >
            {t('map.legend')}
          </button>
          <button type="button" onClick={toggleFull} aria-label={full ? t('map.fullscreen.exit') : t('map.fullscreen')} title={full ? t('map.fullscreen.exit') : t('map.fullscreen')}>
            <svg viewBox="0 0 16 16" aria-hidden="true">
              {full ? <path d="M6 2v4H2M14 6h-4V2M10 14v-4h4M2 10h4v4" /> : <path d="M2 6V2h4M10 2h4v4M14 10v4h-4M6 14H2v-4M5.5 5.5l5 5M10.5 5.5l-5 5" />}
            </svg>
          </button>
        </div>
        {menu === 'show' && (
          <div className="flowmap-menu" role="group" aria-label={t('map.show.label')}>
            {(['calls', 'time', 'errors'] as const).map((key) => (
              <label key={key}>
                <input type="checkbox" checked={labels[key]} onChange={(event) => setLabels({ ...labels, [key]: event.target.checked })} />
                {t(`map.show.${key}`)}
              </label>
            ))}
          </div>
        )}
        {menu === 'legend' && <Legend />}
      </div>
    </div>
  )
}

function Legend() {
  const t = useT()
  return (
    <div className="flowmap-menu flowmap-legend" aria-label={t('map.legend')}>
      <p>{t('map.legend.nodes')}</p>
      <ul>
        <li>
          <i className="flowmap-legend-node" aria-hidden="true" />
          {t('map.legend.service')}
        </li>
        <li>
          <i className="flowmap-legend-node is-backend" aria-hidden="true" />
          {t('map.legend.backend')}
        </li>
        <li>
          <i className="flowmap-legend-node is-muted" aria-hidden="true" />
          {t('map.legend.muted')}
        </li>
      </ul>
      <p>{t('map.legend.ring')}</p>
      <ul>
        {(['ok', 'warn', 'error', 'critical', 'idle'] as const).map((h) => (
          <li key={h}>
            <i style={{ background: HEALTH_VAR[h] }} />
            {t(`health.${h}`)}
          </li>
        ))}
      </ul>
      <p>{t('map.legend.lines')}</p>
      <ul>
        <li>
          <svg viewBox="0 0 28 8" aria-hidden="true">
            <path d="M1 4h24" />
          </svg>
          {t('map.legend.sync')}
        </li>
        <li>
          <svg viewBox="0 0 28 8" aria-hidden="true">
            <path d="M1 4h24" strokeDasharray="4 3" />
          </svg>
          {t('map.legend.async')}
        </li>
        <li>
          <span className="flowmap-legend-dot" />
          {t('map.legend.flow')}
        </li>
      </ul>
    </div>
  )
}

/* --- the SVG painter --------------------------------------------------------
   The same map with no GPU: the circles, rings and lines as SVG, the words
   from labels.tsx exactly as the WebGL map draws them. */

function SVGStage({
  layout,
  view,
  setView,
  drag,
  lit,
  waves,
  selected,
  selectedEdge,
  marks,
  groups,
  tiers,
  labels,
  onActivate,
  onPickEdge,
  onHover,
  onClear,
  nodeLabels,
  onMoveNode,
  onDropNode,
}: {
  layout: { nodes: PlacedNode[]; edges: PlacedEdge[] }
  view: View
  setView: (update: (v: View) => View) => void
  drag: React.MutableRefObject<Grab | null>
  lit: Set<string> | null
  /** Hops from the selected node across its blast radius, for the ripple. */
  waves?: Map<string, Wave> | null
  selected: string | null
  selectedEdge: string | null
  marks?: Map<string, NodeMark>
  groups?: Map<string, ClusterGroup>
  tiers?: Map<string, TierRing>
  labels: EdgeLabels
  onActivate: (name: string) => void
  onPickEdge?: (edge: TopologyEdge) => boolean
  onHover: (name: string | null) => void
  onClear: () => void
  nodeLabels?: ReadonlyMap<string, string>
  onMoveNode?: (name: string, x: number, y: number) => void
  onDropNode?: (name: string, x: number, y: number) => void
}) {
  const t = useT()
  const lens = useMapLens()
  const toWorld = (event: React.PointerEvent<SVGSVGElement>) => {
    const rect = event.currentTarget.getBoundingClientRect()
    return { x: (event.clientX - rect.left - view.x) / view.k, y: (event.clientY - rect.top - view.y) / view.k }
  }
  const maxCalls = layout.edges.reduce((max, p) => Math.max(max, p.edge.calls), 1)
  const readable = view.k >= 0.5
  const showEdgeLabels = readable && (labels.calls || labels.time || labels.errors)
  const crowded = layout.edges.length > 48
  const labelledEdges = showEdgeLabels
    ? layout.edges.filter((p) => p.edge.calls > 0 && (!crowded || (lit !== null && lit.has(p.edge.client) && lit.has(p.edge.server))))
    : []
  const unit = t('map.unit.perMin')
  const spots = placeEdgeLabels(labelledEdges, layout.nodes, view, (edge) => edgeLabelSize(edge, labels, unit))

  return (
    <div className="flowsvg">
      <svg
        className="flowmap-svg"
        aria-hidden="true"
        onPointerDown={(event) => {
          if (event.button !== 0) return
          const at = toWorld(event)
          const hit = onDropNode ? nodeAt(layout, at.x, at.y) : null
          drag.current = { x: event.clientX, y: event.clientY, vx: view.x, vy: view.y, moved: false, node: hit?.node.name, ox: hit ? at.x - hit.x : 0, oy: hit ? at.y - hit.y : 0 }
          event.currentTarget.setPointerCapture?.(event.pointerId)
        }}
        onPointerMove={(event) => {
          const d = drag.current
          if (!d) return
          const dx = event.clientX - d.x
          const dy = event.clientY - d.y
          if (!d.moved && Math.hypot(dx, dy) < 4) return
          d.moved = true
          if (d.node) {
            const at = toWorld(event)
            onMoveNode?.(d.node, at.x - d.ox!, at.y - d.oy!)
          } else setView((v) => ({ ...v, x: d.vx + dx, y: d.vy + dy }))
        }}
        onPointerUp={(event) => {
          const d = drag.current
          drag.current = null
          if (!d) return
          if (d.moved) {
            if (d.node) {
              const at = toWorld(event)
              onDropNode?.(d.node, at.x - d.ox!, at.y - d.oy!)
            }
            return
          }
          // A press without a move: a click. On a tier it selects; on the
          // empty canvas it clears the selection.
          if (d.node) onActivate(d.node)
          else if (event.target === event.currentTarget) onClear()
        }}
        onPointerLeave={() => {
          drag.current = null
        }}
      >
        <defs>
          {(['ok', 'warn', 'error', 'critical', 'idle'] as const).map((h) => (
            <marker key={h} id={`flow-arrow-${h}`} viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M0,1 L9,5 L0,9 z" fill={h === 'ok' || h === 'idle' ? 'var(--flow-edge)' : HEALTH_VAR[h]} />
            </marker>
          ))}
        </defs>
        <g transform={`translate(${view.x},${view.y}) scale(${view.k})`}>
          {layout.edges.map((placed) => {
            const { edge } = placed
            const health = lens.edge(edge)
            const picked = selectedEdge === edgeKey(edge.client, edge.server)
            const width = edgeWidth(edge, maxCalls)
            const dim = lit !== null && !(lit.has(edge.client) && lit.has(edge.server))
            return (
              <g
                key={`${edge.client}>${edge.server}`}
                className={['flow-edge', dim ? 'is-dim' : '', picked ? 'is-picked' : '', onPickEdge ? 'is-pickable' : ''].filter(Boolean).join(' ')}
              >
                <path
                  d={placed.path}
                  fill="none"
                  stroke={health === 'ok' || health === 'idle' ? 'var(--flow-edge)' : HEALTH_VAR[health]}
                  strokeWidth={picked ? width + 2 : width}
                  strokeDasharray={isAsync(edge) ? '6 5' : undefined}
                  markerEnd={`url(#flow-arrow-${health})`}
                />
                {onPickEdge && (
                  // A wide invisible stroke to aim at: a two-pixel line is not a target.
                  <path
                    className="flow-edge-hit"
                    d={placed.path}
                    fill="none"
                    stroke="transparent"
                    strokeWidth={14}
                    onPointerUp={(event) => {
                      event.stopPropagation()
                      onPickEdge(edge)
                    }}
                  />
                )}
              </g>
            )
          })}
          {layout.nodes.map((placed) => (
            <SVGNode
              key={placed.node.name}
              placed={placed}
              tier={tiers?.get(placed.node.name)}
              stack={groups?.has(placed.node.name) ?? false}
              selected={placed.node.name === selected}
              dim={lit !== null && !lit.has(placed.node.name)}
              onHover={onHover}
              // With tiers movable the press on the map decides (above).
              onSelect={(name) => {
                if (!onDropNode && !drag.current?.moved) onActivate(name)
              }}
            />
          ))}
        </g>
      </svg>
      <div className="flowgl-labels" role="group" aria-label={t('map.aria')}>
        {labelledEdges.map((p) => (
          <EdgeLabel
            key={`${p.edge.client}>${p.edge.server}`}
            edge={p.edge}
            show={labels}
            dim={lit !== null && !(lit.has(p.edge.client) && lit.has(p.edge.server))}
            x={spots.get(p)?.x ?? view.x + p.mid.x * view.k}
            y={spots.get(p)?.y ?? view.y + p.mid.y * view.k}
          />
        ))}
        {layout.nodes.map((p) => (
          <NodeLabel
            key={p.node.name}
            placed={p}
            view={view}
            compact={!readable}
            group={groups?.get(p.node.name)}
            tier={tiers?.get(p.node.name)}
            mark={marks?.get(p.node.name)}
            dim={lit !== null && !lit.has(p.node.name)}
            selected={p.node.name === selected}
            wave={waves?.get(p.node.name)}
            onActivate={onActivate}
            label={nodeLabels?.get(p.node.name)}
          />
        ))}
      </div>
    </div>
  )
}

/** One tier as SVG: the disc, and the ring as arcs drawn with a dash pattern
 *  each, clockwise from twelve o'clock like the WebGL ring. */
function SVGNode({
  placed,
  tier,
  stack,
  selected,
  dim,
  onHover,
  onSelect,
}: {
  placed: PlacedNode
  tier?: TierRing
  stack: boolean
  selected: boolean
  dim: boolean
  onHover: (name: string | null) => void
  onSelect: (name: string) => void
}) {
  const { t } = useI18n()
  const lens = useMapLens()
  const { node } = placed
  const { x, y } = centerOf(placed)
  const r = radiusOf(node)
  const health = lens.node(node)
  const backend = node.kind !== 'service'
  const ring = backend ? null : ringOf(tier)
  const width = Math.max(5, r * 0.3)
  const mid = r - width / 2
  const circumference = 2 * Math.PI * mid
  const segments: { colour: string; from: number; share: number }[] = []
  if (ring) {
    let from = 0
    const colours = [HEALTH_VAR.ok, HEALTH_VAR.warn, HEALTH_VAR.error, HEALTH_VAR.critical]
    ring.forEach((share, i) => {
      if (share > 0) segments.push({ colour: colours[i]!, from, share })
      from += share
    })
    if (from < 0.999) segments.push({ colour: 'var(--flow-ring-idle)', from, share: 1 - from })
  }

  return (
    <g
      className={['flow-node', selected ? 'is-selected' : '', dim ? 'is-dim' : '', backend ? 'is-backend' : ''].filter(Boolean).join(' ')}
      onPointerEnter={() => onHover(node.name)}
      onPointerLeave={() => onHover(null)}
      onPointerUp={() => onSelect(node.name)}
      style={{ ['--health' as string]: HEALTH_VAR[health] }}
    >
      {stack && (
        <>
          <circle className="flow-node-stack" cx={x + 9} cy={y + 5.4} r={r} />
          <circle className="flow-node-stack" cx={x + 4.5} cy={y + 2.7} r={r} />
        </>
      )}
      {selected && <circle className="flow-node-select" cx={x} cy={y} r={r + 4.5} />}
      <circle className="flow-node-disc" cx={x} cy={y} r={r} />
      {backend ? (
        <circle className="flow-node-rim" cx={x} cy={y} r={r - 1.2} />
      ) : segments.length > 0 ? (
        <g transform={`rotate(-90 ${x} ${y})`}>
          {segments.map((s) => (
            <circle
              key={s.from}
              cx={x}
              cy={y}
              r={mid}
              fill="none"
              stroke={s.colour}
              strokeWidth={width}
              strokeDasharray={`${Math.max(0, s.share * circumference - 1.2)} ${circumference}`}
              strokeDashoffset={-s.from * circumference}
            />
          ))}
        </g>
      ) : (
        <circle cx={x} cy={y} r={mid} fill="none" stroke={HEALTH_VAR[health]} strokeWidth={width} />
      )}
      <title>{`${node.name}: ${t(`health.${health}`)}`}</title>
    </g>
  )
}
