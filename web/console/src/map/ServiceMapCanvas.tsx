import { useCallback, useEffect, useRef, useState } from 'react'

import { HEALTH_RGB, edgeHealthOf } from '../lib/health'
import { MapRenderer } from './renderer'
import type { Camera, MapEdgeView, MapNodeView } from './renderer'
import { SETTLED_ENERGY } from './layout'
import { edgeWidthFor } from './scene'
import type { MapModel } from './scene'
import { mapKeyAction } from './keys'
import { HEALTH_KEY } from '../lib/health'
import { useT } from '../i18n/I18nProvider'
import { formatCount, formatPercent } from '../lib/format'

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
}

const MIN_SCALE = 0.18
const MAX_SCALE = 3.2

export function ServiceMapCanvas({ model, selected, onSelect, fitToken = 0, marks }: Props) {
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

      const edges: MapEdgeView[] = []
      for (const edge of model.edges) {
        const from = model.layout.get(edge.client)
        const to = model.layout.get(edge.server)
        if (!from || !to) continue

        const related = !focus || edge.client === focus || edge.server === focus
        // Graded, not "any errors at all". An edge losing one call in ten
        // thousand and one losing a third of them were the same shade of red,
        // which made the colour worth nothing on a map with any noise on it.
        const health = edgeHealthOf(edge)
        const color = health === 'ok' || health === 'idle' ? EDGE_COLOR : HEALTH_RGB[health]
        edges.push({
          ax: from.x,
          ay: from.y,
          bx: to.x,
          by: to.y,
          width: edgeWidthFor(edge.calls, model.maxEdgeCalls),
          color,
          alpha: related ? 0.85 : 0.16,
        })
      }

      const nodes: MapNodeView[] = []
      for (const name of model.order) {
        const view = model.nodes.get(name)
        const placed = model.layout.get(name)
        if (!view || !placed) continue

        const state: 0 | 1 | 2 =
          selectedRef.current === name ? 2 : hoverRef.current === name ? 1 : 0
        const dimmed = focus && name !== focus && !(near?.has(name) ?? false)
        nodes.push({
          id: name,
          x: placed.x,
          y: placed.y,
          radius: view.radius,
          color: view.color,
          state,
          dim: dimmed ? 1 : 0,
        })
      }

      renderer.draw({
        nodes,
        edges,
        camera,
        time: (performance.now() - started) / 1000,
      })

      if (labels) drawLabels(labels, labelCanvas, model, camera, focus, near, marksRef.current)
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
    const hit = model.layout.hit(world.x, world.y)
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
    const hit = model.layout.hit(world.x, world.y)
    const id = hit?.id ?? null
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

function clamp(value: number, low: number, high: number): number {
  return value < low ? low : value > high ? high : value
}

function localPoint(event: { clientX: number; clientY: number; currentTarget: Element }) {
  const box = event.currentTarget.getBoundingClientRect()
  return { x: event.clientX - box.left, y: event.clientY - box.top }
}

/*
 * A 2D canvas takes colour strings, not custom properties, so the label ink is
 * read out of the stylesheet once and cached. Hard-coding it here is what this
 * replaces: the map's labels were the one part of the console a palette change
 * could not reach, and they had drifted a shade off the surrounding text.
 *
 * Cached rather than read per frame: getComputedStyle forces style resolution,
 * and this runs inside the draw loop. The tokens are static — the console is
 * dark only, by design — so one read is the whole story.
 */
let inkCache: Ink | null = null

interface Ink {
  bright: string
  normal: string
  dimmed: string
  shadow: string
  font: string
  severity: Record<'info' | 'warning' | 'critical', string>
}

function palette(): Ink {
  if (inkCache) return inkCache
  const style = getComputedStyle(document.documentElement)
  const token = (name: string, fallback: string) => style.getPropertyValue(name).trim() || fallback
  inkCache = {
    bright: token('--fg', '#e8ebf2'),
    normal: token('--fg-muted', '#98a1b6'),
    // The dimmed state is the muted ink at low alpha rather than a token of
    // its own: it has to sit over whatever the node behind it is painted.
    dimmed: `color-mix(in srgb, ${token('--fg-muted', '#98a1b6')} 30%, transparent)`,
    shadow: token('--bg-void', '#07090d'),
    font: token('--font-sans', 'ui-sans-serif, system-ui, sans-serif'),
    severity: {
      critical: token('--crit', '#f43f5e'),
      warning: token('--warn', '#fbbf24'),
      info: token('--plasma-500', '#38bdf8'),
    },
  }
  return inkCache
}

/** Labels are 2D canvas over the GL canvas: a glyph atlas would buy nothing at
 *  a few dozen names, and this way the text is the browser's own hinting. */
function drawLabels(
  ctx: CanvasRenderingContext2D,
  canvas: HTMLCanvasElement,
  model: MapModel,
  camera: Camera,
  focus: string | null | undefined,
  near: Set<string> | undefined,
  marks: Map<string, NodeMark> | undefined,
): void {
  const ratio = Math.min(window.devicePixelRatio || 1, 2)
  ctx.setTransform(ratio, 0, 0, ratio, 0, 0)
  ctx.clearRect(0, 0, canvas.width, canvas.height)
  ctx.textAlign = 'center'
  ctx.textBaseline = 'top'

  for (const name of model.order) {
    const view = model.nodes.get(name)
    const placed = model.layout.get(name)
    if (!view || !placed) continue

    const screenRadius = view.radius * camera.scale
    const emphasised = focus === name
    const centreX = placed.x * camera.scale + camera.x
    const centreY = placed.y * camera.scale + camera.y
    const dimmed = focus && !emphasised && !(near?.has(name) ?? false)
    const ink = palette()

    // The marks are drawn before the label's early exit: a service being paged
    // about must stay visible at the zoom where the graph no longer fits its
    // names, which is the zoom an incident starts at.
    const mark = marks?.get(name)
    if (mark) drawMark(ctx, ink, mark, centreX, centreY, screenRadius, dimmed ? 0.3 : 1)

    // Below this the label would overlap its neighbours into noise; the
    // focused node keeps its name at any zoom.
    if (screenRadius < 11 && !emphasised) continue

    const x = centreX
    const y = centreY + screenRadius + 7

    ctx.font = `${emphasised ? '600 ' : ''}12px ${ink.font}`
    ctx.fillStyle = dimmed ? ink.dimmed : emphasised ? ink.bright : ink.normal
    // A shadow rather than a plate: a filled box behind every label turns a
    // dense graph into a wall of rectangles.
    ctx.shadowColor = ink.shadow
    ctx.shadowBlur = 6
    ctx.fillText(name, x, y)
    ctx.shadowBlur = 0
  }
}

/*
 * A ring for "somebody is being paged about this", a triangle for "this was
 * deployed during the window you are looking at".
 *
 * Both are outside the node rather than inside it: the fill is the health
 * colour, and a badge painted over it would be a second thing competing to say
 * what the node's state is.
 */
function drawMark(
  ctx: CanvasRenderingContext2D,
  ink: Ink,
  mark: NodeMark,
  x: number,
  y: number,
  radius: number,
  alpha: number,
): void {
  ctx.save()
  ctx.globalAlpha = alpha

  if (mark.severity) {
    ctx.beginPath()
    ctx.arc(x, y, radius + 4, 0, Math.PI * 2)
    ctx.strokeStyle = ink.severity[mark.severity]
    ctx.lineWidth = 2
    ctx.stroke()
  }

  if (mark.deployed) {
    // Top-right, where a badge is looked for, and at a fixed size: a deploy is
    // not more important on a busier service.
    const size = 5
    const cx = x + radius * 0.78
    const cy = y - radius * 0.78
    ctx.beginPath()
    ctx.moveTo(cx, cy - size)
    ctx.lineTo(cx + size, cy + size * 0.8)
    ctx.lineTo(cx - size, cy + size * 0.8)
    ctx.closePath()
    ctx.fillStyle = ink.bright
    ctx.strokeStyle = ink.shadow
    ctx.lineWidth = 1.5
    ctx.stroke()
    ctx.fill()
  }

  ctx.restore()
}
