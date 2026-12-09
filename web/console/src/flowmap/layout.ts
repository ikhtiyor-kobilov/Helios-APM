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
 * under it — the classic APM flow map's anatomy. The slot is what is laid out,
 * kept apart from every other slot and hit-tested; the circle is what lines
 * attach to.
 */
export const NODE_W = 150
export const NODE_H = 120
/** The circle's centre, from the slot's top edge. */
export const CENTER_Y = 44
/** A tier is drawn larger than a backend: it is the thing with nodes, a
 *  health ring and code of its own. */
const TIER_R = 32
const BACKEND_R = 22
/** The seed's columns. Wide apart because a line between two of them carries
 *  its label (calls a minute, response time), as on a classic APM. */
export const COL_GAP = 112
/** Wider than SLOT_GAP, so the seed is already free of overlaps. */
const ROW_GAP = 22
/** Between the side-by-side pieces of one wrapped column. */
const WRAP_GAP = 40
const PAD = 28
/** Room kept between two slots when tiers are spread out or moved. */
export const SLOT_GAP = 18
/** Where a moved tier may stop: a grid, so hand-made maps line up. */
export const GRID = 8

export function radiusOf(node: Pick<TopologyNode, 'kind'>): number {
  return node.kind === 'service' ? TIER_R : BACKEND_R
}

/** The circle's centre in layout coordinates. */
export function centerOf(p: Pick<PlacedNode, 'x' | 'y'>): { x: number; y: number } {
  return { x: p.x + NODE_W / 2, y: p.y + CENTER_Y }
}

export interface PlacedNode {
  node: TopologyNode
  /** The column the tier had in the left-to-right seed the arrangement grew
   *  from: how far from a front door it is. */
  layer: number
  x: number
  y: number
}

export interface PlacedEdge {
  edge: TopologyEdge
  from: PlacedNode
  to: PlacedNode
  /** A call back to the same column or one to its left of the seed: the call
   *  that closes a loop. */
  back: boolean
  path: string
  /** The line as a cubic Bézier, as numbers: x1 y1, two control points,
   *  x2 y2. Straight unless two tiers call each other, when the two lines bow
   *  apart. The WebGL map moves requests along it. */
  curve: Curve
  /** Where a label sits: the middle of the line. */
  mid: { x: number; y: number }
}

export type Curve = [number, number, number, number, number, number, number, number]

export interface FlowLayout {
  nodes: PlacedNode[]
  edges: PlacedEdge[]
  /** The drawing's box in layout units, margin included. A hand-moved tier
   *  can sit left of or above the automatic arrangement, so the box does not
   *  always start at zero. */
  left: number
  top: number
  width: number
  height: number
}

/*
 * The arrangement: a classic APM's auto-arrange.
 *
 * a classic APM spreads a flow map organically — tiers gathered around what
 * they call, straight lines, as few crossings as it can — and keeps that
 * arrangement until it is asked for a new one. The same here, in three steps:
 *
 *   seed     every tier at its place in a left-to-right layered drawing
 *            (columns by distance from a front door, rows ordered to cut
 *            crossings), so requests still read left to right;
 *   spread   a fixed number of force steps from that seed: lines pull their
 *            two ends to a comfortable length, tiers push apart, and a weak
 *            pull back to the seed's column keeps the direction;
 *   apart    a last pass that moves any two slots that still touch apart.
 *
 * Nothing in it is random and nothing depends on the numbers on the map, so
 * the same map is arranged the same way on every load and a refresh never
 * moves a tier. Pure, so it is tested without a DOM.
 */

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

  // A column taller than the map should be wraps into side-by-side
  // columns, staggered half a row, so a big estate stays about the shape of
  // a screen instead of one long strip that fits at an unreadable size.
  const total = columns.reduce((sum, column) => sum + column.length, 0)
  const maxRows = Math.max(6, Math.ceil(Math.sqrt(total * 0.9)))
  const pieces = columns.map((column) => {
    const count = Math.max(1, Math.ceil(column.length / maxRows))
    const per = Math.ceil(column.length / count)
    return Array.from({ length: count }, (_, j) => column.slice(j * per, (j + 1) * per))
  })
  const tallest = Math.max(1, ...pieces.flat().map((piece) => piece.length))
  const span = tallest * NODE_H + (tallest - 1) * ROW_GAP
  const placed = new Map<string, PlacedNode>()
  let left = PAD
  pieces.forEach((column, index) => {
    column.forEach((piece, j) => {
      const height = piece.length * NODE_H + Math.max(0, piece.length - 1) * ROW_GAP
      const top = PAD + (span - height) / 2 + (j % 2 === 1 ? (NODE_H + ROW_GAP) / 2 : 0)
      piece.forEach((name, row) => {
        placed.set(name, { node: byName.get(name)!, layer: index, x: left, y: top + row * (NODE_H + ROW_GAP) })
      })
      left += NODE_W + (j < column.length - 1 ? WRAP_GAP : COL_GAP)
    })
  })

  const nodes = [...placed.values()]
  spread(nodes, edges)
  apart(nodes, new Set())
  return finish(nodes, edges, placed)
}

