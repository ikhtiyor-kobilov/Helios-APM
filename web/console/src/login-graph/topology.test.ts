import { describe, expect, it } from 'vitest'

import { buildTopology, cascade, rng } from './topology'

const DENSITY = { services: 7, instances: 3, externals: 8 }

describe('buildTopology', () => {
  const graph = buildTopology(7, DENSITY)

  it('draws the same picture every time from the same seed', () => {
    expect(buildTopology(7, DENSITY)).toEqual(graph)
  })

  it('has a hierarchy: a few big nodes, more medium ones, many small ones', () => {
    const count = (kind: string) => graph.nodes.filter((n) => n.kind === kind).length
    expect(count('gateway')).toBe(2)
    expect(count('core')).toBe(9)
    expect(count('database')).toBe(4)
    expect(count('service')).toBe(9 * DENSITY.services)
    expect(count('instance')).toBe(9 * DENSITY.services * DENSITY.instances)
    expect(count('external')).toBe(DENSITY.externals)
  })

  it('links only nodes that exist, never a node to itself, never twice', () => {
    const seen = new Set<string>()
    for (const e of graph.edges) {
      expect(graph.nodes[e.from]).toBeDefined()
      expect(graph.nodes[e.to]).toBeDefined()
      expect(e.from).not.toBe(e.to)
      const key = [e.from, e.to].sort().join('-')
      expect(seen.has(key)).toBe(false)
      seen.add(key)
    }
  })

  it('runs each golden route along real edges, from the gateway to a store', () => {
    for (const route of graph.routes) {
      expect(graph.nodes[route.path[0]!]!.kind).toBe('gateway')
      expect(graph.nodes[route.path.at(-1)!]!.kind).toBe('database')
      route.edges.forEach((e, i) => {
        const edge = graph.edges[e]!
        expect([edge.from, edge.to].sort()).toEqual([route.path[i], route.path[i + 1]].sort())
      })
    }
  })

  it('lights the gateways first and everything within the intro', () => {
    const born = (i: number) => graph.nodes[i]!.born
    for (const n of graph.nodes) {
      expect(n.born).toBeGreaterThanOrEqual(0.1)
      expect(n.born).toBeLessThan(1.5)
    }
    expect(born(graph.named.gateway)).toBeLessThan(born(graph.named.postgres))
  })

  it('lets a failure start only at a service', () => {
    for (const i of graph.failable) expect(['service', 'core']).toContain(graph.nodes[i]!.kind)
  })
})

describe('cascade', () => {
  const graph = buildTopology(7, DENSITY)

  it('walks from the failure back to its callers, hop by hop', () => {
    const result = cascade(graph, graph.named.payment, rng(1))
    expect(result.nodeHops[graph.named.payment]).toBe(0)
    expect(result.depth).toBeGreaterThan(0)
    graph.edges.forEach((e, i) => {
      const hop = result.edgeHops[i]!
      if (hop < 0) return
      // The wave crosses from the callee at `hop` to the caller one further.
      expect(result.nodeHops[e.to]).toBe(hop)
      expect(result.nodeHops[e.from]).toBe(hop + 1)
    })
  })

  it('stays a path, not a flood', () => {
    const result = cascade(graph, graph.named.postgres, rng(2), 3, 2)
    const reached = [...result.nodeHops].filter((h) => h >= 0).length
    // The origin, then at most 2, 4 and 8 more.
    expect(reached).toBeLessThanOrEqual(1 + 2 + 4 + 8)
    expect(result.depth).toBeLessThanOrEqual(3)
  })

  it('never blames a replica or a third party', () => {
    for (const origin of graph.failable.slice(0, 20)) {
      const result = cascade(graph, origin, rng(origin))
      result.nodeHops.forEach((hop, i) => {
        if (hop > 0) expect(['instance', 'external']).not.toContain(graph.nodes[i]!.kind)
      })
    }
  })
})
