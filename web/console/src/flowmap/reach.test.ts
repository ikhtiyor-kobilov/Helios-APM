import { describe, expect, it } from 'vitest'

import { blastRadius } from './reach'

const edges = [
  { client: 'web', server: 'gateway' },
  { client: 'gateway', server: 'orders' },
  { client: 'orders', server: 'payments' },
  { client: 'payments', server: 'postgres' },
  { client: 'admin', server: 'reports' },
  // A cycle must not loop forever, nor make a service its own caller.
  { client: 'payments', server: 'orders' },
]

describe('blastRadius', () => {
  it('walks callers up and dependencies down, counting hops', () => {
    const { up, down } = blastRadius(edges, 'orders')
    expect([...up]).toEqual([
      ['gateway', 1],
      ['payments', 1],
      ['web', 2],
    ])
    expect([...down]).toEqual([
      ['payments', 1],
      ['postgres', 2],
    ])
  })

  it('leaves out what is not connected and the service itself', () => {
    const { up, down } = blastRadius(edges, 'orders')
    for (const map of [up, down]) {
      expect(map.has('admin')).toBe(false)
      expect(map.has('orders')).toBe(false)
    }
  })

  it('is empty for a name with no edges', () => {
    const { up, down } = blastRadius(edges, 'nobody')
    expect(up.size + down.size).toBe(0)
  })
})