/** How many force steps a map of this size gets. A big map gets fewer, and
 *  past 400 tiers the seed is kept as it is: it is already free of overlaps,
 *  a frame matters more than a nicer spread, and a map that size is shown as
 *  applications (cluster.ts) until one is opened. */
function stepsFor(n: number): number {
  if (n > 400) return 0
  if (n > 150) return 120
  return 260
}

const PULL_Y = 0.35
const PULL_X = 0.06
const PULL_SEED = 0.3

/** The force steps (Fruchterman–Reingold, on the circles' centres). */
function spread(nodes: PlacedNode[], edges: readonly TopologyEdge[]) {
  const steps = stepsFor(nodes.length)
  if (steps === 0 || nodes.length < 2) return
  // The comfortable length of a line: a slot and a little more, which leaves
  // a one-line label room between the two circles and keeps the map tight
  // enough to be read at a glance.
  const k = NODE_W + 34
  const reach = k * 2.2
  const n = nodes.length
  const index = new Map(nodes.map((p, i) => [p.node.name, i]))
  const x = new Float64Array(n)
  const y = new Float64Array(n)
  const seedX = new Float64Array(n)
  nodes.forEach((p, i) => {
    x[i] = p.x + NODE_W / 2
    y[i] = p.y + NODE_H / 2
    seedX[i] = x[i]!
  })
  const links: [number, number][] = []
  const seen = new Set<string>()
  for (const e of edges) {
    const a = index.get(e.client)
    const b = index.get(e.server)
    if (a === undefined || b === undefined || a === b) continue
    const key = a < b ? `${a}:${b}` : `${b}:${a}`
    if (seen.has(key)) continue
    seen.add(key)
    links.push([a, b])
  }
  const dx = new Float64Array(n)
  const dy = new Float64Array(n)
  const cell = reach
  for (let step = 0; step < steps; step++) {
    // Cooling: big moves first, settling at the end.
    const temp = 4 + 70 * (1 - step / steps) ** 2
    dx.fill(0)
    dy.fill(0)
    // Push apart, only from tiers within reach: a grid of buckets keeps a
    // thousand tiers to a few dozen neighbours each.
    const buckets = new Map<string, number[]>()
    for (let i = 0; i < n; i++) {
      const key = `${Math.floor(x[i]! / cell)},${Math.floor(y[i]! / cell)}`
      const bucket = buckets.get(key)
      if (bucket) bucket.push(i)
      else buckets.set(key, [i])
    }
    for (let i = 0; i < n; i++) {
      const cx = Math.floor(x[i]! / cell)
      const cy = Math.floor(y[i]! / cell)
      for (let gx = cx - 1; gx <= cx + 1; gx++) {
        for (let gy = cy - 1; gy <= cy + 1; gy++) {
          const bucket = buckets.get(`${gx},${gy}`)
          if (!bucket) continue
          for (const j of bucket) {
            if (j <= i) continue
            let ddx = x[i]! - x[j]!
            let ddy = y[i]! - y[j]!
            let d = Math.hypot(ddx, ddy)
            if (d > reach) continue
            if (d < 0.01) {
              // Two on one spot: part them the same way every time.
              ddx = ((i * 7919) % 13) - 6 || 1
              ddy = ((j * 104729) % 11) - 5 || 1
              d = Math.hypot(ddx, ddy)
            }
            // Wider than tall: a slot is, and its name is under it.
            const f = (k * k) / d
            const fx = (ddx / d) * f * 1.15
            const fy = (ddy / d) * f * 0.7
            dx[i] += fx
            dy[i] += fy
            dx[j] -= fx
            dy[j] -= fy
          }
        }
      }
    }
    // Lines pull their ends together.
    for (const [a, b] of links) {
      const ddx = x[a]! - x[b]!
      const ddy = y[a]! - y[b]!
      const d = Math.max(0.01, Math.hypot(ddx, ddy))
      const f = (d * d) / k
      const fx = (ddx / d) * f
      const fy = (ddy / d) * f
      dx[a] -= fx
      dy[a] -= fy
      dx[b] += fx
      dy[b] += fy
    }
    // A pull to the middle, stronger up and down than across, keeps the map
    // about the shape of a screen, so a fitted map is drawn large enough to
    // read; and a weak pull back to the seed's column keeps requests reading
    // left to right.
    let midX = 0
    let midY = 0
    for (let i = 0; i < n; i++) {
      midX += x[i]!
      midY += y[i]!
    }
    midX /= n
    midY /= n
    for (let i = 0; i < n; i++) {
      dy[i] += (midY - y[i]!) * PULL_Y
      dx[i] += (midX - x[i]!) * PULL_X + (seedX[i]! - x[i]!) * PULL_SEED
      const d = Math.hypot(dx[i]!, dy[i]!)
      if (d < 1e-9) continue
      const move = Math.min(d, temp)
      x[i] += (dx[i]! / d) * move
      y[i] += (dy[i]! / d) * move
    }
  }
  nodes.forEach((p, i) => {
    p.x = Math.round(x[i]! - NODE_W / 2)
    p.y = Math.round(y[i]! - NODE_H / 2)
  })
}

