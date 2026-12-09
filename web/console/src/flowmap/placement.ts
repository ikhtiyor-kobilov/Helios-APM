import type { TopologyEdge } from '../lib/api'
import { CENTER_Y, NODE_W, radiusOf } from './layout'
import type { PlacedEdge, PlacedNode } from './layout'
import { bezier } from './particles'

/*
 * Where each line's label goes, so that no two labels and no label and tier
 * sit on top of each other.
 *
 * A label belongs somewhere on its own line, and the middle is where the eye
 * looks first. When the middle is taken — by a tier the line passes over, or
 * by the label of a line that crosses it there — the label slides along the
 * line to the nearest free spot, alternating either side of the middle. If
 * the whole line is crowded it takes the spot it overlaps least. Greedy, in
 * order of traffic, so the busiest line keeps the middle.
 *
 * Screen pixels throughout: labels are drawn at a fixed size whatever the
 * zoom, while tiers scale with it. Pure, so it is tested without a DOM.
 */

export interface Box {
  x: number
  y: number
  w: number
  h: number
}

export interface LabelSize {
  w: number
  h: number
}

const SLIDES = [0.5, 0.4, 0.6, 0.32, 0.68, 0.24, 0.76, 0.16, 0.84]
/** Breathing room around every box, so two labels never touch. */
const MARGIN = 3
/** Clear space around a tier's ring, in screen pixels: a label's halo and
 *  the technology badge on the ring reach past the circle itself. */
const RING_CLEAR = 6

function overlap(a: Box, b: Box): number {
  const w = Math.min(a.x + a.w, b.x + b.w) - Math.max(a.x, b.x) + MARGIN
  const h = Math.min(a.y + a.h, b.y + b.h) - Math.max(a.y, b.y) + MARGIN
  return w > 0 && h > 0 ? w * h : 0
}

/** The screen box a tier and its name under it take up. */
function nodeBox(p: PlacedNode, view: { x: number; y: number; k: number }): Box {
  const r = radiusOf(p.node)
  const cx = view.x + (p.x + NODE_W / 2) * view.k
  const cy = view.y + (p.y + CENTER_Y) * view.k
  // The name under the circle stops shrinking at 0.9 of its size (labels.tsx),
  // so below that zoom it covers more of the screen than the circle does.
  const text = Math.max(view.k, 0.9)
  const half = Math.max(r * view.k, 62 * text) + RING_CLEAR
  const top = cy - r * view.k - RING_CLEAR
  return { x: cx - half, y: top, w: half * 2, h: r * 2 * view.k + 30 * text + RING_CLEAR }
}

export function placeEdgeLabels(
  edges: readonly PlacedEdge[],
  nodes: readonly PlacedNode[],
  view: { x: number; y: number; k: number },
  sizeOf: (edge: TopologyEdge) => LabelSize,
): Map<PlacedEdge, { x: number; y: number }> {
  const obstacles: Box[] = nodes.map((p) => nodeBox(p, view))
  const out = new Map<PlacedEdge, { x: number; y: number }>()
  const order = [...edges].sort((a, b) => b.edge.calls - a.edge.calls)
  for (const placed of order) {
    const size = sizeOf(placed.edge)
    let best: { x: number; y: number; cost: number } | null = null
    search: for (const t of SLIDES) {
      const [wx, wy] = bezier(placed.curve, t)
      // On the line first; then just above or below it, which still reads as
      // the line's own label and frees a crossing where two meet.
      for (const shift of [0, -0.62, 0.62]) {
        const x = view.x + wx * view.k
        const y = view.y + wy * view.k + shift * size.h
        const box = { x: x - size.w / 2, y: y - size.h / 2, w: size.w, h: size.h }
        let cost = 0
        for (const o of obstacles) cost += overlap(box, o)
        // A small price for leaving the middle, and for leaving the line, so
        // of two free spots the nearer one wins.
        cost += Math.abs(t - 0.5) * 2 + Math.abs(shift) * 0.4
        if (!best || cost < best.cost) best = { x, y, cost }
        if (cost < 1) break search
      }
    }
    out.set(placed, { x: best!.x, y: best!.y })
    obstacles.push({ x: best!.x - size.w / 2, y: best!.y - size.h / 2, w: size.w, h: size.h })
  }
  return out
}
