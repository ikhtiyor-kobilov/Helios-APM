/*
 * Mounting the hero: the canvas, the loop, and the labels over it.
 *
 * The page works without any of this. If WebGL2 is missing the canvas is
 * marked as a fallback and CSS paints a still background instead, because a
 * marketing page that renders nothing on an old browser has failed at the one
 * job it has.
 *
 * The loop stops when the tab is hidden and when the hero scrolls out of
 * view. A landing page that keeps a GPU busy behind the reader's other tabs
 * would be a poor advertisement for a tool that talks about resource cost.
 */

import { prefersReducedMotion } from '../reveal'
import { discs, layout } from './geometry'
import { HeroRenderer } from './renderer'
import type { DiscView, EdgeView } from './renderer'
import { SpanFlow } from './spans'
import { HERO_GRAPH } from './topology'
import type { HeroGraph } from './topology'

/** What the hero needs from a renderer. Named separately so the loop can be
 *  tested without a GPU, which jsdom does not have. */
export interface Renderer {
  resize(width: number, height: number): void
  setEdges(edges: readonly EdgeView[]): void
  draw(discs: readonly DiscView[], time: number): void
  dispose(): void
}

export interface HeroOptions {
  graph?: HeroGraph
  /** Retina is worth it; a 3x phone panel is not, for a decorative field. */
  maxPixelRatio?: number
  reducedMotion?: boolean
  createRenderer?: (canvas: HTMLCanvasElement) => Renderer | null
}

export interface HeroHandle {
  stop(): void
}

/** Fraction of the shorter side left clear around the graph. */
const INSET = 0.08

/** How long the field is simulated before the first frame, so the hero opens
 *  with traffic already in flight rather than with an empty graph. */
const PRIME_SECONDS = 6

/** Used when the canvas has not been laid out yet — a headless run, or the
 *  first frame before CSS has applied. */
const FALLBACK_SIZE = { width: 960, height: 420 }

export function mountHero(
  canvas: HTMLCanvasElement,
  labelLayer?: HTMLElement | null,
  options: HeroOptions = {},
): HeroHandle | null {
  const graph = options.graph ?? HERO_GRAPH
  const create = options.createRenderer ?? ((element) => HeroRenderer.create(element))
  const renderer = create(canvas)

  if (!renderer) {
    // Read by CSS, which then paints the still version of this picture.
    canvas.dataset.fallback = 'true'
    return null
  }

  const reduced = options.reducedMotion ?? prefersReducedMotion()
  const maxRatio = options.maxPixelRatio ?? 2
  const flow = new SpanFlow(graph.edges)
  const labels = labelLayer ? placeLabels(labelLayer, graph) : new Map<string, HTMLElement>()

  let placed = layout(graph, viewOf(canvas, 1))
  let ratio = 1
  let frame = 0
  let last = 0
  let elapsed = 0
  let running = false

  const resize = () => {
    ratio = Math.min(globalThis.devicePixelRatio || 1, maxRatio)
    const view = viewOf(canvas, ratio)

    renderer.resize(view.width, view.height)
    placed = layout(graph, view)
    renderer.setEdges(placed.edges)

    // Labels live in CSS pixels; everything else is device pixels.
    for (const { node, point, radius } of placed.nodes) {
      const label = labels.get(node.id)
      if (!label) continue
      label.style.left = `${point.x / ratio}px`
      label.style.top = `${(point.y + radius) / ratio}px`
    }

    if (!running) renderer.draw(discs(placed, flow.spans, elapsed), elapsed)
  }

  const tick = (now: number) => {
    if (!running) return
    const dt = last === 0 ? 1 / 60 : Math.max(0, (now - last) / 1000)
    last = now
    elapsed += dt

    flow.step(dt)
    renderer.draw(discs(placed, flow.spans, elapsed), elapsed)
    frame = requestAnimationFrame(tick)
  }

  const start = () => {
    if (running || reduced) return
    running = true
    // Zeroed so the first frame after a pause charges one frame of time
    // rather than the whole pause.
    last = 0
    frame = requestAnimationFrame(tick)
  }

  const pause = () => {
    if (!running) return
    running = false
    cancelAnimationFrame(frame)
  }

  // Prime the field either way: a still hero of an empty graph says nothing.
  for (let step = 0; step < PRIME_SECONDS * 30; step++) flow.step(1 / 30)
  elapsed = PRIME_SECONDS
  resize()

  const observers: (() => void)[] = []

  if (typeof ResizeObserver !== 'undefined') {
    const observer = new ResizeObserver(() => resize())
    observer.observe(canvas)
    observers.push(() => observer.disconnect())
  } else {
    globalThis.addEventListener?.('resize', resize)
    observers.push(() => globalThis.removeEventListener?.('resize', resize))
  }

  if (!reduced) {
    const onVisibility = () => (document.hidden ? pause() : start())
    document.addEventListener('visibilitychange', onVisibility)
    observers.push(() => document.removeEventListener('visibilitychange', onVisibility))

    if (typeof IntersectionObserver !== 'undefined') {
      const observer = new IntersectionObserver(
        (entries) => {
          for (const entry of entries) (entry.isIntersecting ? start : pause)()
        },
        { threshold: 0 },
      )
      observer.observe(canvas)
      observers.push(() => observer.disconnect())
    } else {
      start()
    }
  }

  return {
    stop() {
      pause()
      for (const off of observers) off()
      labels.forEach((label) => label.remove())
      renderer.dispose()
    },
  }
}

function viewOf(canvas: HTMLCanvasElement, ratio: number) {
  const width = canvas.clientWidth || canvas.parentElement?.clientWidth || FALLBACK_SIZE.width
  const height = canvas.clientHeight || canvas.parentElement?.clientHeight || FALLBACK_SIZE.height
  return { width: width * ratio, height: height * ratio, inset: INSET }
}

/** Writes one label per node into the layer over the canvas.
 *
 *  DOM rather than pixels: these are the names of real services, and a reader
 *  should be able to select them, search them, and hear them. */
function placeLabels(layer: HTMLElement, graph: HeroGraph): Map<string, HTMLElement> {
  layer.textContent = ''
  const labels = new Map<string, HTMLElement>()

  for (const node of graph.nodes) {
    const label = document.createElement('span')
    label.className = 'hero-label'
    label.dataset.kind = node.kind
    label.textContent = node.id
    layer.append(label)
    labels.set(node.id, label)
  }

  return labels
}