/** Whether two slots, with SLOT_GAP between them, touch. */
function touching(a: Pick<PlacedNode, 'x' | 'y'>, b: Pick<PlacedNode, 'x' | 'y'>): boolean {
  return Math.abs(a.x - b.x) < NODE_W + SLOT_GAP && Math.abs(a.y - b.y) < NODE_H + SLOT_GAP
}

/** The slots already placed, bucketed by slot size, so "is this place free"
 *  looks at a handful of neighbours rather than the whole map. */
class Slots {
  private readonly cells = new Map<number, Pick<PlacedNode, 'x' | 'y'>[]>()
  private static readonly W = NODE_W + SLOT_GAP
  private static readonly H = NODE_H + SLOT_GAP
  private static key(cx: number, cy: number): number {
    // Two cell coordinates in one number: exact for any map a screen can hold.
    return (cx + 50000) * 100000 + (cy + 50000)
  }
  add(p: Pick<PlacedNode, 'x' | 'y'>) {
    const key = Slots.key(Math.floor(p.x / Slots.W), Math.floor(p.y / Slots.H))
    const cell = this.cells.get(key)
    if (cell) cell.push(p)
    else this.cells.set(key, [p])
  }
  free(x: number, y: number): boolean {
    const cx = Math.floor(x / Slots.W)
    const cy = Math.floor(y / Slots.H)
    for (let gx = cx - 1; gx <= cx + 1; gx++) {
      for (let gy = cy - 1; gy <= cy + 1; gy++) {
        for (const o of this.cells.get(Slots.key(gx, gy)) ?? []) if (touching(o, { x, y })) return false
      }
    }
    return true
  }
  /** The free place on the grid nearest (x, y): squares of grid steps around
   *  it, nearest first. */
  nearest(x: number, y: number): { x: number; y: number } {
    const sx = Math.round(x / GRID) * GRID
    const sy = Math.round(y / GRID) * GRID
    if (this.free(sx, sy)) return { x: sx, y: sy }
    for (let ring = 1; ring < 2000; ring++) {
      // Past a slot's width the search widens its steps: a place that far
      // off is found as well a little less exactly, and much sooner.
      const step = ring <= 24 ? GRID : GRID * Math.ceil(ring / 24)
      let best: { x: number; y: number; d: number } | null = null
      for (let i = -ring; i <= ring; i++) {
        for (const [ox, oy] of [[i, -ring], [i, ring], [-ring, i], [ring, i]] as const) {
          const px = sx + ox * step
          const py = sy + oy * step
          const d = Math.hypot(px - x, py - y)
          if ((!best || d < best.d) && this.free(px, py)) best = { x: px, y: py, d }
        }
      }
      if (best) return { x: best.x, y: best.y }
    }
    return { x: sx, y: sy }
  }
}

/**
 * Makes sure no two slots touch. Tiers in `fixed` — put there by hand — stay
 * exactly where they are; every other tier, in a fixed order (by column, then
 * from the top), keeps its place if it is free and otherwise takes the nearest
 * free place on the grid. Deterministic, like the rest.
 */
