import { describe, expect, it } from 'vitest'

import { GRID, NODE_H, NODE_W, SLOT_GAP, edgeAt, freeSpot, layoutTopology, neighbourhood, nodeAt, withPlaces } from './layout'
import type { FlowLayout } from './layout'
import type { Topology, TopologyEdge, TopologyNode } from '../lib/api'

const red = { calls: 10, errors: 0, error_rate: 0, calls_per_sec: 1, latency: { p50_ns: 1, p95_ns: 2, p99_ns: 3 } }
const node = (name: string, kind: 'service' | 'infrastructure' = 'service', calls = 10): TopologyNode => ({
  ...red, calls, name, kind, environments: [], versions: [], last_seen: '',
})
const edge = (client: string, server: string): TopologyEdge => ({ ...red, client, server, connection_type: 'http', timeout_rate: 0 })
const topo = (nodes: TopologyNode[], edges: TopologyEdge[]): Topology => ({ range: { from: '', to: '' }, nodes, edges })

const layerOf = (layout: ReturnType<typeof layoutTopology>, name: string) =>
  layout.nodes.find((p) => p.node.name === name)!.layer

describe('layoutTopology', () => {
  it('puts callers left of what they call, and a service after all its callers', () => {
    const layout = layoutTopology(
      topo([node('gateway'), node('orders'), node('payments')], [edge('gateway', 'orders'), edge('orders', 'payments'), edge('gateway', 'payments')]),
    )
    expect(layerOf(layout, 'gateway')).toBe(0)
    expect(layerOf(layout, 'orders')).toBe(1)
    expect(layerOf(layout, 'payments')).toBe(2)
    expect(layout.edges.every((e) => !e.back)).toBe(true)
  })

  it('lines the databases up in the last column', () => {
    const layout = layoutTopology(
      topo(
        [node('gateway'), node('orders'), node('payments'), node('redis', 'infrastructure'), node('postgres', 'infrastructure')],
        [edge('gateway', 'orders'), edge('orders', 'payments'), edge('gateway', 'redis'), edge('orders', 'postgres')],
      ),
    )
    expect(layerOf(layout, 'redis')).toBe(3)
    expect(layerOf(layout, 'postgres')).toBe(3)
  })

  it('survives a cycle and marks the closing call', () => {
    const layout = layoutTopology(topo([node('a'), node('b')], [edge('a', 'b'), edge('b', 'a')]))
    expect(layout.nodes).toHaveLength(2)
    expect(layout.edges.filter((e) => e.back)).toHaveLength(1)
    expect(Number.isFinite(layout.width) && Number.isFinite(layout.height)).toBe(true)
  })

  it('keeps a service nothing talks to, in the first column', () => {
    const layout = layoutTopology(topo([node('a'), node('b'), node('lonely')], [edge('a', 'b')]))
    expect(layerOf(layout, 'lonely')).toBe(0)
    expect(layout.width).toBeGreaterThanOrEqual(2 * NODE_W)
  })

  it('places the same graph the same way every time', () => {
    const t = topo([node('x'), node('y'), node('z')], [edge('x', 'y'), edge('x', 'z')])
    expect(layoutTopology(t).nodes.map((n) => [n.x, n.y])).toEqual(layoutTopology(t).nodes.map((n) => [n.x, n.y]))
  })
})

describe('neighbourhood', () => {
  it('keeps the members and what they talk to directly, and nothing further', () => {
    const t = topo(
      [node('gateway'), node('orders'), node('pg', 'infrastructure'), node('billing'), node('ledger')],
      [edge('gateway', 'orders'), edge('orders', 'pg'), edge('orders', 'billing'), edge('billing', 'ledger')],
    )
    const near = neighbourhood(t, ['gateway', 'orders'])
    expect(near.nodes.map((n) => n.name).sort()).toEqual(['billing', 'gateway', 'orders', 'pg'])
    expect(near.edges).toHaveLength(3)
  })
})

