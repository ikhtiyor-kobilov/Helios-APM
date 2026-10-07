import { useCallback, useEffect, useRef, useState } from 'react'

import { HEALTH_RGB, edgeHealthOf } from '../lib/health'
import { MapRenderer } from './renderer'
import type { Camera, MapEdgeView } from './renderer'
import { SETTLED_ENERGY } from './layout'
import { edgeEndpoints, edgeWidthFor, hitCard } from './scene'
import type { MapModel } from './scene'
import { cardPalette, drawBadges, drawEdgeLabel, drawNodeCard, nodeDetail } from './nodeArt'
import type { CardInk } from './nodeArt'
import { mapKeyAction } from './keys'
import { HEALTH_KEY } from '../lib/health'
import type { Health } from '../lib/health'
import { useT } from '../i18n/I18nProvider'
import { formatCount, formatDurationNs, formatPercent, formatRate } from '../lib/format'

/*
 * The interactive half of the map: camera, hit testing and the animation loop.
 *
 * Camera and hover live in refs rather than state. A pan is a stream of
 * pointer events at display rate, and routing each one through React would
 * re-render the surrounding page sixty times a second to move a uniform.
 * Only the selection — which the detail panel reads — is state.
 */

/*
 * What is known about a node from somewhere other than the telemetry.
 *
 * Deliberately not the overlay type itself: the canvas draws a ring and a
 * triangle, and giving it the alert list would make it a second place that has
 * to agree with the console about what an alert is.
 */
export interface NodeMark {
  severity: 'info' | 'warning' | 'critical' | null
  deployed: boolean
}

interface Props {
  model: MapModel
  selected: string | null
  onSelect: (name: string | null) => void
  /** Bumped by the caller to re-fit the view. */
  fitToken?: number
  marks?: Map<string, NodeMark>
  /*
   * A set of services to hold up, everything else dimmed.
   *
   * This is how a business transaction becomes a picture: the row below the
   * map knows which services its traces crossed, and handing that set here
   * lights exactly that path. It is separate from the selection because it is
   * a different question — the selection is "tell me about this node", and
   * this is "show me where this request goes" — and because it changes on a
   * hover, which must not disturb what the panel beside the map is describing.
   */
  emphasis?: readonly string[] | null
}

const MIN_SCALE = 0.18
const MAX_SCALE = 3.2

