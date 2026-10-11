import { describe, expect, it } from 'vitest'

import { layoutFlow, linkPath } from './flowLayout'
import type { TransactionEdge } from '../lib/api'

const edge = (from: string, to: string, extra: Partial<TransactionEdge> = {}): TransactionEdge => ({
  from,
  to,
  calls: 100,
  per_transaction: 1,
  errors: 0,
  avg_ns: 1e6,
  ...extra,
})

describe('the transaction flow layout', () => {
  it('puts the entry point first and each hop one column further', () => {
    const layout = layoutFlow('gateway', [
      edge('gateway', 'checkout'),
      edge('checkout', 'payments'),
      edge('payments', 'postgresql', { backend: true }),
    ])
    const column = Object.fromEntries(layout.nodes.map((node) => [node.name, node.layer]))
    expect(column).toEqual({ gateway: 0, checkout: 1, payments: 2, postgresql: 3 })
    expect(layout.nodes.find((node) => node.name === 'gateway')?.entry).toBe(true)
  })

  it('keeps a database apart from a service that shares its name', () => {
    const layout = layoutFlow('api', [edge('api', 'redis'), edge('api', 'redis', { backend: true })])
    expect(layout.nodes.filter((node) => node.name === 'redis')).toHaveLength(2)
  })

  it('places a service at the shallowest depth it is reached at', () => {
    const layout = layoutFlow('gateway', [
      edge('gateway', 'checkout'),
      edge('checkout', 'pricing'),
      edge('gateway', 'pricing'),
    ])
    expect(layout.nodes.find((node) => node.name === 'pricing')?.layer).toBe(1)
    // The longer route is still drawn, as a link between the same column.
    expect(layout.links.find((link) => link.from.name === 'checkout' && link.to.name === 'pricing')?.back).toBe(true)
  })

  it('weights a callee’s average by calls, not by caller', () => {
    const layout = layoutFlow('a', [
      edge('a', 'db', { backend: true, calls: 900, avg_ns: 1e6 }),
      edge('b', 'db', { backend: true, calls: 100, avg_ns: 11e6 }),
    ])
    const db = layout.nodes.find((node) => node.name === 'db')!
    expect(db.calls).toBe(1000)
    expect(db.avgNs).toBeCloseTo(2e6)
  })

  it('does not lose a hop whose caller the walk never reached', () => {
    const layout = layoutFlow('gateway', [edge('orphan', 'ledger')])
    expect(layout.nodes.map((node) => node.name).sort()).toEqual(['gateway', 'ledger', 'orphan'])
    expect(layout.nodes.every((node) => node.layer >= 0)).toBe(true)
  })

  it('credits a client span’s time to the backend it waited on', () => {
    const layout = layoutFlow(
      'checkout',
      [edge('checkout', 'postgresql', { backend: true })],
      [
        { service: 'checkout', operation: 'SELECT', kind: 'client', backend: 'postgresql', calls: 1, per_transaction: 1, errors: 0, self_ns: 1, avg_ns: 1, share: 0.7 },
        { service: 'checkout', operation: 'POST /checkout', kind: 'server', calls: 1, per_transaction: 1, errors: 0, self_ns: 1, avg_ns: 1, share: 0.3 },
      ],
    )
    expect(layout.nodes.find((node) => node.backend)?.share).toBeCloseTo(0.7)
    expect(layout.nodes.find((node) => node.entry)?.share).toBeCloseTo(0.3)
  })

  it('draws every link as a path', () => {
    const layout = layoutFlow('a', [edge('a', 'b'), edge('b', 'a')])
    for (const link of layout.links) {
      expect(linkPath(link, layout.height)).toMatch(/^M[\d.]+ [\d.]+ C/)
    }
  })
})
