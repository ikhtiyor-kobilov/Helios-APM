import type { TransactionEdge, TransactionHotspot } from '../lib/api'

/*
 * Where each box of a transaction's flow map goes.
 *
 * Left to right in call order: the entry point in the first column, whatever
 * it called in the next, and so on — the way a request is read, and the way
 * every APM that draws one of these draws it. A column is a breadth-first
 * depth from the entry point, so a service called both directly and through a
 * second hop sits at the shallower of the two; the longer route is still drawn,
 * as an edge that skips a column.
 *
 * Pure, so the layout is tested without a DOM and the component only paints.
 */

/* A node's slot: its circle near the top, its name and one line under it,
 * the way a classic APM draws a tier on a business transaction's flow map. */
export const NODE_W = 160
export const NODE_H = 104
/** The circle's centre, down from the slot's top. */
export const CIRCLE_Y = 34
const TIER_R = 26
const BACKEND_R = 19
const COL_GAP = 118
const ROW_GAP = 18
const PAD = 16
/** How far a call back to the left bows out of the straight line. */
const BOW = 46

/** The radius of a node's circle: a tier larger than a backend. */
export function radiusOf(node: Pick<FlowNode, 'backend'>): number {
  return node.backend ? BACKEND_R : TIER_R
}

/** The centre of a node's circle, in the drawing's units. */
function centreOf(node: Pick<FlowNode, 'x' | 'y'>): { x: number; y: number } {
  return { x: node.x + NODE_W / 2, y: node.y + CIRCLE_Y }
}

export interface FlowNode {
  /** Unique across services and backends: a database named like a service is
   *  still a different box. */
  id: string
  name: string
  backend: boolean
  entry: boolean
  layer: number
  row: number
  x: number
  y: number
  /** What arrived at this box: summed over the edges into it. Zero for the
   *  entry point, whose numbers are the transaction's own. */
  calls: number
  errors: number
  avgNs: number
  /** This box's share of the transaction's exclusive time, from the hotspots. */
  share: number
}

export interface FlowLink {
  id: string
  from: FlowNode
  to: FlowNode
  edge: TransactionEdge
  /** A call to a column at or left of the caller's: drawn bowed to one side,
   *  so it does not run back along the line the other way. */
  back: boolean
}

export interface FlowLayout {
  nodes: FlowNode[]
  links: FlowLink[]
  width: number
  height: number
}

const nodeId = (name: string, backend: boolean) => (backend ? `b:${name}` : `s:${name}`)

