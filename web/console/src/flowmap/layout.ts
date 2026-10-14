import type { Topology, TopologyEdge, TopologyNode } from '../lib/api'

/*
 * Where each box of the flow map goes.
 *
 * Left to right in the direction requests travel: whatever nobody calls (the
 * front doors) in the first column, what they call in the next, databases and
 * other backends at the far right. That is how an operator reads a request,
 * and how a classic APM draws a flow map — and unlike the force-directed
 * drawing it replaces, it puts every node in the same place on every refresh,
 * so the eye learns the map.
 *
 * A column is the longest path from a front door (cycles broken by a depth-
 * first walk), so a service called both directly and through a second hop
 * sits after both of its callers. Within a column, nodes are ordered by the
 * mean row of what calls them (two barycentre sweeps), which removes most
 * crossings for the shapes a real estate has. Nodes nothing calls and that
 * call nothing are listed under the first column.
 *
 * Pure, so it is tested without a DOM and the component only paints.
 */

/*
 * Each node owns a slot: the tier's circle at the top, centred, and its name
 * and node count under it — the classic APM flow map's anatomy. The slot is
 * what is laid out and hit-tested; the circle is what lines attach to.
 */
export const NODE_W = 144
export const NODE_H = 112
/** The circle's centre, from the slot's top edge. */
export const CENTER_Y = 38
/** A tier is drawn larger than a backend: it is the thing with nodes, a
 *  health ring and code of its own. */
const TIER_R = 27
const BACKEND_R = 21
/** The columns are wide apart because a line between two of them carries a
 *  two-line label (calls a minute over response time), as on a classic APM. */
export const COL_GAP = 112
const ROW_GAP = 14
const PAD = 28

export function radiusOf(node: Pick<TopologyNode, 'kind'>): number {
  return node.kind === 'service' ? TIER_R : BACKEND_R
}

/** The circle's centre in layout coordinates. */
export function centerOf(p: Pick<PlacedNode, 'x' | 'y'>): { x: number; y: number } {
  return { x: p.x + NODE_W / 2, y: p.y + CENTER_Y }
}

export interface PlacedNode {
  node: TopologyNode
  layer: number
  x: number
  y: number
}

export interface PlacedEdge {
  edge: TopologyEdge
  from: PlacedNode
  to: PlacedNode
  /** A call back to the same column or one to its left: drawn as an arc
   *  under the boxes rather than through them. */
  back: boolean
  path: string
  /** The same cubic Bézier as `path`, as numbers: x1 y1, two control
   *  points, x2 y2. The WebGL map moves requests along it. */
  curve: Curve
  /** Where a label sits: the middle of the curve. */
  mid: { x: number; y: number }
}

export type Curve = [number, number, number, number, number, number, number, number]

export interface FlowLayout {
  nodes: PlacedNode[]
  edges: PlacedEdge[]
  width: number
  height: number
}

