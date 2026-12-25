import { describe, expect, it } from 'vitest'

import { alignTrends, totalsOf } from './trends'

const at = (minute: number) => new Date(Date.UTC(2026, 9, 30, 12, minute)).toISOString()
const point = (minute: number, calls: number, errors = 0, p95 = 1_000_000) => ({ timestamp: at(minute), calls, errors, p95_ns: p95 })

describe('alignTrends', () => {
  it('puts every service on the same clock', () => {
    const aligned = alignTrends([
      { service: 'checkout', points: [point(0, 10), point(1, 12), point(2, 9)] },
      // Quiet for the first minute: its line belongs to the last two.
      { service: 'cart', points: [point(1, 4), point(2, 5)] },
    ])
    expect(aligned.timestamps).toEqual([at(0), at(1), at(2)])
    expect(aligned.byService.get('cart')!.calls).toEqual([0, 4, 5])
    expect(aligned.byService.get('cart')!.p95).toEqual([null, 1_000_000, 1_000_000])
  })

  it('keeps a minute every service was quiet in, given the window grid', () => {
    const aligned = alignTrends([{ service: 'a', points: [point(0, 3), point(2, 1)] }], {
      range: { from: at(0), to: at(4) },
      step_seconds: 60,
    })
    expect(aligned.timestamps.map(Date.parse)).toEqual([0, 1, 2, 3].map((m) => Date.parse(at(m))))
    expect(aligned.byService.get('a')!.calls).toEqual([3, 0, 1, 0])
  })

  // Every sparkline ended in a fall: the minute that had just begun.
  it('leaves out the ends of the window that are not whole buckets', () => {
    const aligned = alignTrends([{ service: 'a', points: [point(1, 9), point(2, 9), point(3, 2)] }], {
      range: { from: new Date(Date.parse(at(0)) + 20_000).toISOString(), to: new Date(Date.parse(at(3)) + 20_000).toISOString() },
      step_seconds: 60,
    })
    expect(aligned.byService.get('a')!.calls).toEqual([9, 9])
  })

  it('sorts buckets by time whatever order they came in', () => {
    const aligned = alignTrends([{ service: 'a', points: [point(2, 1), point(0, 3)] }])
    expect(aligned.timestamps).toEqual([at(0), at(2)])
    expect(aligned.byService.get('a')!.calls).toEqual([3, 1])
  })
})

describe('totalsOf', () => {
  const aligned = alignTrends([
    { service: 'checkout', points: [point(0, 10, 1), point(1, 0), point(2, 20, 4)] },
    { service: 'cart', points: [point(0, 10, 1), point(2, 20)] },
    { service: 'elsewhere', points: [point(0, 1000, 1000)] },
  ])

  it('adds up only the services asked for', () => {
    expect(totalsOf(aligned, ['checkout', 'cart']).calls).toEqual([20, 0, 40])
  })

  it('carries the error rate over a bucket with no calls', () => {
    expect(totalsOf(aligned, ['checkout', 'cart']).errorRate).toEqual([0.1, 0.1, 0.1])
  })
})
