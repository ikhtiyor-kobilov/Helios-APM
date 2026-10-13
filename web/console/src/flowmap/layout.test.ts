import { describe, expect, it } from 'vitest'

import { edgeAt, layoutTopology, neighbourhood, nodeAt, NODE_H, NODE_W } from './layout'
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

  it('survives a cycle and draws the closing call as an arc', () => {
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
