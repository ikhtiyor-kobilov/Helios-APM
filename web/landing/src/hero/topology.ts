/*
 * The graph the hero draws.
 *
 * It is the demo storefront, not an invented one: the same six services and
 * two stores `make demo` starts, wired the way `demo/services/topology.go`
 * wires them. A marketing page that draws a fictional architecture teaches the
 * reader a shape they will never see again, and the first thing anyone does
 * after installing this is run the demo.
 *
 * Positions are hand-placed in a unit square rather than force-directed. The
 * console settles its map because the graph there is whatever arrived; here it
 * is fixed, and a designed layout reads better than a simulated one that has
 * to be re-tuned every time a node moves.
 */

export type HeroNodeKind = 'service' | 'infrastructure'

export interface HeroNode {
  id: string
  kind: HeroNodeKind
  /** Position in the unit square: x left to right, y top to bottom. */
  x: number
  y: number
  /** Drawn weight, 0..1: how much traffic the node carries relative to the
   *  busiest one. */
  scale: number
}

export interface HeroEdge {
  from: string
  to: string
  /** Share of the traffic on this edge, 0..1. Drives both how thick it is and
   *  how many spans travel it. */
  weight: number
  /** Share of the spans on this edge that fail. payment is the one that hurts,
   *  which is the story the page then tells in words. */
  errorRate: number
}

export interface HeroGraph {
  nodes: HeroNode[]
  edges: HeroEdge[]
}

export const HERO_GRAPH: HeroGraph = {
  nodes: [
    { id: 'edge-gateway', kind: 'service', x: 0.06, y: 0.5, scale: 1 },
    { id: 'auth', kind: 'service', x: 0.34, y: 0.15, scale: 0.62 },
    { id: 'checkout', kind: 'service', x: 0.35, y: 0.62, scale: 0.92 },
    { id: 'inventory', kind: 'service', x: 0.63, y: 0.36, scale: 0.55 },
    { id: 'payment', kind: 'service', x: 0.64, y: 0.68, scale: 0.6 },
    { id: 'notification', kind: 'service', x: 0.62, y: 0.94, scale: 0.34 },
    { id: 'redis', kind: 'infrastructure', x: 0.92, y: 0.14, scale: 0.4 },
    { id: 'postgres', kind: 'infrastructure', x: 0.93, y: 0.52, scale: 0.5 },
  ],
  edges: [
    { from: 'edge-gateway', to: 'auth', weight: 0.55, errorRate: 0 },
    { from: 'edge-gateway', to: 'checkout', weight: 1, errorRate: 0.01 },
    { from: 'checkout', to: 'inventory', weight: 0.7, errorRate: 0 },
    { from: 'checkout', to: 'payment', weight: 0.72, errorRate: 0.22 },
    { from: 'checkout', to: 'notification', weight: 0.36, errorRate: 0 },
    { from: 'auth', to: 'redis', weight: 0.5, errorRate: 0 },
    { from: 'inventory', to: 'postgres', weight: 0.62, errorRate: 0 },
    { from: 'payment', to: 'postgres', weight: 0.58, errorRate: 0.04 },
  ],
}

/** Looks a node up by name, throwing rather than returning undefined: an edge
 *  that names a node the graph does not have is a typo in this file, and the
 *  page should fail loudly in the one place it can be fixed. */
export function nodeById(graph: HeroGraph, id: string): HeroNode {
  const node = graph.nodes.find((candidate) => candidate.id === id)
  if (!node) throw new Error(`hero: no node named ${id}`)
  return node
}

export interface Viewport {
  width: number
  height: number
  /** Fraction of the shorter side kept clear on every edge, so a node's glow
   *  is never cut off by the canvas. */
  inset: number
}

export interface Point {
  x: number
  y: number
}

/** Maps the unit square onto the canvas in device pixels.
 *
 *  The square is stretched rather than fitted: the hero is a wide band on a
 *  desktop and a short one on a phone, and letterboxing a graph inside it
 *  would waste the width the layout was drawn for. */
export function project(node: Point, view: Viewport): Point {
  const pad = Math.min(view.width, view.height) * view.inset
  return {
    x: pad + node.x * (view.width - pad * 2),
    y: pad + node.y * (view.height - pad * 2),
  }
}

/** The point a span has reached along its edge. */
export function along(from: Point, to: Point, t: number): Point {
  return { x: from.x + (to.x - from.x) * t, y: from.y + (to.y - from.y) * t }
}
