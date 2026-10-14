import { describe, expect, it } from 'vitest'

import type { TopologyEdge, TopologyNode } from '../lib/api'
import { layoutTopology } from './layout'
import { placeEdgeLabels } from './placement'

const red = { calls: 100, errors: 0, error_rate: 0, calls_per_sec: 1, latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 3e6 } }
const node = (name: string, kind: TopologyNode['kind'] = 'service'): TopologyNode => ({
  name, kind, environments: null, versions: null, last_seen: '', ...red,
})
const edge = (client: string, server: string, calls = 100): TopologyEdge => ({
  client, server, connection_type: 'http', timeout_rate: 0, ...red, calls,
})

const boxes = (spots: Map<unknown, { x: number; y: number }>, w: number, h: number) =>
  [...spots.values()].map((p) => ({ x: p.x - w / 2, y: p.y - h / 2, w, h }))

describe('placeEdgeLabels', () => {
  it('keeps a lone label at the middle of its line', () => {
    const layout = layoutTopology({ nodes: [node('a'), node('b')], edges: [edge('a', 'b')] })
    const spots = placeEdgeLabels(layout.edges, layout.nodes, { x: 0, y: 0, k: 1 }, () => ({ w: 60, h: 30 }))
    const placed = spots.get(layout.edges[0]!)!
    expect(placed.x).toBeCloseTo(layout.edges[0]!.mid.x)
    expect(placed.y).toBeCloseTo(layout.edges[0]!.mid.y)
  })

  it('moves labels off each other where lines fan out of one tier', () => {
    const layout = layoutTopology({
      nodes: [node('gateway'), node('a'), node('b'), node('c'), node('db', 'infrastructure')],
      edges: [edge('gateway', 'a', 300), edge('gateway', 'b', 200), edge('gateway', 'c', 100), edge('a', 'db'), edge('b', 'db'), edge('c', 'db')],
    })
    const spots = placeEdgeLabels(layout.edges, layout.nodes, { x: 0, y: 0, k: 1 }, () => ({ w: 90, h: 30 }))
    const placed = boxes(spots, 90, 30)
    for (let i = 0; i < placed.length; i++) {
      for (let j = i + 1; j < placed.length; j++) {
        const a = placed[i]!
        const b = placed[j]!
        const apart = a.x + a.w <= b.x || b.x + b.w <= a.x || a.y + a.h <= b.y || b.y + b.h <= a.y
        expect(apart).toBe(true)
      }
    }
  })
})
