/*
 * Turning a topology response into something drawable.
 *
 * A node is a card, not a circle. A circle can carry one fact — its colour —
 * and the map was spending a whole screen to say "these forty names exist and
 * one of them is red". The card carries what somebody actually asks about a
 * node in the first two seconds: what it is, what it is called, how much it is
 * being asked to do, how much of that is failing, and how long it takes. Those
 * five fit; a sixth does not, and everything else belongs in the panel.
 *
 * Sizes are square-rooted against the busiest node rather than scaled
 * linearly: a service handling a thousand times the traffic of another is
 * common, and a linear map of that turns every small service into a dot too
 * small to hit. The card range is deliberately narrow — the text inside has to
 * stay legible at the small end, so volume is a hint here and the edge widths
 * are where it is really said.
 */

import type { Topology, TopologyEdge, TopologyNode } from '../lib/api'
import { HEALTH_RGB, healthOf } from '../lib/health'
import type { Health } from '../lib/health'
import { changeHealthOf } from './filters'
import { ForceLayout } from './layout'
import type { ForceEdge, ForceNode } from './layout'
import { identify } from './technology'
import type { Technology } from './technology'

/** The card, in world units. The range between the two ends is narrow on
 *  purpose: below the small end the three numbers inside stop being readable,
 *  and a node nobody can read is worse than a node that understates its
 *  traffic. */
export const CARD = {
  minWidth: 150,
  maxWidth: 196,
  minHeight: 58,
  maxHeight: 70,
  /** Infrastructure sits a size below a service carrying the same traffic: a
   *  database is context for the call, not the thing being diagnosed. */
  infraScale: 0.86,
} as const

export interface CardSize {
  width: number
  height: number
  /** The circle that contains the card. The layout is written in radii, and
   *  two cards that do not overlap as circles cannot overlap as rectangles. */
  radius: number
}

export function cardFor(calls: number, maxCalls: number, kind: string): CardSize {
  const share = Math.sqrt(Math.max(calls, 0) / Math.max(maxCalls, 1))
  const scale = kind === 'infrastructure' ? CARD.infraScale : 1
  const width = (CARD.minWidth + (CARD.maxWidth - CARD.minWidth) * share) * scale
  const height = (CARD.minHeight + (CARD.maxHeight - CARD.minHeight) * share) * scale
  return { width, height, radius: Math.hypot(width, height) / 2 }
}

export const MIN_NODE_RADIUS = Math.hypot(CARD.minWidth, CARD.minHeight) / 2
export const MAX_NODE_RADIUS = Math.hypot(CARD.maxWidth, CARD.maxHeight) / 2

/** What the node's colour is saying. `health` is how it is; `change` is how
 *  much worse it is than the window before, which is what finds the service
 *  that has just started failing rather than the one that always does. */
export type ColorMode = 'health' | 'change'

export interface MapNode {
  node: TopologyNode
  /** Always the real health, whatever the colour is showing: the badge in the
   *  detail panel must not change meaning with a dropdown on the map. */
  health: Health
  /** What the colour is currently showing, which is the real health unless the
   *  reader asked for change instead. */
  shown: Health
  radius: number
  width: number
  height: number
  /** What the node is: the icon, the monogram and the product's own name. */
  tech: Technology
  color: [number, number, number]
}

export interface MapModel {
  layout: ForceLayout
  nodes: Map<string, MapNode>
  order: string[]
  edges: TopologyEdge[]
  /** Neighbours of each node, for the focus dimming and the detail panel. */
  neighbours: Map<string, Set<string>>
  maxEdgeCalls: number
  /** The busiest node's call count, which is what the load bar along the
   *  bottom of each card is a share of. */
  maxNodeCalls: number
}