describe('layoutTopology at estate scale', () => {
  it('lays out a thousand nodes in well under a frame budget of a second', () => {
    const nodes = Array.from({ length: 1000 }, (_, i) => ({
      name: `s${i}`,
      kind: 'service' as const,
      environments: null,
      versions: null,
      last_seen: '',
      calls: 1,
      errors: 0,
      error_rate: 0,
      calls_per_sec: 1,
      latency: { p50_ns: 1, p95_ns: 1, p99_ns: 1 },
    }))
    const edges = nodes.slice(1).map((n, i) => ({
      client: `s${Math.floor(i / 3)}`,
      server: n.name,
      connection_type: 'http',
      timeout_rate: 0,
      calls: 1,
      errors: 0,
      error_rate: 0,
      calls_per_sec: 1,
      latency: { p50_ns: 1, p95_ns: 1, p99_ns: 1 },
    }))
    const started = performance.now()
    const layout = layoutTopology({ nodes, edges })
    expect(performance.now() - started).toBeLessThan(1000)
    expect(layout.nodes).toHaveLength(1000)
  })
})

describe('nodeAt', () => {
  it('finds the card under a point and nothing between cards', () => {
    const layout = { nodes: [{ node: { name: 'a' }, layer: 0, x: 10, y: 10 }, { node: { name: 'b' }, layer: 1, x: 300, y: 10 }] } as never
    expect(nodeAt(layout, 12, 12)?.node.name).toBe('a')
    expect(nodeAt(layout, 300 + NODE_W - 1, 10 + NODE_H - 1)?.node.name).toBe('b')
    expect(nodeAt(layout, 250, 20)).toBeNull()
  })
})

describe('edgeAt', () => {
  const line = (client: string, curve: number[]) => ({ edge: { client, server: 'x' }, curve }) as never
  it('finds the line under a point and ignores one beyond the tolerance', () => {
    const layout = { edges: [line('a', [0, 0, 50, 0, 50, 0, 100, 0]), line('b', [0, 100, 50, 100, 50, 100, 100, 100])] }
    expect((edgeAt(layout, 50, 3) as { edge: { client: string } } | null)?.edge.client).toBe('a')
    expect((edgeAt(layout, 50, 97) as { edge: { client: string } } | null)?.edge.client).toBe('b')
    expect(edgeAt(layout, 50, 50)).toBeNull()
  })
})

const touching = (layout: FlowLayout) => {
  const out: string[] = []
  layout.nodes.forEach((a, i) =>
    layout.nodes.slice(i + 1).forEach((b) => {
      if (Math.abs(a.x - b.x) < NODE_W + SLOT_GAP && Math.abs(a.y - b.y) < NODE_H + SLOT_GAP) out.push(`${a.node.name}/${b.node.name}`)
    }),
  )
  return out
}

/** An estate shaped like a real one: front doors fanning out to services,
 *  services sharing a few databases and queues. */
const estate = (services: number) => {
  const nodes = Array.from({ length: services }, (_, i) => node(`svc-${i}`))
  const backends = ['postgres', 'redis', 'kafka', 'mysql'].map((n) => node(n, 'infrastructure'))
  const edges: TopologyEdge[] = []
  for (let i = 1; i < services; i++) edges.push(edge(`svc-${Math.floor((i - 1) / 3)}`, `svc-${i}`))
  for (let i = 0; i < services; i += 2) edges.push(edge(`svc-${i}`, backends[i % backends.length]!.name))
  return topo([...nodes, ...backends], edges)
}

