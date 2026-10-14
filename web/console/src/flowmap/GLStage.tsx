import { useEffect, useMemo, useRef, useState } from 'react'
import type { Dispatch, SetStateAction } from 'react'

import type { TopologyEdge } from '../lib/api'
import { formatCount, formatDurationNs, formatPercent } from '../lib/format'
import { HEALTH_VAR } from '../lib/health'
import { identify } from '../map/technology'
import { TechBadge } from '../map/TechBadge'
import { useI18n, useT } from '../i18n/I18nProvider'
import type { ClusterGroup } from './cluster'
import type { NodeMark } from './FlowMap'
import type { FlowScene, SceneEdge, SceneNode } from './glscene'
import { NODE_H, NODE_W, edgeAt, edgeKey, nodeAt } from './layout'
import type { FlowLayout, PlacedNode } from './layout'
import { mapPalette } from './palette'
import { planAll } from './particles'
import { edgeHealth, edgeText, edgeWidth, nodeHealth, shortName } from './text'

/*
 * The flow map drawn by WebGL: cards, lines and the requests moving along
 * them on the GPU (glscene.ts), with every word drawn as DOM on top.
 *
 * Words are drawn only where they can be read. Below LABEL_SCALE a card is
 * too small for its name, so the map shows shapes and colour — the estate at
 * a glance — and names only the groups, the selection and what the pointer is
 * on. And only cards inside the viewport get a label at all, so a thousand
 * nodes cost a thousand rectangles to the GPU and a few dozen elements to the
 * page.
 */

