/*
 * Turning the graph and the span field into things the renderer can draw.
 *
 * Kept apart from both: the renderer knows about buffers and nothing about
 * services, the simulation knows about progress along an edge and nothing
 * about pixels, and this is the one file that has to agree with the design
 * system. It is also the only part of the hero a test can look at without a
 * GPU.
 */

import type { DiscView, EdgeView } from './renderer'
import type { Span } from './spans'
import { along, nodeById, project } from './topology'
import type { HeroGraph, HeroNode, Point, Viewport } from './topology'

/** The palette, as the shaders want it: linear-ish 0..1 triples of the same
 *  tokens the console uses, so the two products are visibly one product. */
export const COLORS = {
  /** --solar-500, the accent the product is named for. */
  service: [0.96, 0.65, 0.14] as [number, number, number],
  /** --plasma-300: a store is not a service and should not compete with one. */
  infrastructure: [0.49, 0.83, 0.99] as [number, number, number],
  /** --plasma-500 for a healthy call in flight. */
  span: [0.22, 0.74, 0.97] as [number, number, number],
  /** --crit. */
  error: [0.96, 0.25, 0.37] as [number, number, number],
  edge: [0.24, 0.42, 0.62] as [number, number, number],
}

export interface LaidOutNode {
  node: HeroNode
  point: Point
  radius: number
}

export interface HeroLayout {
  nodes: LaidOutNode[]
  /** One entry per graph edge, in graph order, so a span's edge index still
   *  points at the right pair of ends. */
  ends: { from: Point; to: Point }[]
  edges: EdgeView[]
}

/** Places the graph in the canvas. Device pixels throughout. */
export function layout(graph: HeroGraph, view: Viewport): HeroLayout {
  const unit = Math.min(view.width, view.height)

  const nodes = graph.nodes.map((node) => ({
    node,
    point: project(node, view),
    radius: unit * (0.028 + 0.03 * node.scale),
  }))

  const ends = graph.edges.map((edge) => ({
    from: project(nodeById(graph, edge.from), view),
    to: project(nodeById(graph, edge.to), view),
  }))

  const edges = graph.edges.map((edge, index) => ({
    ax: ends[index]!.from.x,
    ay: ends[index]!.from.y,
    bx: ends[index]!.to.x,
    by: ends[index]!.to.y,
    width: unit * 0.0035 * (0.6 + edge.weight),
    color: COLORS.edge,
    // A failing edge is drawn a little hotter even before a span fails on it,
    // because the eye finds the red before it finds the particles.
    alpha: 0.5 + edge.errorRate * 0.5,
  }))

  return { nodes, ends, edges }
}

/** Everything the disc pass draws this frame: the nodes, then the spans over
 *  them. `time` is seconds since the hero started. */
export function discs(placed: HeroLayout, spans: readonly Span[], time: number): DiscView[] {
  const out: DiscView[] = []

  for (const { node, point, radius } of placed.nodes) {
    // Breathing, at a rate proportional to what the node carries: the rhythm
    // of the picture is the rhythm of the traffic, which is the whole idea
    // behind the console's map as well.
    const pulse = 0.5 + 0.5 * Math.sin(time * (0.7 + node.scale * 1.6) * Math.PI)

    out.push({
      x: point.x,
      y: point.y,
      radius: radius * (1 + pulse * 0.06),
      color: node.kind === 'service' ? COLORS.service : COLORS.infrastructure,
      alpha: 0.55 + pulse * 0.12,
      core: 1,
    })
  }

  const unit = placed.nodes[0]?.radius ?? 10
  for (const span of spans) {
    const ends = placed.ends[span.edge]
    if (!ends) continue

    const point = along(ends.from, ends.to, span.t)
    // A failed call swells as it fades: the same shockwave the console draws
    // when an error spike propagates, at the scale of one request.
    const swell = span.error ? 1 + (1 - span.fade) * 1.6 : 1

    out.push({
      x: point.x,
      y: point.y,
      radius: unit * 0.2 * swell,
      color: span.error ? COLORS.error : COLORS.span,
      alpha: span.error ? span.fade : 0.85,
      core: 0,
    })
  }

  return out
}