export function layoutTopology(topology: Pick<Topology, 'nodes' | 'edges'>): FlowLayout {
  const byName = new Map(topology.nodes.map((node) => [node.name, node]))
  const edges = topology.edges.filter((e) => byName.has(e.client) && byName.has(e.server) && e.client !== e.server)

  const out = new Map<string, string[]>()
  const into = new Map<string, string[]>()
  for (const name of byName.keys()) {
    out.set(name, [])
    into.set(name, [])
  }
  for (const edge of edges) {
    out.get(edge.client)!.push(edge.server)
    into.get(edge.server)!.push(edge.client)
  }

  // Break cycles: a depth-first walk from every front door, then from
  // whatever is left, marks the edges that close a loop. Those are ignored
  // when columns are assigned, so A→B→A does not push both off to infinity.
  const state = new Map<string, 0 | 1 | 2>()
  const backEdges = new Set<string>()
  const visit = (name: string) => {
    state.set(name, 1)
    for (const next of out.get(name)!) {
      const s = state.get(next) ?? 0
      if (s === 1) backEdges.add(`${name}>${next}`)
      else if (s === 0) visit(next)
    }
    state.set(name, 2)
  }
  const names = [...byName.keys()].sort()
  for (const name of names) if (into.get(name)!.length === 0) visit(name)
  for (const name of names) if ((state.get(name) ?? 0) === 0) visit(name)

  // Longest path from a front door, over the acyclic edges, in topological
  // order (Kahn).
  const indegree = new Map(names.map((n) => [n, 0]))
  for (const edge of edges) {
    if (!backEdges.has(`${edge.client}>${edge.server}`)) indegree.set(edge.server, indegree.get(edge.server)! + 1)
  }
  const layer = new Map(names.map((n) => [n, 0]))
  const queue = names.filter((n) => indegree.get(n) === 0)
  // An index rather than shift(): shift is linear, and an opened estate
  // can put a thousand nodes through this queue.
  for (let head = 0; head < queue.length; head++) {
    const name = queue[head]!
    for (const next of out.get(name)!) {
      if (backEdges.has(`${name}>${next}`)) continue
      layer.set(next, Math.max(layer.get(next)!, layer.get(name)! + 1))
      indegree.set(next, indegree.get(next)! - 1)
      if (indegree.get(next) === 0) queue.push(next)
    }
  }

  // Backends are the end of the line: pull each to the rightmost column, so
  // the databases form one column rather than being scattered by depth.
  const isBackend = (name: string) =>
    byName.get(name)!.kind !== 'service' && out.get(name)!.length === 0 && into.get(name)!.length > 0
  const deepestService = Math.max(-1, ...names.filter((n) => !isBackend(n)).map((n) => layer.get(n)!))
  for (const name of names) if (isBackend(name)) layer.set(name, deepestService + 1)

  const isolated = names.filter((n) => out.get(n)!.length === 0 && into.get(n)!.length === 0)
  const isolatedSet = new Set(isolated)
  const columns: string[][] = []
  for (const name of names) {
    if (isolatedSet.has(name)) continue
    const l = layer.get(name)!
    ;(columns[l] ??= []).push(name)
  }
  for (let i = 0; i < columns.length; i++) columns[i] ??= []
  if (columns.length === 0) columns.push([])
  // A service nothing talks to is still on the map, under the front doors.
  columns[0]!.push(...isolated)

  // First order: busiest first, so the main path is at the top.
  for (const column of columns) column.sort((a, b) => byName.get(b)!.calls - byName.get(a)!.calls || a.localeCompare(b))

  // Two barycentre sweeps: each column ordered by the mean row of its
  // callers, then by the mean row of what it calls.
  const rowOf = () => {
    const rows = new Map<string, number>()
    columns.forEach((column) => column.forEach((name, row) => rows.set(name, row)))
    return rows
  }
  const sweep = (neighbours: Map<string, string[]>, order: number[]) => {
    for (const index of order) {
      const rows = rowOf()
      const column = columns[index]!
      const weight = new Map(
        column.map((name, row) => {
          const near = neighbours.get(name)!.filter((n) => rows.has(n) && layer.get(n) !== layer.get(name))
          return [name, near.length ? near.reduce((sum, n) => sum + rows.get(n)!, 0) / near.length : row]
        }),
      )
      column.sort((a, b) => weight.get(a)! - weight.get(b)!)
    }
  }
  const forward = columns.map((_, i) => i).slice(1)
  sweep(into, forward)
  sweep(out, [...forward].reverse().map((i) => i - 1))
  sweep(into, forward)

  const tallest = Math.max(1, ...columns.map((column) => column.length))
  const span = tallest * NODE_H + (tallest - 1) * ROW_GAP
  const placed = new Map<string, PlacedNode>()
  columns.forEach((column, index) => {
    const height = column.length * NODE_H + Math.max(0, column.length - 1) * ROW_GAP
    const top = PAD + (span - height) / 2
    column.forEach((name, row) => {
      placed.set(name, {
        node: byName.get(name)!,
        layer: index,
        x: PAD + index * (NODE_W + COL_GAP),
        y: top + row * (NODE_H + ROW_GAP),
      })
    })
  })

  // Forward lines run circle to circle, leaving and arriving level so that a
  // column of them fans rather than crosses. Lines back to an earlier column
  // arc over the top of the slots — under them are the names.
  let highest = PAD
  const placedEdges: PlacedEdge[] = edges.map((edge) => {
    const from = placed.get(edge.client)!
    const to = placed.get(edge.server)!
    const a = centerOf(from)
    const b = centerOf(to)
    const r1 = radiusOf(from.node)
    // The arrowhead's tip stops two pixels short of the circle it points at.
    const r2 = radiusOf(to.node) + 2
    const back = to.layer <= from.layer
    if (!back) {
      const x1 = a.x + r1
      const y1 = a.y
      const x2 = b.x - r2
      const y2 = b.y
      const bend = Math.max(36, (x2 - x1) * 0.42)
      const curve: Curve = [x1, y1, x1 + bend, y1, x2 - bend, y2, x2, y2]
      return { edge, from, to, back, path: pathOf(curve), curve, mid: midOf(curve) }
    }
    const x1 = a.x
    const y1 = a.y - r1
    const x2 = b.x
    const y2 = b.y - r2
    const crest = Math.min(y1, y2) - 34 - Math.abs(x2 - x1) * 0.07
    highest = Math.min(highest, crest - 14)
    const curve: Curve = [x1, y1, x1, crest, x2, crest, x2, y2]
    return { edge, from, to, back, path: pathOf(curve), curve, mid: midOf(curve) }
  })

  // An arc over the top row would leave the drawing: move everything down by
  // as much as it rose.
  const lift = Math.max(0, PAD - highest)
  if (lift > 0) {
    for (const p of placed.values()) p.y += lift
    for (const e of placedEdges) {
      for (let i = 1; i < 8; i += 2) e.curve[i]! += lift
      e.path = pathOf(e.curve)
      e.mid = { x: e.mid.x, y: e.mid.y + lift }
    }
  }
  const lowest = PAD + span + lift

  return {
    nodes: [...placed.values()],
    edges: placedEdges,
    width: PAD * 2 + columns.length * NODE_W + Math.max(0, columns.length - 1) * COL_GAP,
    height: lowest + PAD,
  }
}

