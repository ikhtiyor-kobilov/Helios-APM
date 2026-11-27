import { describe, expect, it } from 'vitest'

import { hotspotReading } from './hotspotReading'
import type { TransactionHotspot } from '../lib/api'

const spot = (over: Partial<TransactionHotspot>): TransactionHotspot => ({
  service: 'edgeproof-robot',
  operation: 'demo.strategy',
  kind: 'internal',
  calls: 100,
  per_transaction: 1,
  errors: 0,
  self_ns: 0,
  avg_ns: 249_000_000,
  share: 0.69,
  ...over,
})

describe('hotspotReading', () => {
  // Production, edgeproof-robot demo.pass, 2026-11-27: 25 calls of
  // demo.strategy per transaction held 69% of its time.
  it('names a call repeated within one transaction', () => {
    const top = spot({ per_transaction: 25 })
    expect(hotspotReading([spot({ operation: 'demo.pass', share: 0.31 }), top])).toEqual({ kind: 'repeated', row: top })
  })

  it('names the other side a client call waited on', () => {
    const top = spot({ kind: 'client', backend: 'postgresql', operation: 'SELECT orders' })
    expect(hotspotReading([top])).toEqual({ kind: 'waiting', row: top })
  })

  it('names the service’s own code otherwise', () => {
    const top = spot({ kind: 'server' })
    expect(hotspotReading([top])).toEqual({ kind: 'own', row: top })
  })

  it('a client call with no named other side is still a wait, not own code', () => {
    const top = spot({ kind: 'client', operation: 'GET' })
    expect(hotspotReading([top])?.kind).toBe('waiting')
  })

  it('says nothing when no single place holds most of the time', () => {
    expect(hotspotReading([spot({ share: 0.35 }), spot({ operation: 'b', share: 0.33 })])).toBeNull()
    expect(hotspotReading([])).toBeNull()
  })
})