export function buildModel(topology: Topology, mode: ColorMode = 'health'): MapModel {
  const maxCalls = Math.max(1, ...topology.nodes.map((node) => node.calls))
  const maxEdgeCalls = Math.max(1, ...topology.edges.map((edge) => edge.calls))

  const nodes = new Map<string, MapNode>()
  const forceNodes: ForceNode[] = []

  for (const node of topology.nodes) {
    const health = healthOf(node)
    const card = cardFor(node.calls, maxCalls, node.kind)
    const shown = mode === 'change' ? changeHealthOf(node) : health
    nodes.set(node.name, {
      node,
      health,
      shown,
      radius: card.radius,
      width: card.width,
      height: card.height,
      tech: identify(node),
      color: HEALTH_RGB[shown],
    })
    forceNodes.push({ id: node.name, radius: card.radius })
  }

  const neighbours = new Map<string, Set<string>>()
  const forceEdges: ForceEdge[] = []

  for (const edge of topology.edges) {
    forceEdges.push({
      source: edge.client,
      target: edge.server,
      weight: edge.calls / maxEdgeCalls,
    })
    link(neighbours, edge.client, edge.server)
    link(neighbours, edge.server, edge.client)
  }

  return {
    layout: new ForceLayout(forceNodes, forceEdges),
    nodes,
    order: topology.nodes.map((node) => node.name),
    edges: topology.edges,
    neighbours,
    maxEdgeCalls,
    maxNodeCalls: maxCalls,
  }
}

/** World radius for a node — the circle its card fits inside, which is what
 *  the layout keeps apart. */
export function radiusFor(calls: number, maxCalls: number, kind: string): number {
  return cardFor(calls, maxCalls, kind).radius
}

/** The node under a world-space point, tested against the card rather than
 *  against the circle the layout uses.
 *
 *  The two differ by a lot at a card's corners, and the gap is what made the
 *  map select a node from a finger's width of empty space beside it. Nearest
 *  centre wins where cards overlap, which they can while the layout settles. */
export function hitCard(model: MapModel, x: number, y: number, slack = 2): string | null {
  let best: string | null = null
  let bestDistance = Infinity

  for (const name of model.order) {
    const view = model.nodes.get(name)
    const placed = model.layout.get(name)
    if (!view || !placed) continue

    const dx = Math.abs(x - placed.x)
    const dy = Math.abs(y - placed.y)
    if (dx > view.width / 2 + slack || dy > view.height / 2 + slack) continue

    const distance = Math.hypot(dx, dy)
    if (distance < bestDistance) {
      best = name
      bestDistance = distance
    }
  }
  return best
}

/** Screen-space width for an edge, in CSS pixels. */
export function edgeWidthFor(calls: number, maxEdgeCalls: number): number {
  const share = Math.sqrt(Math.max(calls, 0) / Math.max(maxEdgeCalls, 1))
  return 1.1 + share * 5
}

function link(map: Map<string, Set<string>>, from: string, to: string): void {
  const existing = map.get(from)
  if (existing) existing.add(to)
  else map.set(from, new Set([to]))
}

/*
 * Where an edge should start and stop.
 *
 * Centre to centre was right while a node was a disc: the line vanished under
 * a circle and came out the other side, and nobody could tell. A card is
 * opaque and much larger, so a centre-to-centre line spends most of its length
 * hidden under the two things it is connecting and the arrow at the end of it
 * lands somewhere behind a service's name.
 *
 * So each end is pulled back to the border of its own card. The result is a
 * line between two boxes, which is what a reader is already expecting, and it
 * leaves room at the target end for an arrowhead that is actually visible.
 */
export function exitPoint(
  centreX: number,
  centreY: number,
  halfWidth: number,
  halfHeight: number,
  towardX: number,
  towardY: number,
  padding = 0,
): { x: number; y: number } {
  const dx = towardX - centreX
  const dy = towardY - centreY
  // Two nodes at the same point have no direction to leave along. Returning
  // the centre is honest: there is no edge to draw yet, and the layout will
  // separate them within a frame or two.
  if (dx === 0 && dy === 0) return { x: centreX, y: centreY }

  const hx = halfWidth + padding
  const hy = halfHeight + padding
  const scaleX = dx === 0 ? Infinity : hx / Math.abs(dx)
  const scaleY = dy === 0 ? Infinity : hy / Math.abs(dy)
  // The nearer of the two walls is the one the ray actually leaves through.
  const t = Math.min(scaleX, scaleY)

  return { x: centreX + dx * t, y: centreY + dy * t }
}

/** Both ends of one edge, trimmed to the cards at either end. */
export function edgeEndpoints(
  from: { x: number; y: number; width: number; height: number },
  to: { x: number; y: number; width: number; height: number },
  padding = 4,
): { ax: number; ay: number; bx: number; by: number } {
  const a = exitPoint(from.x, from.y, from.width / 2, from.height / 2, to.x, to.y, padding)
  const b = exitPoint(to.x, to.y, to.width / 2, to.height / 2, from.x, from.y, padding)
  return { ax: a.x, ay: a.y, bx: b.x, by: b.y }
}