/** The nodes and edges one set of services touches: those services, and
 *  everything they call or are called by directly. An application's map is
 *  its own tiers plus the databases and neighbours they talk to. */
function pathOf(c: Curve): string {
  return `M${c[0]},${c[1]} C${c[2]},${c[3]} ${c[4]},${c[5]} ${c[6]},${c[7]}`
}

/** The curve at t = ½: where a line's label sits. */
function midOf(c: Curve): { x: number; y: number } {
  return {
    x: 0.125 * c[0] + 0.375 * c[2] + 0.375 * c[4] + 0.125 * c[6],
    y: 0.125 * c[1] + 0.375 * c[3] + 0.375 * c[5] + 0.125 * c[7],
  }
}

export function neighbourhood(topology: Topology, services: readonly string[]): Topology {
  const members = new Set(services)
  const edges = topology.edges.filter((e) => members.has(e.client) || members.has(e.server))
  const keep = new Set(members)
  for (const edge of edges) {
    keep.add(edge.client)
    keep.add(edge.server)
  }
  return { ...topology, nodes: topology.nodes.filter((n) => keep.has(n.name)), edges }
}

/** The node under a point in layout coordinates, if any. Topmost last, as
 *  drawn. A linear scan: a thousand rectangles is a few microseconds, less
 *  than keeping an index in step with the layout would cost. */
export function nodeAt(layout: Pick<FlowLayout, 'nodes'>, x: number, y: number): PlacedNode | null {
  for (let i = layout.nodes.length - 1; i >= 0; i--) {
    const p = layout.nodes[i]!
    if (x >= p.x && x <= p.x + NODE_W && y >= p.y && y <= p.y + NODE_H) return p
  }
  return null
}

/** The line nearest a point, within `tolerance` layout units, if any. Each
 *  curve is checked as sixteen straight segments, which is closer than a
 *  pointer can aim. Only on a click, never on a hover: a thousand lines are a
 *  few thousand segment tests. */
export function edgeAt(layout: Pick<FlowLayout, 'edges'>, x: number, y: number, tolerance = 6): PlacedEdge | null {
  let best: PlacedEdge | null = null
  let bestDistance = tolerance
  for (const placed of layout.edges) {
    const c = placed.curve
    // Cheap reject: outside the curve's control-point box plus the tolerance.
    const minX = Math.min(c[0], c[2], c[4], c[6]) - tolerance
    const maxX = Math.max(c[0], c[2], c[4], c[6]) + tolerance
    const minY = Math.min(c[1], c[3], c[5], c[7]) - tolerance
    const maxY = Math.max(c[1], c[3], c[5], c[7]) + tolerance
    if (x < minX || x > maxX || y < minY || y > maxY) continue
    let px = c[0]
    let py = c[1]
    for (let i = 1; i <= 16; i++) {
      const t = i / 16
      const u = 1 - t
      const qx = u * u * u * c[0] + 3 * u * u * t * c[2] + 3 * u * t * t * c[4] + t * t * t * c[6]
      const qy = u * u * u * c[1] + 3 * u * u * t * c[3] + 3 * u * t * t * c[5] + t * t * t * c[7]
      const d = segmentDistance(x, y, px, py, qx, qy)
      if (d < bestDistance) {
        bestDistance = d
        best = placed
      }
      px = qx
      py = qy
    }
  }
  return best
}

function segmentDistance(x: number, y: number, ax: number, ay: number, bx: number, by: number): number {
  const dx = bx - ax
  const dy = by - ay
  const length = dx * dx + dy * dy
  const t = length > 0 ? Math.max(0, Math.min(1, ((x - ax) * dx + (y - ay) * dy) / length)) : 0
  return Math.hypot(x - (ax + t * dx), y - (ay + t * dy))
}

/** The key a selected line is known by, in the URL and in props. */
export function edgeKey(client: string, server: string): string {
  return `${client}>${server}`
}