export function apart(nodes: PlacedNode[], fixed: ReadonlySet<string>): void {
  const slots = new Slots()
  for (const p of nodes) if (fixed.has(p.node.name)) slots.add(p)
  const rest = nodes
    .filter((p) => !fixed.has(p.node.name))
    .sort((a, b) => a.layer - b.layer || a.y - b.y || a.x - b.x || a.node.name.localeCompare(b.node.name))
  for (const p of rest) {
    const spot = slots.nearest(p.x, p.y)
    p.x = spot.x
    p.y = spot.y
    slots.add(p)
  }
}

/**
 * The nearest free place for a slot near (x, y), on the grid: where a tier
 * dropped by hand lands.
 */
export function freeSpot(nodes: readonly PlacedNode[], name: string, x: number, y: number): { x: number; y: number } {
  const slots = new Slots()
  for (const p of nodes) if (p.node.name !== name) slots.add(p)
  return slots.nearest(x, y)
}

/**
 * The arrangement with the tiers the reader moved where they put them: each
 * place in `places` overrides the automatic one, and any tier those places
 * now cover is moved off them. The automatic arrangement is not changed.
 */
export function withPlaces(layout: FlowLayout, places: ReadonlyMap<string, { x: number; y: number }>): FlowLayout {
  if (places.size === 0) return layout
  const nodes = layout.nodes.map((p) => {
    const at = places.get(p.node.name)
    return at ? { ...p, x: at.x, y: at.y } : { ...p }
  })
  const pinned = nodes.filter((p) => places.has(p.node.name))
  // Two places saved on top of each other (a map that changed shape since):
  // the later one moves, the rest stay exactly where they were put.
  apart(pinned, new Set())
  apart(nodes, new Set(pinned.map((p) => p.node.name)))
  return relink(layout, nodes)
}

/** The same lines drawn between nodes that have moved. */
export function relink(layout: Pick<FlowLayout, 'edges'>, nodes: PlacedNode[]): FlowLayout {
  const placed = new Map(nodes.map((p) => [p.node.name, p]))
  return finish(nodes, layout.edges.map((e) => e.edge), placed)
}

/** Lines between the placed tiers, and the drawing's box. */
function finish(nodes: PlacedNode[], edges: readonly TopologyEdge[], placed: Map<string, PlacedNode>): FlowLayout {
  const pairs = new Set(edges.map((e) => `${e.client}>${e.server}`))
  const placedEdges: PlacedEdge[] = []
  for (const edge of edges) {
    const from = placed.get(edge.client)
    const to = placed.get(edge.server)
    if (!from || !to || from === to) continue
    const curve = straight(from, to, pairs.has(`${edge.server}>${edge.client}`))
    placedEdges.push({ edge, from, to, back: to.layer <= from.layer, path: pathOf(curve), curve, mid: midOf(curve) })
  }
  let minX = Infinity
  let minY = Infinity
  let maxX = -Infinity
  let maxY = -Infinity
  for (const p of nodes) {
    minX = Math.min(minX, p.x)
    minY = Math.min(minY, p.y)
    maxX = Math.max(maxX, p.x + NODE_W)
    maxY = Math.max(maxY, p.y + NODE_H)
  }
  if (nodes.length === 0) {
    minX = minY = PAD
    maxX = maxY = PAD
  }
  return { nodes, edges: placedEdges, left: minX - PAD, top: minY - PAD, width: maxX - minX + PAD * 2, height: maxY - minY + PAD * 2 }
}

/** A line from circle to circle, the arrowhead's tip two pixels short of the
 *  callee. Two tiers that call each other get two lines bowed apart — each
 *  to its own left — so both stay visible. */
function straight(from: PlacedNode, to: PlacedNode, mutual: boolean): Curve {
  const a = centerOf(from)
  const b = centerOf(to)
  const len = Math.max(1, Math.hypot(b.x - a.x, b.y - a.y))
  const ux = (b.x - a.x) / len
  const uy = (b.y - a.y) / len
  const r1 = radiusOf(from.node)
  const r2 = radiusOf(to.node) + 2
  const x1 = a.x + ux * r1
  const y1 = a.y + uy * r1
  const x2 = b.x - ux * r2
  const y2 = b.y - uy * r2
  const bow = mutual ? 16 : 0
  const nx = uy * bow
  const ny = -ux * bow
  return [x1, y1, x1 + (x2 - x1) / 3 + nx, y1 + (y2 - y1) / 3 + ny, x1 + ((x2 - x1) * 2) / 3 + nx, y1 + ((y2 - y1) * 2) / 3 + ny, x2, y2]
}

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

/** The nodes and edges one set of services touches: those services, and
 *  everything they call or are called by directly. An application's map is
 *  its own tiers plus the databases and neighbours they talk to. */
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
