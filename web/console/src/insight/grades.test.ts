import { describe, expect, it } from 'vitest'

import { fillRequestBuckets, meanNs, worstCategory } from './grades'
import type { RequestBucket } from '../lib/api'

const bucket = (ts: string, calls: number): RequestBucket => ({
  ts, calls, normal: calls, slow: 0, very_slow: 0, stalled: 0, errors: 0, http_4xx: 0, http_5xx: 0,
  suspicious: 0, duration_sum_ns: calls * 10, p50_ns: 0, p95_ns: 0, p99_ns: 0,
})

describe('fillRequestBuckets', () => {
  it('fills the gaps with zero, aligned to the epoch', () => {
    const filled = fillRequestBuckets(
      [bucket('2026-10-13T10:00:00Z', 4), bucket('2026-10-13T10:03:00Z', 2)],
      '2026-10-13T10:00:20Z',
      '2026-10-13T10:04:00Z',
      60,
    )
    expect(filled.map((b) => b.calls)).toEqual([4, 0, 0, 2])
    expect(filled[1]!.ts).toBe('2026-10-13T10:01:00.000Z')
  })
})

describe('meanNs and worstCategory', () => {
  it('gives an empty bucket no mean and no worst grade', () => {
    const empty = bucket('2026-10-13T10:00:00Z', 0)
    expect(meanNs(empty)).toBeNull()
    expect(worstCategory(empty)).toBe('')
    expect(worstCategory({ ...empty, calls: 3, slow: 1, errors: 1 })).toBe('error')
  })
})