describe('the classic APM arrangement', () => {
  it('never leaves two tiers on top of each other, small or large', () => {
    for (const size of [3, 12, 40, 150]) expect(touching(layoutTopology(estate(size)))).toEqual([])
  })

  it('keeps requests reading left to right: a caller sits left of what it calls', () => {
    const layout = layoutTopology(
      topo([node('gateway'), node('orders'), node('payments'), node('pg', 'infrastructure')], [edge('gateway', 'orders'), edge('orders', 'payments'), edge('payments', 'pg')]),
    )
    const x = (name: string) => layout.nodes.find((p) => p.node.name === name)!.x
    expect(x('gateway')).toBeLessThan(x('orders'))
    expect(x('orders')).toBeLessThan(x('payments'))
    expect(x('payments')).toBeLessThan(x('pg'))
  })

  it('arranges the same estate the same way on every load', () => {
    const at = (layout: FlowLayout) => layout.nodes.map((p) => `${p.node.name}@${p.x},${p.y}`).sort()
    expect(at(layoutTopology(estate(60)))).toEqual(at(layoutTopology(estate(60))))
  })

  it('draws straight lines, and bows two that call each other apart', () => {
    const layout = layoutTopology(topo([node('a'), node('b'), node('c')], [edge('a', 'b'), edge('b', 'a'), edge('a', 'c')]))
    const line = (c: string, s: string) => layout.edges.find((e) => e.edge.client === c && e.edge.server === s)!
    const ac = line('a', 'c').curve
    // On a straight line the control points sit on the chord.
    const cross = (c: number[]) => (c[6]! - c[0]!) * (c[3]! - c[1]!) - (c[7]! - c[1]!) * (c[2]! - c[0]!)
    expect(Math.abs(cross(ac))).toBeLessThan(1)
    const ab = line('a', 'b').mid
    const ba = line('b', 'a').mid
    expect(Math.hypot(ab.x - ba.x, ab.y - ba.y)).toBeGreaterThan(10)
  })

  it('gives the box the drawing actually takes', () => {
    const layout = layoutTopology(estate(20))
    for (const p of layout.nodes) {
      expect(p.x).toBeGreaterThanOrEqual(layout.left)
      expect(p.y).toBeGreaterThanOrEqual(layout.top)
      expect(p.x + NODE_W).toBeLessThanOrEqual(layout.left + layout.width)
      expect(p.y + NODE_H).toBeLessThanOrEqual(layout.top + layout.height)
    }
  })
})

describe('tiers moved by hand', () => {
  it('keeps a moved tier where it was put and moves whatever it covers', () => {
    const base = layoutTopology(estate(12))
    const moved = base.edges[0]!.from
    const target = base.nodes.find((p) => p !== moved && p !== base.edges[0]!.to)!
    const layout = withPlaces(base, new Map([[moved.node.name, { x: target.x, y: target.y }]]))
    const now = layout.nodes.find((p) => p.node.name === moved.node.name)!
    expect([now.x, now.y]).toEqual([target.x, target.y])
    expect(touching(layout)).toEqual([])
    // The lines follow the tiers.
    const line = layout.edges.find((e) => e.edge.client === moved.node.name || e.edge.server === moved.node.name)!
    expect(line.from === now || line.to === now).toBe(true)
  })

  it('ignores places of tiers no longer on the map', () => {
    const base = layoutTopology(estate(6))
    const layout = withPlaces(base, new Map([['gone', { x: 0, y: 0 }]]))
    expect(layout.nodes).toHaveLength(base.nodes.length)
    expect(touching(layout)).toEqual([])
  })

  it('drops a tier on the nearest free place on the grid', () => {
    const base = layoutTopology(estate(8))
    const [a, b] = base.nodes
    const spot = freeSpot(base.nodes, a!.node.name, b!.x + 5, b!.y + 3)
    expect(spot.x % GRID).toBe(0)
    expect(spot.y % GRID).toBe(0)
    const others = base.nodes.filter((p) => p !== a)
    expect(others.some((o) => Math.abs(o.x - spot.x) < NODE_W + SLOT_GAP && Math.abs(o.y - spot.y) < NODE_H + SLOT_GAP)).toBe(false)
    expect(Math.hypot(spot.x - b!.x, spot.y - b!.y)).toBeLessThan(NODE_W + NODE_H + SLOT_GAP * 2)
  })
})