export function layoutFlow(
  entry: string,
  edges: TransactionEdge[],
  hotspots: TransactionHotspot[] = [],
): FlowLayout {
  const nodes = new Map<string, FlowNode>()
  const touch = (name: string, backend: boolean): FlowNode => {
    const id = nodeId(name, backend)
    let node = nodes.get(id)
    if (!node) {
      node = {
        id, name, backend, entry: !backend && name === entry,
        layer: -1, row: 0, x: 0, y: 0, calls: 0, errors: 0, avgNs: 0, share: 0,
      }
      nodes.set(id, node)
    }
    return node
  }

  touch(entry, false)
  const outgoing = new Map<string, TransactionEdge[]>()
  for (const edge of edges) {
    const from = touch(edge.from, false)
    const to = touch(edge.to, edge.backend === true)
    // The callee's average is weighted by calls, so two callers of one
    // database do not average their averages.
    const total = to.avgNs * to.calls + edge.avg_ns * edge.calls
    to.calls += edge.calls
    to.errors += edge.errors
    to.avgNs = to.calls > 0 ? total / to.calls : 0
    outgoing.set(from.id, [...(outgoing.get(from.id) ?? []), edge])
  }

  // Breadth-first from the entry point. Anything the walk does not reach —
  // a hop whose caller fell outside the sample, or out of the caller's scope —
  // starts a walk of its own from the first column rather than disappearing.
  const walk = (start: FlowNode) => {
    if (start.layer >= 0) return
    start.layer = 0
    const queue = [start]
    while (queue.length > 0) {
      const node = queue.shift()!
      for (const edge of outgoing.get(node.id) ?? []) {
        const next = nodes.get(nodeId(edge.to, edge.backend === true))!
        if (next.layer < 0) {
          next.layer = node.layer + 1
          queue.push(next)
        }
      }
    }
  }
  walk(nodes.get(nodeId(entry, false))!)
  for (const node of nodes.values()) walk(node)

  for (const hotspot of hotspots) {
    // A client span's time is waiting on its backend, which is where the box
    // that owns it is drawn; everything else is time spent in the service.
    const backend = hotspot.kind === 'client' && hotspot.backend
    const owner =
      (backend && nodes.get(nodeId(hotspot.backend!, true))) || nodes.get(nodeId(hotspot.service, false))
    if (owner) owner.share += hotspot.share
  }

  // Rows: busiest first within a column, so the main path runs along the top.
  const columns = new Map<number, FlowNode[]>()
  for (const node of nodes.values()) {
    columns.set(node.layer, [...(columns.get(node.layer) ?? []), node])
  }
  const tallest = Math.max(...[...columns.values()].map((column) => column.length))
  const span = tallest * NODE_H + (tallest - 1) * ROW_GAP

  for (const [layer, column] of columns) {
    column.sort((a, b) => Number(b.entry) - Number(a.entry) || b.calls - a.calls || a.name.localeCompare(b.name))
    const height = column.length * NODE_H + (column.length - 1) * ROW_GAP
    // Each column is centred against the tallest one, so a single box in a
    // column sits level with the middle of its neighbours.
    const top = PAD + (span - height) / 2
    column.forEach((node, row) => {
      node.row = row
      node.x = PAD + layer * (NODE_W + COL_GAP)
      node.y = top + row * (NODE_H + ROW_GAP)
    })
  }

  const links: FlowLink[] = edges.map((edge) => {
    const from = nodes.get(nodeId(edge.from, false))!
    const to = nodes.get(nodeId(edge.to, edge.backend === true))!
    return { id: `${from.id}>${to.id}`, from, to, edge, back: to.layer <= from.layer }
  })

  const layers = Math.max(...[...nodes.values()].map((node) => node.layer)) + 1
  const hasBack = links.some((link) => link.back)
  return {
    nodes: [...nodes.values()],
    links,
    width: PAD * 2 + layers * NODE_W + (layers - 1) * COL_GAP,
    // A bowed call may leave the last row's slot: room for it under them.
    height: PAD * 2 + span + (hasBack ? 20 : 0),
  }
}

/** The four control points of a link: a straight line from circle edge to
 *  circle edge, or for a call back to the left one bowed to its side. The
 *  arrowhead's few units come off the end, so the arrow touches the ring. */
function curveOf(link: FlowLink): [number, number, number, number, number, number, number, number] {
  const a = centreOf(link.from)
  const b = centreOf(link.to)
  const len = Math.hypot(b.x - a.x, b.y - a.y) || 1
  const ux = (b.x - a.x) / len
  const uy = (b.y - a.y) / len
  const ra = radiusOf(link.from) + 3
  const rb = radiusOf(link.to) + 5
  const x1 = a.x + ux * ra
  const y1 = a.y + uy * ra
  const x2 = b.x - ux * rb
  const y2 = b.y - uy * rb
  // Bowed to the left of its direction: a call and its answer the other way
  // bow apart instead of sharing a line.
  const bow = link.back ? Math.min(BOW, len * 0.35) : 0
  const nx = uy * bow
  const ny = -ux * bow
  return [
    x1, y1,
    x1 + (x2 - x1) / 3 + nx, y1 + (y2 - y1) / 3 + ny,
    x1 + ((x2 - x1) * 2) / 3 + nx, y1 + ((y2 - y1) * 2) / 3 + ny,
    x2, y2,
  ]
}

/** The path of one link, as a cubic Bézier: straight for a call to the
 *  right, bowed for a call back to the left. `height` is kept for callers. */
export function linkPath(link: FlowLink, _height?: number): string {
  const c = curveOf(link).map((v) => Math.round(v * 10) / 10)
  return `M${c[0]} ${c[1]} C${c[2]} ${c[3]} ${c[4]} ${c[5]} ${c[6]} ${c[7]}`
}

/** Where a link's label sits: the curve's midpoint. */
export function linkMidpoint(link: FlowLink, _height?: number): { x: number; y: number } {
  const c = curveOf(link)
  return { x: (c[0] + 3 * c[2] + 3 * c[4] + c[6]) / 8, y: (c[1] + 3 * c[3] + 3 * c[5] + c[7]) / 8 }
}
