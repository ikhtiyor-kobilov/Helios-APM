import { describe, expect, it } from 'vitest'

import { DAY_MS, baselineBand, outsideBand, quantile } from './baseline'

const T0 = Date.parse('2026-12-12T10:00:00Z')
const STEP = 60_000

function day(daysBack: number, values: (number | null)[]) {
  return { daysBack, values: new Map(values.map((v, i) => [T0 + i * STEP - daysBack * DAY_MS, v])) }
}

describe('quantile', () => {
  it('interpolates', () => {
    expect(quantile([1, 2, 3, 4, 5], 0.5)).toBe(3)
    expect(quantile([0, 10], 0.1)).toBe(1)
  })
})

describe('baselineBand', () => {
  const starts = [T0, T0 + STEP]

  it('takes the 10th–90th percentile of the same bucket on past days', () => {
    const days = [1, 2, 3, 4, 5, 6, 7].map((d) => day(d, [d * 10, 5]))
    const band = baselineBand(starts, days)
    expect(band.lower[0]).toBeCloseTo(16)
    expect(band.upper[0]).toBeCloseTo(64)
    expect(band.lower[1]).toBe(5)
    expect(band.upper[1]).toBe(5)
  })

  it('leaves a bucket without a range when too few days have data', () => {
    const band = baselineBand(starts, [day(1, [1, null]), day(2, [2, null]), day(3, [3, 1])])
    expect(band.lower).toEqual([quantile([1, 2, 3], 0.1), null])
  })
})

describe('outsideBand', () => {
  const band = { lower: [10, 10, 10, null], upper: [20, 20, 20, null] }

  it('rings what rose past the band by a fifth, and what fell only when asked', () => {
    expect(outsideBand([25, 23, 5, 999], band)).toEqual([0])
    expect(outsideBand([25, 23, 5, 999], band, { below: true })).toEqual([0, 2])
  })

  it('ignores a rise smaller than the floor', () => {
    expect(outsideBand([0.004], { lower: [0], upper: [0] })).toEqual([0])
    expect(outsideBand([0.004], { lower: [0], upper: [0] }, { minDelta: 0.01 })).toEqual([])
  })
})