export function ServiceMapCanvas({
  model,
  selected,
  onSelect,
  fitToken = 0,
  marks,
  emphasis = null,
}: Props) {
  const t = useT()
  const containerRef = useRef<HTMLDivElement | null>(null)
  const glCanvasRef = useRef<HTMLCanvasElement | null>(null)
  const labelCanvasRef = useRef<HTMLCanvasElement | null>(null)

  const cameraRef = useRef<Camera>({ x: 0, y: 0, scale: 1 })
  const sizeRef = useRef({ width: 0, height: 0 })
  const hoverRef = useRef<string | null>(null)
  const selectedRef = useRef<string | null>(selected)
  const dragRef = useRef<
    | { kind: 'pan'; pointerX: number; pointerY: number }
    | { kind: 'node'; id: string; pointerX: number; pointerY: number }
    | null
  >(null)
  const movedRef = useRef(false)
  // Read inside the draw loop, which is started once per model: a new badge
  // arriving must repaint, not tear down the renderer and refit the camera.
  const marksRef = useRef(marks)
  marksRef.current = marks
  // Same reason as the marks: a path arriving from a hover two hundred pixels
  // below must repaint the canvas, not tear down the renderer and refit the
  // camera underneath the cursor.
  const emphasisRef = useRef<Set<string> | null>(null)
  emphasisRef.current = emphasis && emphasis.length > 0 ? new Set(emphasis) : null

  const [hovered, setHovered] = useState<string | null>(null)
  const [unsupported, setUnsupported] = useState(false)

  selectedRef.current = selected

  /** Screen (CSS pixels, relative to the canvas) to world. */
  const toWorld = useCallback((screenX: number, screenY: number) => {
    const camera = cameraRef.current
    return {
      x: (screenX - camera.x) / camera.scale,
      y: (screenY - camera.y) / camera.scale,
    }
  }, [])

  const fit = useCallback(() => {
    const { width, height } = sizeRef.current
    if (!width || !height) return
    const bounds = model.layout.bounds(70)
    const spanX = Math.max(bounds.maxX - bounds.minX, 1)
    const spanY = Math.max(bounds.maxY - bounds.minY, 1)
    const scale = clamp(Math.min(width / spanX, height / spanY), MIN_SCALE, 1.25)
    cameraRef.current = {
      scale,
      x: width / 2 - ((bounds.minX + bounds.maxX) / 2) * scale,
      y: height / 2 - ((bounds.minY + bounds.maxY) / 2) * scale,
    }
  }, [model])

  /** Puts one node in the middle of the view, at the scale already in use.
   *
   *  A keyboard selection that does not move the camera is a selection nobody
   *  can see: the graph is usually wider than the pane, and the node that was
   *  just chosen is as likely to be off screen as on it. */
  const centreOn = useCallback(
    (name: string) => {
      const { width, height } = sizeRef.current
      const node = model.layout.get(name)
      if (!node || !width || !height) return
      const { scale } = cameraRef.current
      cameraRef.current = {
        scale,
        x: width / 2 - node.x * scale,
        y: height / 2 - node.y * scale,
      }
    },
    [model],
  )

  const onKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    const action = mapKeyAction(event.key, model.order, selected)
    if (!action) return
    // Only once a key has actually meant something: swallowing every arrow
    // would stop the page scrolling even when the map had nothing to do.
    event.preventDefault()

    if (action.kind === 'select') {
      onSelect(action.name)
      centreOn(action.name)
    } else if (action.kind === 'clear') {
      onSelect(null)
    } else {
      fit()
    }
  }

  // --- the loop ------------------------------------------------------------
  useEffect(() => {
    const container = containerRef.current
    const glCanvas = glCanvasRef.current
    const labelCanvas = labelCanvasRef.current
    if (!container || !glCanvas || !labelCanvas) return

    const renderer = MapRenderer.create(glCanvas)
    if (!renderer) {
      setUnsupported(true)
      return
    }
    const labels = labelCanvas.getContext('2d')

    const observer = new ResizeObserver(([entry]) => {
      const box = entry?.contentRect
      if (!box) return
      const width = Math.max(1, Math.round(box.width))
      const height = Math.max(1, Math.round(box.height))
      const first = sizeRef.current.width === 0
      sizeRef.current = { width, height }

      const ratio = window.devicePixelRatio || 1
      renderer.resize(width, height, ratio)
      labelCanvas.width = Math.round(width * Math.min(ratio, 2))
      labelCanvas.height = Math.round(height * Math.min(ratio, 2))
      if (first) fit()
    })
    observer.observe(container)

    const started = performance.now()
    let frame = 0

    const render = () => {
      frame = requestAnimationFrame(render)

      // Keep stepping until the layout settles, then stop spending frames on
      // physics; the flow animation still needs the draw.
      if (model.layout.energy() > SETTLED_ENERGY) model.layout.step()

      const camera = cameraRef.current
      const focus = selectedRef.current ?? hoverRef.current
      const near = focus ? model.neighbours.get(focus) : undefined
      const path = emphasisRef.current

      const edges: MapEdgeView[] = []
      const arrows: Arrow[] = []
      for (const edge of model.edges) {
        const from = model.layout.get(edge.client)
        const to = model.layout.get(edge.server)
        const fromView = model.nodes.get(edge.client)
        const toView = model.nodes.get(edge.server)
        if (!from || !to || !fromView || !toView) continue

        // A path beats a focus: somebody pointing at a transaction is asking
        // about the whole of it, not about whichever node happens to be
        // selected from before.
        const related = path
          ? path.has(edge.client) && path.has(edge.server)
          : !focus || edge.client === focus || edge.server === focus
        // Graded, not "any errors at all". An edge losing one call in ten
        // thousand and one losing a third of them were the same shade of red,
        // which made the colour worth nothing on a map with any noise on it.
        const health = edgeHealthOf(edge)
        const color = health === 'ok' || health === 'idle' ? EDGE_COLOR : HEALTH_RGB[health]
        // Trimmed to the cards at both ends: a card is opaque, so a line drawn
        // centre to centre would spend most of itself underneath the two nodes
        // it connects.
        const ends = edgeEndpoints(
          { x: from.x, y: from.y, width: fromView.width, height: fromView.height },
          { x: to.x, y: to.y, width: toView.width, height: toView.height },
        )
        edges.push({
          ...ends,
          width: edgeWidthFor(edge.calls, model.maxEdgeCalls),
          color,
          alpha: related ? 0.85 : 0.16,
        })
        arrows.push({ ...ends, health, related, rate: edge.calls_per_sec })
      }

      renderer.draw({
        edges,
        camera,
        time: (performance.now() - started) / 1000,
      })

      if (labels) {
        drawNodes(labels, labelCanvas, model, camera, focus, near, marksRef.current, arrows, {
          selected: selectedRef.current,
          hovered: hoverRef.current,
          path,
        })
      }
    }

    frame = requestAnimationFrame(render)

    return () => {
      cancelAnimationFrame(frame)
      observer.disconnect()
      renderer.destroy()
    }
  }, [model, fit])

  // Re-fit when the caller asks, and whenever the graph itself changes.
  useEffect(() => {
    fit()
  }, [fit, fitToken])

  // --- pointer -------------------------------------------------------------

  const onPointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    const point = localPoint(event)
    const world = toWorld(point.x, point.y)
    const name = hitCard(model, world.x, world.y)
    const hit = name ? model.layout.get(name) : null
    movedRef.current = false

    event.currentTarget.setPointerCapture(event.pointerId)
    if (hit) {
      hit.fixed = true
      dragRef.current = { kind: 'node', id: hit.id, pointerX: point.x, pointerY: point.y }
    } else {
      dragRef.current = { kind: 'pan', pointerX: point.x, pointerY: point.y }
    }
  }

  const onPointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    const point = localPoint(event)
    const drag = dragRef.current

    if (drag) {
      const dx = point.x - drag.pointerX
      const dy = point.y - drag.pointerY
      if (Math.abs(dx) > 2 || Math.abs(dy) > 2) movedRef.current = true

      if (drag.kind === 'pan') {
        cameraRef.current = {
          ...cameraRef.current,
          x: cameraRef.current.x + dx,
          y: cameraRef.current.y + dy,
        }
      } else {
        const node = model.layout.get(drag.id)
        if (node) {
          node.x += dx / cameraRef.current.scale
          node.y += dy / cameraRef.current.scale
          model.layout.reheat(0.4)
        }
      }
      drag.pointerX = point.x
      drag.pointerY = point.y
      return
    }

    const world = toWorld(point.x, point.y)
    const id = hitCard(model, world.x, world.y)
    if (id !== hoverRef.current) {
      hoverRef.current = id
      setHovered(id)
    }
  }

  const endDrag = (event: React.PointerEvent<HTMLDivElement>) => {
    const drag = dragRef.current
    dragRef.current = null
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
    if (!drag) return

    if (drag.kind === 'node') {
      const node = model.layout.get(drag.id)
      if (node) node.fixed = false
      model.layout.reheat(0.35)
      // A drag is a rearrangement, not a selection.
      if (!movedRef.current) onSelect(selected === drag.id ? null : drag.id)
    } else if (!movedRef.current) {
      onSelect(null)
    }
  }

  const onWheel = (event: React.WheelEvent<HTMLDivElement>) => {
    const point = localPoint(event)
    const camera = cameraRef.current
    const factor = Math.exp(-event.deltaY * 0.0016)
    const scale = clamp(camera.scale * factor, MIN_SCALE, MAX_SCALE)
    // Zoom about the cursor: the thing under the pointer stays under it.
    cameraRef.current = {
      scale,
      x: point.x - ((point.x - camera.x) / camera.scale) * scale,
      y: point.y - ((point.y - camera.y) / camera.scale) * scale,
    }
  }

  if (unsupported) {
    return (
      <div className="map-unsupported">
        <p>{t('map.noWebgl')}</p>
        <p>{t('map.noWebgl.hint')}</p>
      </div>
    )
  }

  const chosen = selected ? model.nodes.get(selected) : undefined

  return (
    /*
     * A focusable application region, not a bare div of canvases.
     *
     * Two canvases with pointer handlers are, to anything that is not a mouse,
     * nothing at all: no name, no focus, no keys. `role="application"` is what
     * tells a screen reader to hand the arrow keys to the page instead of
     * moving its own cursor with them, which is the only way the arrow keys
     * below can ever arrive.
     */
    <div
      ref={containerRef}
      className={hovered || selected ? 'map-surface map-surface-pointing' : 'map-surface'}
      role="application"
      aria-label={t('map.keyboardHint', { count: model.order.length })}
      tabIndex={0}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
      onWheel={onWheel}
      onKeyDown={onKeyDown}
    >
      <canvas ref={glCanvasRef} className="map-canvas" aria-hidden="true" />
      <canvas ref={labelCanvasRef} className="map-canvas map-labels" aria-hidden="true" />
      {/* The selection read out loud. The node itself is pixels in a canvas,
          so without this a reader is told the arrow key did something but
          never what. */}
      <p className="sr-only" role="status" aria-live="polite">
        {chosen
          ? t('map.selection', {
              name: chosen.node.name,
              health: t(HEALTH_KEY[chosen.health]),
              calls: formatCount(chosen.node.calls),
              errors: formatPercent(chosen.node.error_rate),
            })
          : t('map.noSelection')}
      </p>
    </div>
  )
}

