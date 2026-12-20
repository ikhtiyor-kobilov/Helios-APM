import { describe, expect, it } from 'vitest'

import { applyFilters, changeHealthOf } from './filters'
import type { RED, Topology, TopologyEdge, TopologyNode } from '../lib/api'

const red = (over: Partial<RED> = {}): RED => ({
  calls: 100,
  errors: 0,
  error_rate: 0,
  calls_per_sec: 1,
  latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 1e7 },
  ...over,
})

const node = (name: string, over: Partial<TopologyNode> = {}): TopologyNode => ({
  name,
  kind: 'service',
  environments: ['production'],
  versions: null,
  last_seen: '2026-09-14T10:00:00Z',
  ...red(),
  ...over,
})

const edge = (client: string, server: string): TopologyEdge => ({
  client,
  server,
  connection_type: 'http',
  timeout_rate: 0,
  ...red(),
})

const graph: Topology = {
  range: { from: '2026-09-14T09:00:00Z', to: '2026-09-14T10:00:00Z' },
  nodes: [
    node('checkout', { ...red({ errors: 10, error_rate: 0.1 }) }),
    node('payment'),
    node('postgres', { kind: 'infrastructure', environments: null }),
  ],
  edges: [edge('checkout', 'payment'), edge('payment', 'postgres')],
}

describe('applyFilters', () => {
  it('returns the graph untouched when nothing is asked of it', () => {
    const out = applyFilters(graph, { query: '', unhealthyOnly: false })
    expect(out.nodes).toHaveLength(3)
    expect(out.edges).toHaveLength(2)
  })

  it('matches a name by substring, case-insensitively', () => {
    const out = applyFilters(graph, { query: 'CHECK', unhealthyOnly: false })
    expect(out.nodes.map((n) => n.name)).toEqual(['checkout'])
  })

  it('leaves hidden names off, with their lines, unless kept', () => {
    const out = applyFilters(graph, { query: '', unhealthyOnly: false, hide: new Set(['payment']) })
    expect(out.nodes.map((n) => n.name)).toEqual(['checkout', 'postgres'])
    expect(out.edges).toHaveLength(0)
    const kept = applyFilters(graph, { query: '', unhealthyOnly: false, hide: new Set(['payment']), keep: 'payment' })
    expect(kept.nodes).toHaveLength(3)
  })

  it('drops the edges whose ends it dropped', () => {
    // An edge to a node that is no longer drawn is a line into empty space.
    const out = applyFilters(graph, { query: 'payment', unhealthyOnly: false })
    expect(out.edges).toHaveLength(0)
  })

  it('keeps only what is not ok when asked', () => {
    const out = applyFilters(graph, { query: '', unhealthyOnly: true })
    // Idle is not health either, but an idle node is not a node anyone is
    // looking for during an incident.
    expect(out.nodes.map((n) => n.name)).toEqual(['checkout'])
  })

  it('never hides a node somebody has selected', () => {
    // Filtering the selection off the map would leave the panel describing a
    // node that is not there.
    const out = applyFilters(graph, { query: 'checkout', unhealthyOnly: false, keep: 'postgres' })
    expect(out.nodes.map((n) => n.name).sort()).toEqual(['checkout', 'postgres'])
  })
})

describe('changeHealthOf', () => {
  it('is idle without a baseline', () => {
    expect(changeHealthOf(node('checkout'))).toBe('idle')
  })

  it('grades a rise in the error rate in points', () => {
    const was = red({ error_rate: 0.01 })
    expect(changeHealthOf(node('a', { ...red({ error_rate: 0.08 }), previous: was }))).toBe('critical')
    expect(changeHealthOf(node('b', { ...red({ error_rate: 0.04 }), previous: was }))).toBe('error')
    expect(changeHealthOf(node('c', { ...red({ error_rate: 0.017 }), previous: was }))).toBe('warn')
    expect(changeHealthOf(node('d', { ...red({ error_rate: 0.012 }), previous: was }))).toBe('ok')
  })

  it('grades a rise in the tail as a ratio', () => {
    const was = red({ latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 1e7 } })
    const with99 = (p99: number) => node('x', { ...red({ latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: p99 } }), previous: was })
    expect(changeHealthOf(with99(2.5e7))).toBe('critical')
    expect(changeHealthOf(with99(1.6e7))).toBe('error')
    expect(changeHealthOf(with99(1.3e7))).toBe('warn')
    expect(changeHealthOf(with99(1.05e7))).toBe('ok')
  })

  it('takes the worse of the two verdicts', () => {
    const worse = node('x', {
      ...red({ error_rate: 0.08, latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 1e7 } }),
      previous: red({ error_rate: 0.01, latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 1e7 } }),
    })
    expect(changeHealthOf(worse)).toBe('critical')
  })

  it('calls an improvement ok rather than good', () => {
    // The map has one scale and it reads as severity. A green that means
    // "recovering" beside a green that means "fine" is a scale nobody can read.
    const better = node('x', { ...red({ error_rate: 0 }), previous: red({ error_rate: 0.5 }) })
    expect(changeHealthOf(better)).toBe('ok')
  })
})
