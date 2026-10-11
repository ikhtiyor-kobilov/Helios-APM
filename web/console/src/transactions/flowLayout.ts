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

export const NODE_W = 184
export const NODE_H = 54
const COL_GAP = 120
const ROW_GAP = 26
const PAD = 16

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
  /** A call to a column at or left of the caller's: drawn as an arc under the
   *  boxes rather than through them. */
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
    // Back edges arc under the boxes, and need the room to do it.
    height: PAD * 2 + span + (hasBack ? 40 : 0),
  }
}

/** The path of one link: a horizontal S-curve between the facing sides of two
 *  boxes, or an arc under both for a call back to the left. */
export function linkPath(link: FlowLink, height: number): string {
  const { from, to } = link
  if (link.back) {
    const x1 = from.x + NODE_W / 2
    const x2 = to.x + NODE_W / 2
    const y1 = from.y + NODE_H
    const y2 = to.y + NODE_H
    const floor = height - 8
    return `M${x1} ${y1} C${x1} ${floor} ${x2} ${floor} ${x2} ${y2}`
  }
  const x1 = from.x + NODE_W
  const y1 = from.y + NODE_H / 2
  const x2 = to.x
  const y2 = to.y + NODE_H / 2
  const bend = (x2 - x1) / 2
  return `M${x1} ${y1} C${x1 + bend} ${y1} ${x2 - bend} ${y2} ${x2} ${y2}`
}

/** Where a link's label sits: the curve's midpoint, which for a symmetric
 *  S-curve is the midpoint of its ends. */
export function linkMidpoint(link: FlowLink, height: number): { x: number; y: number } {
  const { from, to } = link
  if (link.back) {
    return { x: (from.x + to.x) / 2 + NODE_W / 2, y: height - 14 }
  }
  return { x: (from.x + NODE_W + to.x) / 2, y: (from.y + to.y) / 2 + NODE_H / 2 }
}