const LABEL_SCALE = 0.42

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
  selected,
  hover,
  setHover,
  marks,
  groups,
  onActivate,
  onPickEdge,
  selectedEdge,
  onClear,
  onFail,
}: {
  layout: FlowLayout
  view: View
  setView: Dispatch<SetStateAction<View>>
  size: { width: number; height: number }
  lit: Set<string> | null
  selected: string | null
  hover: string | null
  setHover: (name: string | null) => void
  marks?: Map<string, NodeMark>
  groups?: Map<string, ClusterGroup>
  onActivate: (name: string) => void
  onPickEdge?: (edge: TopologyEdge) => boolean
  selectedEdge: string | null
  onClear: () => void
  onFail: () => void
}) {
  const t = useT()
  const canvas = useRef<HTMLCanvasElement>(null)
  const scene = useRef<FlowScene | null>(null)
  const [ready, setReady] = useState(false)
  const drag = useRef<{ x: number; y: number; vx: number; vy: number; moved: boolean } | null>(null)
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
    const apply = () => scene.current?.setMotion(!document.hidden && !reduced?.matches)
    apply()
    document.addEventListener('visibilitychange', apply)
    reduced?.addEventListener?.('change', apply)
    return () => {
      document.removeEventListener('visibilitychange', apply)
      reduced?.removeEventListener?.('change', apply)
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
    const nodes: SceneNode[] = layout.nodes.map((p) => ({
      x: p.x,
      y: p.y,
      w: NODE_W,
      h: NODE_H,
      health: nodeHealth(p.node),
      radius: p.node.kind !== 'service' ? 18 : 12,
      stack: groups?.has(p.node.name) ?? false,
      dim: lit !== null && !lit.has(p.node.name),
      selected: p.node.name === selected,
      hovered: p.node.name === hover,
    }))
    const edges: SceneEdge[] = layout.edges.map((p, i) => ({
      curve: p.curve,
      width: edgeWidth(p.edge, maxCalls) + (selectedEdge === edgeKey(p.edge.client, p.edge.server) ? 2.5 : 0),
      health: edgeHealth(p.edge),
      dim: lit !== null && !(lit.has(p.edge.client) && lit.has(p.edge.server)),
      plan: plans[i]!,
    }))
    scene.current?.setGraph(nodes, edges)
  }, [ready, layout, plans, maxCalls, lit, selected, hover, groups, selectedEdge])

  const toWorld = (event: { clientX: number; clientY: number }) => {
    const rect = canvas.current!.getBoundingClientRect()
    return { x: (event.clientX - rect.left - view.x) / view.k, y: (event.clientY - rect.top - view.y) / view.k }
  }

  // Labels: the cards in view, all of them when they can be read, otherwise
  // only the ones that matter now.
  const margin = 40
  const inView = (p: PlacedNode) => {
    const sx = view.x + p.x * view.k
    const sy = view.y + p.y * view.k
    return sx + NODE_W * view.k > -margin && sx < size.width + margin && sy + NODE_H * view.k > -margin && sy < size.height + margin
  }
  const readable = view.k >= LABEL_SCALE
  // Below LABEL_SCALE a group still gets its name, but only while a card is
  // tall enough to hold a line of text: further out the names of a hundred
  // groups pile on each other and say nothing, and the selection, the
  // pointer and what is lit are named instead.
  const roomy = view.k * NODE_H >= 15
  const labelled = layout.nodes.filter(
    (p) =>
      inView(p) &&
      (readable ||
        (roomy && groups?.has(p.node.name)) ||
        p.node.name === selected ||
        p.node.name === hover ||
        (lit !== null && lit.size <= 12 && lit.has(p.node.name))),
  )
  const litEdges =
    lit && readable ? layout.edges.filter((p) => p.edge.calls > 0 && lit.has(p.edge.client) && lit.has(p.edge.server)) : []

  return (
    <div
      className={hover ? 'flowgl is-pointing' : 'flowgl'}
      onPointerDown={(event) => {
        if (event.button !== 0) return
        drag.current = { x: event.clientX, y: event.clientY, vx: view.x, vy: view.y, moved: false }
        ;(event.currentTarget as HTMLElement).setPointerCapture?.(event.pointerId)
      }}
      onPointerMove={(event) => {
        const d = drag.current
        if (d) {
          const dx = event.clientX - d.x
          const dy = event.clientY - d.y
          if (d.moved || Math.hypot(dx, dy) >= 4) {
            d.moved = true
            setView((v) => ({ ...v, x: d.vx + dx, y: d.vy + dy }))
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
        if (!d || d.moved) return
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
        drag.current = null
        setHover(null)
      }}
    >
      <canvas ref={canvas} className="flowgl-canvas" aria-hidden="true" />
      <div className="flowgl-labels" role="group" aria-label={t('map.aria')}>
        {litEdges.map((p) => {
          const text = edgeText(p.edge)
          const health = edgeHealth(p.edge)
          return (
            <span
              key={`${p.edge.client}>${p.edge.server}`}
              className={health === 'error' || health === 'critical' ? 'flowgl-edge is-bad' : 'flowgl-edge'}
              style={{ transform: `translate(${view.x + p.mid.x * view.k}px, ${view.y + p.mid.y * view.k}px) translate(-50%, -50%)` }}
            >
              {text}
            </span>
          )
        })}
        {labelled.map((p) => (
          <Card
            key={p.node.name}
            placed={p}
            view={view}
            compact={!readable}
            group={groups?.get(p.node.name)}
            mark={marks?.get(p.node.name)}
            dim={lit !== null && !lit.has(p.node.name)}
            onActivate={onActivate}
          />
        ))}
      </div>
    </div>
  )
}

function Card({
  placed,
  view,
  compact,
  group,
  mark,
  dim,
  onActivate,
}: {
  placed: PlacedNode
  view: View
  compact: boolean
  group?: ClusterGroup
  mark?: NodeMark
  dim: boolean
  onActivate: (name: string) => void
}) {
  const { t, tn } = useI18n()
  const { node } = placed
  const health = nodeHealth(node)
  const sx = view.x + placed.x * view.k
  const sy = view.y + placed.y * view.k
  const perMin = node.calls_per_sec * 60
  const name = group ? group.label : node.name
  const style = compact
    ? // Too small to hold a card's text: the name alone, at a size that can
      // be read, centred on the card.
      {
        transform: `translate(${sx + (NODE_W * view.k) / 2}px, ${sy + (NODE_H * view.k) / 2}px) translate(-50%, -50%)`,
        // No wider than its column, so neighbours' names cannot overlap.
        maxWidth: Math.max(48, (NODE_W + 40) * view.k),
      }
    : { transform: `translate(${sx}px, ${sy}px) scale(${view.k})`, width: NODE_W, height: NODE_H }

  return (
    <button
      type="button"
      className={['flowgl-card', compact ? 'is-compact' : '', dim ? 'is-dim' : '', group ? 'is-group' : ''].filter(Boolean).join(' ')}
      style={{ ...style, ['--health' as string]: HEALTH_VAR[health] }}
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
        <span className="flowgl-name">{shortName(name, 18)}</span>
      ) : (
        <>
          <span className="flowgl-icon">
            <TechBadge tech={identify(node)} size={22} />
          </span>
          <span className="flowgl-text">
            <span className="flowgl-name">
              {shortName(name, group ? 16 : 22)}
              {group && <span className="flowgl-count">{tn('map.group.count', group.members.length)}</span>}
            </span>
            <span className="flowgl-stats">
              {node.calls > 0 ? (
                <>
                  {formatCount(perMin)}/min
                  <span className={node.error_rate > 0 ? 'is-bad' : undefined}>{` · ${formatPercent(node.error_rate)}`}</span>
                  {` · ${formatDurationNs(node.latency.p95_ns)}`}
                </>
              ) : (
                t('map.node.quiet')
              )}
            </span>
          </span>
          {mark?.severity && (
            <span className={`flowgl-badge flowgl-alert-${mark.severity}`} title={t('map.node.alerting')}>
              !
            </span>
          )}
          {mark?.deployed && (
            <span className="flowgl-badge flowgl-deploy" title={t('map.node.deployed')}>
              ▲
            </span>
          )}
        </>
      )}
    </button>
  )
}
