import { describe, expect, it } from 'vitest'

import { fillBuckets } from './buckets'
import type { REDSeries } from '../lib/api'

const point = (timestamp: string, calls: number) => ({
  timestamp,
  calls,
  errors: 0,
  error_rate: 0,
  calls_per_sec: calls / 60,
  latency: { p50_ns: 1, p95_ns: 2, p99_ns: 3 },
})

const series = (points: REDSeries['points']): REDSeries => ({
  service: '',
  range: { from: '2026-10-13T10:00:30Z', to: '2026-10-13T10:05:00Z' },
  step_seconds: 60,
  points,
})

describe('fillBuckets', () => {
  it('draws the whole window, so traffic that stopped is a drop to zero rather than a shorter axis', () => {
    const filled = fillBuckets(series([point('2026-10-13T10:01:00Z', 60)]))

    expect(filled.map((p) => Date.parse(p.timestamp))).toEqual(
      ['10:00', '10:01', '10:02', '10:03', '10:04'].map((at) => Date.parse(`2026-10-13T${at}:00Z`)),
    )
    expect(filled.map((p) => p.calls)).toEqual([0, 60, 0, 0, 0])
    expect(filled[2]!.calls_per_sec).toBe(0)
  })

  it('leaves a series it cannot place alone', () => {
    const odd = { ...series([point('2026-10-13T10:01:00Z', 60)]), step_seconds: 0 }
    expect(fillBuckets(odd)).toEqual(odd.points)

    const endless = { ...series([point('2026-10-13T10:01:00Z', 60)]), range: { from: '1970-01-01T00:00:00Z', to: '2026-10-13T10:05:00Z' } }
    expect(fillBuckets(endless)).toEqual(endless.points)
  })
})