const EDGE_COLOR: [number, number, number] = [0.29, 0.42, 0.62]

/** One edge's arrowhead, in world space, with what the canvas needs to decide
 *  how loudly to draw it. */
interface Arrow {
  ax: number
  ay: number
  bx: number
  by: number
  health: Health
  related: boolean
  /** Calls per second along the edge, for its label. */
  rate: number
}

function clamp(value: number, low: number, high: number): number {
  return value < low ? low : value > high ? high : value
}

function localPoint(event: { clientX: number; clientY: number; currentTarget: Element }) {
  const box = event.currentTarget.getBoundingClientRect()
  return { x: event.clientX - box.left, y: event.clientY - box.top }
}

/*
 * The 2D layer: arrowheads, then the nodes themselves.
 *
 * Arrows first so a card is drawn over the head that points at it rather than
 * under it, which is the difference between an arrow that lands on a service
 * and one that appears to pass through it.
 *
 * Nodes are drawn in reverse order of importance — dimmed, then normal, then
 * the focused one last — so the card somebody is actually reading is never
 * underneath a neighbour that the layout happened to place on top of it.
 */
function drawNodes(
  ctx: CanvasRenderingContext2D,
  canvas: HTMLCanvasElement,
  model: MapModel,
  camera: Camera,
  focus: string | null | undefined,
  near: Set<string> | undefined,
  marks: Map<string, NodeMark> | undefined,
  arrows: Arrow[],
  states: { selected: string | null; hovered: string | null; path: Set<string> | null },
): void {
  const ratio = Math.min(window.devicePixelRatio || 1, 2)
  ctx.setTransform(ratio, 0, 0, ratio, 0, 0)
  ctx.clearRect(0, 0, canvas.width, canvas.height)

  const ink = cardPalette()
  const toScreenX = (x: number) => x * camera.scale + camera.x
  const toScreenY = (y: number) => y * camera.scale + camera.y

  /*
   * What is actually on screen.
   *
   * A card costs a rounded rect, a silhouette and four runs of text, every
   * frame — the flow animation on the edges means there is no frame that can
   * be skipped. Drawing the three hundred of them that are off the side of a
   * zoomed-in viewport is the whole of that cost for none of the picture. The
   * canvas is measured in CSS pixels, which is what the transform above is
   * set in, so the box is the canvas box with a card's worth of margin.
   */
  const view = {
    width: canvas.width / ratio,
    height: canvas.height / ratio,
  }
  const onScreen = (x: number, y: number, halfWidth: number, halfHeight: number) =>
    x + halfWidth >= 0 && x - halfWidth <= view.width && y + halfHeight >= 0 && y - halfHeight <= view.height

  for (const arrow of arrows) {
    drawArrowhead(ctx, ink, arrow, toScreenX, toScreenY, camera.scale, onScreen)
  }

  // Edge throughput, under the cards so a label never covers a name. Only
  // the related edges, and only once the map is zoomed in far enough for the
  // cards to carry their own numbers: past that a field of labels is noise.
  if (camera.scale >= 0.45) {
    for (const arrow of arrows) {
      if (!arrow.related || arrow.rate <= 0) continue
      const ax = toScreenX(arrow.ax)
      const ay = toScreenY(arrow.ay)
      const bx = toScreenX(arrow.bx)
      const by = toScreenY(arrow.by)
      if (!onScreen((ax + bx) / 2, (ay + by) / 2, 40, 12)) continue
      const color = arrow.health === 'ok' || arrow.health === 'idle' ? ink.line : ink.health[arrow.health]
      drawEdgeLabel(ctx, ink, formatRate(arrow.rate), ax, ay, bx, by, color)
    }
  }

  // Two passes rather than a sort: the order within each pass is model.order,
  // which is the API's order and is stable across polls, so a card does not
  // change what it overlaps while somebody is reading it.
  const deferred: string[] = []

  for (const name of model.order) {
    if (focus === name) {
      deferred.push(name)
      continue
    }
    drawOne(ctx, ink, model, name, camera, focus, near, marks, states, toScreenX, toScreenY, onScreen)
  }
  for (const name of deferred) {
    drawOne(ctx, ink, model, name, camera, focus, near, marks, states, toScreenX, toScreenY, onScreen)
  }
}

