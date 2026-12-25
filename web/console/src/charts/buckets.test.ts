import { describe, expect, it } from 'vitest'

import { fillBuckets, fillLogVolume, fillTransactionPoints, hostSeries, metricChart, timeGrid } from './buckets'
import type { LogVolume, MetricResult, REDSeries, TransactionSeries } from '../lib/api'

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
      ['10:01', '10:02', '10:03', '10:04'].map((at) => Date.parse(`2026-10-13T${at}:00Z`)),
    )
    expect(filled.map((p) => p.calls)).toEqual([60, 0, 0, 0])
    expect(filled[1]!.calls_per_sec).toBe(0)
  })

  // Every live chart began at zero and ended at zero, whatever the traffic.
  it('leaves out an end bucket the window barely reaches', () => {
    const read = (from: string, to: string, step: number) =>
      fillBuckets({ ...series([]), range: { from, to }, step_seconds: step }).map((p) => p.timestamp.slice(11, 19))

    // The store reads a minute that starts in the window: 10:00 never has a row.
    expect(read('2026-10-13T10:00:30Z', '2026-10-13T10:03:10Z', 60)).toEqual(['10:01:00', '10:02:00'])
    expect(read('2026-10-13T10:00:00Z', '2026-10-13T10:02:40Z', 60)).toEqual(['10:00:00', '10:01:00', '10:02:00'])
    // Five minutes of which two are in the window are worth drawing.
    expect(read('2026-10-13T10:02:10Z', '2026-10-13T10:11:00Z', 300)).toEqual(['10:00:00', '10:05:00', '10:10:00'])
  })

  it('leaves a series it cannot place alone', () => {
    const odd = { ...series([point('2026-10-13T10:01:00Z', 60)]), step_seconds: 0 }
    expect(fillBuckets(odd)).toEqual(odd.points)

    const endless = { ...series([point('2026-10-13T10:01:00Z', 60)]), range: { from: '1970-01-01T00:00:00Z', to: '2026-10-13T10:05:00Z' } }
    expect(fillBuckets(endless)).toEqual(endless.points)
  })
})

const at = (hhmm: string) => `2026-10-13T${hhmm}:00Z`
const window5m = { from: '2026-10-13T10:00:30Z', to: '2026-10-13T10:05:00Z' }

describe('timeGrid', () => {
  it('lists every epoch-aligned bucket the window touches', () => {
    expect(timeGrid(window5m, 60)).toEqual(['10:00', '10:01', '10:02', '10:03', '10:04'].map((t) => Date.parse(at(t))))
  })

  it('refuses a window it cannot place', () => {
    expect(timeGrid(window5m, 0)).toBeNull()
    expect(timeGrid({ from: 'x', to: window5m.to }, 60)).toBeNull()
    expect(timeGrid({ from: '1970-01-01T00:00:00Z', to: window5m.to }, 60)).toBeNull()
  })
})

describe('fillLogVolume', () => {
  const volume = (points: LogVolume['points']): LogVolume => ({ range: window5m, step_seconds: 60, points })

  it('counts an empty minute as zero lines, so seven lines across a day are not one flat line', () => {
    const filled = fillLogVolume(volume([{ timestamp: at('10:01'), total: 1, errors: 0, warnings: 0 },
      { timestamp: at('10:04'), total: 1, errors: 1, warnings: 0 }]))

    expect(filled.map((p) => Date.parse(p.timestamp))).toEqual(['10:00', '10:01', '10:02', '10:03', '10:04'].map((t) => Date.parse(at(t))))
    expect(filled.map((p) => p.total)).toEqual([0, 1, 0, 0, 1])
    expect(filled.map((p) => p.errors)).toEqual([0, 0, 0, 0, 1])
  })

  it('keeps what it was given when the window cannot be placed, and draws nothing for no lines', () => {
    const odd = { ...volume([{ timestamp: at('10:01'), total: 1, errors: 0, warnings: 0 }]), step_seconds: 0 }
    expect(fillLogVolume(odd)).toEqual(odd.points)
    expect(fillLogVolume(volume(null))).toEqual([])
  })

  // The root-cause pattern history: a server older than its range field
  // sends none, and the sparkline then keeps the buckets it was given.
  it('keeps the points when the response names no range', () => {
    const points = [{ timestamp: at('10:01'), total: 3, errors: 3, warnings: 0 }]
    expect(fillLogVolume({ step_seconds: 60, points })).toEqual(points)
  })
})

describe('metricChart', () => {
  const result = (lines: MetricResult['lines'], step = 60): MetricResult => ({
    name: 'm', unit: '', kind: 'gauge', aggregation: 'avg', range: window5m, step_seconds: step, lines, truncated: false,
  })

  it('puts each line on the window grid, missing buckets as gaps rather than shifted values', () => {
    const chart = metricChart(result([
      { labels: { pod: 'a' }, points: [{ timestamp: at('10:00'), value: 1 }, { timestamp: at('10:01'), value: 2 }, { timestamp: at('10:02'), value: 3 }] },
      // Started late and skipped 10:03: its 5 is at 10:04, not under 10:01.
      { labels: { pod: 'b' }, points: [{ timestamp: at('10:02'), value: 4 }, { timestamp: at('10:04'), value: 5 }] },
    ]))

    expect(chart.timestamps).toHaveLength(5)
    expect(chart.values).toEqual([
      [1, 2, 3, null, null],
      [null, null, 4, null, 5],
    ])
  })

  it('falls back to the longest line when the window cannot be placed', () => {
    const chart = metricChart(result([{ labels: null, points: [{ timestamp: at('10:02'), value: 4 }] }], 0))
    expect(chart.timestamps).toEqual([at('10:02')])
    expect(chart.values).toEqual([[4]])
  })
})

describe('fillTransactionPoints', () => {
  it('draws a quiet minute as zero calls in every grade', () => {
    const tx = (timestamp: string, calls: number) => ({
      ...point(timestamp, calls), normal: calls, slow: 0, very_slow: 0, stalled: 0, failed: 0,
    })
    const series: TransactionSeries = { service: 's', name: 'GET /', range: window5m, step_seconds: 60, points: [tx(at('10:03'), 6)] }
    const filled = fillTransactionPoints(series)
    expect(filled.map((p) => p.calls)).toEqual([0, 0, 6, 0])
    expect(filled[0]).toMatchObject({ normal: 0, failed: 0, calls_per_sec: 0 })
  })
})

describe('hostSeries', () => {
  it('leaves a gap where the host did not report, rather than joining its neighbours', () => {
    const series = hostSeries([{ timestamp: at('10:00'), cpu: 0.5, memory: 0.4 }, { timestamp: at('10:04'), cpu: 0.9, memory: 0.6 }], window5m, 60)
    expect(series.cpu).toEqual([0.5, null, null, null, 0.9])
    expect(series.memory).toEqual([0.4, null, null, null, 0.6])
  })
})
