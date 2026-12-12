import { MOTION_EVENT, prefersReducedMotion } from '../lib/motion'
import { useEffect, useMemo, useRef, useState } from 'react'
import type { Dispatch, SetStateAction } from 'react'

import type { TopologyEdge } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import type { ClusterGroup } from './cluster'
import type { EdgeLabels, Grab, NodeMark, TierRing } from './FlowMap'
import { EdgeLabel, NodeLabel, edgeLabelSize } from './labels'
import type { Wave } from './labels'
import { placeEdgeLabels } from './placement'
import type { FlowScene, SceneEdge, SceneNode } from './glscene'
import { COL_GAP, NODE_H, NODE_W, centerOf, edgeAt, edgeKey, nodeAt, radiusOf } from './layout'
import type { FlowLayout, PlacedNode } from './layout'
import { mapPalette } from './palette'
import { planAll } from './particles'
import { edgeWidth, isAsync, ringOf } from './text'
import { useMapLens } from './lens'

/*
 * The flow map drawn by WebGL: tiers, lines and the requests moving along
 * them on the GPU (glscene.ts), with every word drawn as DOM on top.
 *
 * Words are drawn only where they can be read. Below LABEL_SCALE a tier is
 * too small for its name, so the map shows shapes and colour — the estate at
 * a glance — and names only the groups, the selection and what the pointer is
 * on. And only tiers inside the viewport get a label at all, so a thousand
 * nodes cost a thousand discs to the GPU and a few dozen elements to the
 * page. Line labels follow the same rule, and on a crowded screen only the
 * lines around the focus carry one.
 */

const LABEL_SCALE = 0.5
/** More line labels than this in view and they are drawn only around the
 *  focus: past it they cover the lines they describe. */
const MAX_EDGE_LABELS = 48

export interface View {
  x: number
  y: number
  k: number
}

