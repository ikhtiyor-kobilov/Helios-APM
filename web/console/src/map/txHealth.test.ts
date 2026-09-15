import { describe, expect, it } from 'vitest'

import { txSegments, txVerdict, TX_NOTABLE_SHARE } from './txHealth'
import type { BusinessTransaction, TransactionHealth } from '../lib/api'

function health(over: Partial<TransactionHealth> = {}): TransactionHealth {
  return {
    normal: 0,
    slow: 0,
    very_slow: 0,
    stalled: 0,
    failed: 0,
    baseline_ns: 100e6,
    slow_ns: 300e6,
    very_slow_ns: 500e6,
    stalled_ns: 1000e6,
    ...over,
  }
}

function tx(calls: number, over: Partial<TransactionHealth> = {}): Pick<BusinessTransaction, 'calls' | 'health'> {
  return { calls, health: health(over) }
}

describe('txSegments', () => {
  it('drops the states that did not happen', () => {
    // Four invisible segments are four things a screen reader reads out for no
    // reason.
    const segments = txSegments(tx(100, { normal: 100 }))
    expect(segments).toHaveLength(1)
    expect(segments[0]!.state).toBe('normal')
    expect(segments[0]!.share).toBe(1)
  })

  it('has nothing to show for a transaction the API did not grade', () => {
    expect(txSegments({ calls: 100 })).toEqual([])
    expect(txSegments(tx(0))).toEqual([])
  })

  it('shares are of the calls that were made, so the bar fills the width', () => {
    const segments = txSegments(tx(200, { normal: 150, slow: 30, failed: 20 }))
    const total = segments.reduce((sum, segment) => sum + segment.share, 0)
    expect(total).toBeCloseTo(1)
  })
})

describe('txVerdict', () => {
  it('judges a row by the worst thing that happened to more than a rounding error', () => {
    // One stalled call in ten thousand is not a stalled transaction. A table
    // where every row is red ranks nothing.
    expect(txVerdict(tx(10_000, { normal: 9_999, stalled: 1 }))).toBe('normal')
    expect(txVerdict(tx(100, { normal: 97, stalled: 3 }))).toBe('stalled')
  })

  it('prefers failure to slowness when both are notable', () => {
    // A slow order is an order. A failed one is not.
    expect(txVerdict(tx(100, { normal: 80, slow: 10, failed: 10 }))).toBe('failed')
  })

  it('says nothing about a transaction it has no grades for', () => {
    expect(txVerdict({ calls: 10 })).toBeNull()
  })

  it('draws the line at one call in a hundred', () => {
    expect(TX_NOTABLE_SHARE).toBe(0.01)
    expect(txVerdict(tx(1000, { normal: 990, slow: 10 }))).toBe('slow')
    expect(txVerdict(tx(1000, { normal: 991, slow: 9 }))).toBe('normal')
  })
})