function drawOne(
  ctx: CanvasRenderingContext2D,
  ink: CardInk,
  model: MapModel,
  name: string,
  camera: Camera,
  focus: string | null | undefined,
  near: Set<string> | undefined,
  marks: Map<string, NodeMark> | undefined,
  states: { selected: string | null; hovered: string | null; path: Set<string> | null },
  toScreenX: (x: number) => number,
  toScreenY: (y: number) => number,
  onScreen: (x: number, y: number, halfWidth: number, halfHeight: number) => boolean,
): void {
  const view = model.nodes.get(name)
  const placed = model.layout.get(name)
  if (!view || !placed) return

  const centreX = toScreenX(placed.x)
  const centreY = toScreenY(placed.y)
  const drawnWidth = view.width * camera.scale
  const drawnHeight = view.height * camera.scale
  // The badges sit on the top-right corner and the glow spreads past the
  // border, so the margin is generous rather than exact.
  if (!onScreen(centreX, centreY, drawnWidth / 2 + 24, drawnHeight / 2 + 24)) return

  const node = view.node
  const state: 0 | 1 | 2 = states.selected === name ? 2 : states.hovered === name ? 1 : 0
  const dim = states.path
    ? !states.path.has(name)
    : Boolean(focus) && focus !== name && !(near?.has(name) ?? false)

  const card = {
    name,
    tech: view.tech,
    // The colour the map is currently showing, which is the real health unless
    // the reader asked for change instead. The badge in the panel still shows
    // the real one; a card and a badge disagreeing is the point of the mode.
    health: view.shown,
    metrics: {
      rate: formatRate(node.calls_per_sec),
      errors: formatPercent(node.error_rate),
      failing: node.errors > 0,
      latency: formatDurationNs(node.latency.p99_ns),
    },
    x: centreX,
    y: centreY,
    width: drawnWidth,
    height: drawnHeight,
    state,
    dim,
    load: model.maxNodeCalls > 0 ? node.calls / model.maxNodeCalls : 0,
  }

  drawNodeCard(ctx, ink, card)

  // After the card, so a badge is never under the body it belongs to, and for
  // every zoom: a service being paged about has to stay visible at the scale
  // where the graph no longer fits its names, which is the scale an incident
  // starts at.
  const mark = marks?.get(name)
  if (mark) drawBadges(ctx, ink, mark, card, nodeDetail(card.width, state > 0))
}