export function GLStage({
  layout,
  view,
  setView,
  size,
  lit,
  waves,
  selected,
  hover,
  setHover,
  marks,
  groups,
  tiers,
  labels,
  onActivate,
  onPickEdge,
  selectedEdge,
  onClear,
  onFail,
  nodeLabels,
  onMoveNode,
  onDropNode,
}: {
  layout: FlowLayout
  view: View
  setView: Dispatch<SetStateAction<View>>
  size: { width: number; height: number }
  lit: Set<string> | null
  /** Hops from the selected node across its blast radius, for the ripple. */
  waves?: Map<string, Wave> | null
  selected: string | null
  hover: string | null
  setHover: (name: string | null) => void
  marks?: Map<string, NodeMark>
  groups?: Map<string, ClusterGroup>
  tiers?: Map<string, TierRing>
  labels: EdgeLabels
  onActivate: (name: string) => void
  onPickEdge?: (edge: TopologyEdge) => boolean
  selectedEdge: string | null
  onClear: () => void
  onFail: () => void
  nodeLabels?: ReadonlyMap<string, string>
  /** Given, a press on a tier moves it (FlowMap keeps where it is dropped). */
  onMoveNode?: (name: string, x: number, y: number) => void
  onDropNode?: (name: string, x: number, y: number) => void
}) {
  const t = useT()
  const lens = useMapLens()
  const canvas = useRef<HTMLCanvasElement>(null)
  const scene = useRef<FlowScene | null>(null)
  const [ready, setReady] = useState(false)
  const [moving, setMoving] = useState(false)
  const drag = useRef<Grab | null>(null)
  const failRef = useRef(onFail)
  failRef.current = onFail

  // Start the painter once. A failed chunk, a refused context, a missing
  // token and a lost GPU all end the same way: the SVG map takes over.
  useEffect(() => {
    const palette = mapPalette()
    if (!palette) {
      failRef.current()
      return
    }
    let disposed = false
    let painter: FlowScene | null = null
    import('./glscene')
      .then(({ createFlowScene }) => {
        if (disposed || !canvas.current) return
        painter = createFlowScene(canvas.current, palette, {
          dpr: window.devicePixelRatio || 1,
          onLost: () => failRef.current(),
        })
        scene.current = painter
        setReady(true)
      })
      .catch(() => failRef.current())
    return () => {
      disposed = true
      painter?.dispose()
      scene.current = null
    }
  }, [])

  // Motion: off for a reader who asked for less of it, and paused while the
  // tab is hidden — a map nobody is looking at must not keep a GPU busy.
  useEffect(() => {
    if (!ready) return
    const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)')
    const apply = () => scene.current?.setMotion(!document.hidden && !prefersReducedMotion())
    apply()
    document.addEventListener('visibilitychange', apply)
    reduced?.addEventListener?.('change', apply)
    window.addEventListener(MOTION_EVENT, apply)
    return () => {
      document.removeEventListener('visibilitychange', apply)
      reduced?.removeEventListener?.('change', apply)
      window.removeEventListener(MOTION_EVENT, apply)
    }
  }, [ready])

  useEffect(() => {
    if (ready && size.width > 0) scene.current?.resize(size.width, size.height)
  }, [ready, size.width, size.height])

  useEffect(() => {
    if (ready) scene.current?.setView(view.x, view.y, view.k)
  }, [ready, view])

  // Particle plans depend on the numbers only, not on what is lit.
  const plans = useMemo(() => planAll(layout.edges.map((p) => p.edge)), [layout])
  const maxCalls = useMemo(() => layout.edges.reduce((max, p) => Math.max(max, p.edge.calls), 1), [layout])

  useEffect(() => {
    if (!ready) return
    const nodes: SceneNode[] = layout.nodes.map((p) => {
      const c = centerOf(p)
      const backend = p.node.kind !== 'service'
      return {
        x: c.x,
        y: c.y,
        r: radiusOf(p.node),
        health: lens.node(p.node),
        ring: backend ? null : ringOf(tiers?.get(p.node.name)),
        backend,
        stack: groups?.has(p.node.name) ?? false,
        dim: lit !== null && !lit.has(p.node.name),
        selected: p.node.name === selected,
        hovered: p.node.name === hover,
      }
    })
    const edges: SceneEdge[] = layout.edges.map((p, i) => ({
      curve: p.curve,
      width: edgeWidth(p.edge, maxCalls) + (selectedEdge === edgeKey(p.edge.client, p.edge.server) ? 2.5 : 0),
      health: lens.edge(p.edge),
      dim: lit !== null && !(lit.has(p.edge.client) && lit.has(p.edge.server)),
      dashed: isAsync(p.edge),
      plan: plans[i]!,
    }))
    scene.current?.setGraph(nodes, edges)
  }, [ready, layout, plans, maxCalls, lit, selected, hover, groups, tiers, selectedEdge, lens])

  const toWorld = (event: { clientX: number; clientY: number }) => {
    const rect = canvas.current!.getBoundingClientRect()
    return { x: (event.clientX - rect.left - view.x) / view.k, y: (event.clientY - rect.top - view.y) / view.k }
  }

  // Labels: the tiers in view, all of them when they can be read, otherwise
  // only the ones that matter now.
  const margin = 40
  const inView = (p: PlacedNode) => {
    const sx = view.x + p.x * view.k
    const sy = view.y + p.y * view.k
    return sx + NODE_W * view.k > -margin && sx < size.width + margin && sy + NODE_H * view.k > -margin && sy < size.height + margin
  }
  const readable = view.k >= LABEL_SCALE
  // Below LABEL_SCALE a group still gets its name, but only while a tier is
  // big enough to hold a line of text under it.
  const roomy = view.k * NODE_H >= 34
  // Far enough out that a full label no longer fits but a row still has room
  // for one line: every tier gets its name as a pill, cut to its column.
  const pills = view.k * NODE_H >= 28
  const pillChars = Math.max(5, Math.floor(((NODE_W + COL_GAP) * view.k - 10) / 6.4))
  const labelled = layout.nodes.filter(
    (p) =>
      inView(p) &&
      (readable ||
        pills ||
        (roomy && groups?.has(p.node.name)) ||
        p.node.name === selected ||
        p.node.name === hover ||
        (lit !== null && lit.size <= 12 && lit.has(p.node.name))),
  )

  const anyLabel = labels.calls || labels.time || labels.errors
  const edgesInView = readable && anyLabel
    ? layout.edges.filter((p) => {
        if (p.edge.calls === 0) return false
        const sx = view.x + p.mid.x * view.k
        const sy = view.y + p.mid.y * view.k
        return sx > -margin && sx < size.width + margin && sy > -margin && sy < size.height + margin
      })
    : []
  const labelledEdges =
    edgesInView.length <= MAX_EDGE_LABELS
      ? edgesInView
      : lit
        ? edgesInView.filter((p) => lit.has(p.edge.client) && lit.has(p.edge.server))
        : []

  const unit = t('map.unit.perMin')
  const spots = placeEdgeLabels(labelledEdges, layout.nodes.filter(inView), view, (edge) => edgeLabelSize(edge, labels, unit))

  return (
    <div
      className={['flowgl', hover ? 'is-pointing' : '', moving ? 'is-moving' : ''].filter(Boolean).join(' ')}
      onPointerDown={(event) => {
        if (event.button !== 0) return
        const at = toWorld(event)
        const hit = onDropNode ? nodeAt(layout, at.x, at.y) : null
        drag.current = { x: event.clientX, y: event.clientY, vx: view.x, vy: view.y, moved: false, node: hit?.node.name, ox: hit ? at.x - hit.x : 0, oy: hit ? at.y - hit.y : 0 }
        ;(event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId)
      }}
      onPointerMove={(event) => {
        const d = drag.current
        if (d) {
          const dx = event.clientX - d.x
          const dy = event.clientY - d.y
          if (d.moved || Math.hypot(dx, dy) >= 4) {
            d.moved = true
            if (d.node) {
              // The tier follows the pointer; the map stays put.
              const at = toWorld(event)
              setMoving(true)
              onMoveNode?.(d.node, at.x - d.ox!, at.y - d.oy!)
            } else setView((v) => ({ ...v, x: d.vx + dx, y: d.vy + dy }))
            return
          }
        }
        const { x, y } = toWorld(event)
        const name = nodeAt(layout, x, y)?.node.name ?? null
        if (name !== hover) setHover(name)
      }}
      onPointerUp={(event) => {
        const d = drag.current
        drag.current = null
        setMoving(false)
        if (!d) return
        if (d.moved) {
          if (d.node) {
            const at = toWorld(event)
            onDropNode?.(d.node, at.x - d.ox!, at.y - d.oy!)
          }
          return
        }
        const { x, y } = toWorld(event)
        const hit = nodeAt(layout, x, y)
        if (hit) {
          onActivate(hit.node.name)
          return
        }
        // Six screen pixels either side of a line, whatever the zoom.
        const line = onPickEdge ? edgeAt(layout, x, y, 6 / view.k) : null
        if (!line || !onPickEdge!(line.edge)) onClear()
      }}
      onPointerLeave={() => {
        // Captured, a drag keeps its pointer; leaving ends only a hover.
        if (!drag.current) setHover(null)
      }}
      onPointerCancel={() => {
        drag.current = null
        setMoving(false)
      }}
    >
      <canvas ref={canvas} className="flowgl-canvas" aria-hidden="true" />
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
        {labelled.map((p) => (
          <NodeLabel
            key={p.node.name}
            placed={p}
            view={view}
            compact={!readable}
            maxChars={pillChars}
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
