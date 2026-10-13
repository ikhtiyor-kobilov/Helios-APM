import { describe, expect, it } from 'vitest'

import type { TopologyEdge, TopologyNode } from '../lib/api'
import { CLUSTER_AT, GROUP_PREFIX, clusterTopology, isGroup, nameStem, sumRED } from './cluster'

function node(name: string, calls = 100, errors = 0, extra: Partial<TopologyNode> = {}): TopologyNode {
  return {
    name,
    kind: 'service',
    environments: ['prod'],
    versions: null,
    last_seen: '2026-10-14T00:00:00Z',
    calls,
    errors,
    error_rate: calls ? errors / calls : 0,
    calls_per_sec: calls / 60,
    latency: { p50_ns: 10e6, p95_ns: 40e6, p99_ns: 80e6 },
    ...extra,
  }
}

function edge(client: string, server: string, calls = 10, errors = 0): TopologyEdge {
  return {
    client,
    server,
    connection_type: 'http',
    timeout_rate: 0,
    calls,
    errors,
    error_rate: calls ? errors / calls : 0,
    calls_per_sec: calls / 60,
    latency: { p50_ns: 5e6, p95_ns: 20e6, p99_ns: 30e6 },
  }
}

/** An estate of `apps` applications with `per` services each, every service
 *  calling the next app's first service and its own database. */
function estate(apps: number, per: number) {
  const nodes: TopologyNode[] = []
  const edges: TopologyEdge[] = []
  const appOf = new Map<string, string>()
  for (let a = 0; a < apps; a++) {
    for (let s = 0; s < per; s++) {
      const name = `app${a}-svc${s}`
      nodes.push(node(name))
      appOf.set(name, `app${a}`)
      if (s > 0) edges.push(edge(`app${a}-svc0`, name))
      if (a + 1 < apps) edges.push(edge(name, `app${a + 1}-svc0`))
      edges.push(edge(name, `pg-${a}`))
    }
    nodes.push(node(`pg-${a}`, 50, 0, { kind: 'infrastructure', facet: { technology: 'postgresql' } }))
  }
  return { topology: { nodes, edges }, appOf }
}

describe('clusterTopology', () => {
  it('leaves a map small enough to read as it is', () => {
    const { topology, appOf } = estate(3, 4)
    const out = clusterTopology(topology, appOf)
    expect(out.topology).toBe(topology)
    expect(out.groups.size).toBe(0)
  })

  it('draws a thousand services as their applications and a hundred databases as one', () => {
    const { topology, appOf } = estate(100, 10)
    expect(topology.nodes.length).toBeGreaterThan(CLUSTER_AT)

    const out = clusterTopology(topology, appOf)
    const names = out.topology.nodes.map((n) => n.name)
    expect(names).toHaveLength(101)
    expect(names).toContain(`${GROUP_PREFIX}app:app0`)
    expect(names).toContain(`${GROUP_PREFIX}backend:postgresql`)
    expect(out.groups.get(`${GROUP_PREFIX}backend:postgresql`)!.members).toHaveLength(100)
  })

  it('adds up what a group was asked and keeps its error rate a rate', () => {
    const topology = {
      nodes: [node('a-1', 100, 10), node('a-2', 300, 0), ...Array.from({ length: 5 }, (_, i) => node(`z${i}`))],
      edges: [],
    }
    const out = clusterTopology(topology, new Map([['a-1', 'a'], ['a-2', 'a']]), { threshold: 3 })
    const group = out.topology.nodes.find((n) => n.name === `${GROUP_PREFIX}app:a`)!
    expect(group.calls).toBe(400)
    expect(group.error_rate).toBeCloseTo(10 / 400)
  })

  it('merges the calls between two groups into one line and hides calls inside one', () => {
    const { topology, appOf } = estate(100, 10)
    const out = clusterTopology(topology, appOf)
    const between = out.topology.edges.filter(
      (e) => e.client === `${GROUP_PREFIX}app:app0` && e.server === `${GROUP_PREFIX}app:app1`,
    )
    expect(between).toHaveLength(1)
    expect(between[0]!.calls).toBe(100) // ten services × ten calls
    expect(out.topology.edges.some((e) => e.client === e.server)).toBe(false)
  })

  it('opens a group the reader opened, and the group of the selected node', () => {
    const { topology, appOf } = estate(100, 10)
    const out = clusterTopology(topology, appOf, { open: new Set([`${GROUP_PREFIX}app:app3`]), keep: ['app7-svc4'] })
    const names = new Set(out.topology.nodes.map((n) => n.name))
    expect(names.has('app3-svc9')).toBe(true)
    expect(names.has('app7-svc4')).toBe(true)
    expect(names.has(`${GROUP_PREFIX}app:app3`)).toBe(false)
    // Its calls to a closed neighbour now land on the group.
    expect(out.topology.edges.some((e) => e.client === 'app3-svc2' && e.server === `${GROUP_PREFIX}app:app4`)).toBe(true)
  })

  it('files a service with no application under its name stem, and a lone one under nothing', () => {
    const topology = {
      nodes: [node('payments-api'), node('payments-worker'), node('solo'), ...Array.from({ length: 4 }, (_, i) => node(`x${i}-a`))],
      edges: [],
    }
    const out = clusterTopology(topology, new Map(), { threshold: 2 })
    const names = out.topology.nodes.map((n) => n.name)
    expect(names).toContain(`${GROUP_PREFIX}stem:payments`)
    expect(names).toContain('solo')
    expect(isGroup('solo')).toBe(false)
  })
})

describe('nameStem', () => {
  it('is the first word of a service name', () => {
    expect(nameStem('payments-api')).toBe('payments')
    expect(nameStem('orders_worker')).toBe('orders')
    expect(nameStem('checkout')).toBe('checkout')
  })
})

describe('sumRED', () => {
  it('weights the median by calls and takes the worst tail', () => {
    const red = sumRED([
      { calls: 100, errors: 0, error_rate: 0, calls_per_sec: 1, latency: { p50_ns: 10, p95_ns: 50, p99_ns: 90 } },
      { calls: 300, errors: 3, error_rate: 0.01, calls_per_sec: 3, latency: { p50_ns: 30, p95_ns: 40, p99_ns: 200 } },
    ])
    expect(red.latency.p50_ns).toBe(25)
    expect(red.latency.p95_ns).toBe(50)
    expect(red.latency.p99_ns).toBe(200)
    expect(red.calls_per_sec).toBe(4)
  })
})