/*
 * The arrowhead at the callee's end.
 *
 * The flow animation in the GL layer already says which way the calls go, but
 * only while it is moving — a screenshot of the map, or a reader who has
 * turned motion off, has nothing. The head is the static half of the same
 * statement, and it sits at the border of the target card because that is
 * where the reader's eye is already going.
 */
function drawArrowhead(
  ctx: CanvasRenderingContext2D,
  ink: CardInk,
  arrow: Arrow,
  toScreenX: (x: number) => number,
  toScreenY: (y: number) => number,
  scale: number,
  onScreen: (x: number, y: number, halfWidth: number, halfHeight: number) => boolean,
): void {
  const ax = toScreenX(arrow.ax)
  const ay = toScreenY(arrow.ay)
  const bx = toScreenX(arrow.bx)
  const by = toScreenY(arrow.by)

  // The head is the only part of an edge this layer draws, so only the head's
  // own position decides whether it is worth drawing.
  if (!onScreen(bx, by, 12, 12)) return

  const dx = bx - ax
  const dy = by - ay
  const length = Math.hypot(dx, dy)
  // Nothing to point along, and nothing worth pointing at: two cards this
  // close are overlapping and the head would land inside one of them.
  if (length < 12) return

  const size = clamp(7 * scale, 4, 9)
  const ux = dx / length
  const uy = dy / length

  ctx.save()
  ctx.globalAlpha = arrow.related ? 0.9 : 0.18
  ctx.fillStyle =
    arrow.health === 'ok' || arrow.health === 'idle' ? ink.fgFaint : ink.health[arrow.health]
  ctx.beginPath()
  ctx.moveTo(bx, by)
  ctx.lineTo(bx - ux * size - uy * size * 0.5, by - uy * size + ux * size * 0.5)
  ctx.lineTo(bx - ux * size + uy * size * 0.5, by - uy * size - ux * size * 0.5)
  ctx.closePath()
  ctx.fill()
  ctx.restore()
}
