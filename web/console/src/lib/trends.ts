import type { ServiceTrend, TimeRangeJSON } from './api'
import { countGrid } from '../charts/buckets'

/*
 * Service trends, laid on one clock.
 *
 * The API sends each service only the buckets it reported in, so two rows'
 * points are not the same length or at the same times. A sparkline per row
 * needs every row on the same axis — a service that was silent for the first
 * half of the window must draw its line in the second half, not stretched
 * across the whole — and a total over the list needs each bucket's rows added
 * up, which only works once they share timestamps.
 */

export interface AlignedTrend {
  calls: number[]
  errors: number[]
  /** Null where the service reported nothing: no latency, not a fast one. */
  p95: (number | null)[]
}

export interface AlignedTrends {
  timestamps: string[]
  byService: Map<string, AlignedTrend>
}

export function alignTrends(
  trends: readonly ServiceTrend[],
  /** The response's window and step. With them every whole bucket is on the
   *  axis, including one no service reported in; without, only reported ones. */
  window?: { range: TimeRangeJSON; step_seconds: number },
): AlignedTrends {
  const grid = window ? countGrid(window.range, window.step_seconds) : null
  let timestamps: string[]
  if (grid) {
    timestamps = grid.map((at) => new Date(at).toISOString())
  } else {
    const times = new Set<string>()
    for (const trend of trends) for (const point of trend.points ?? []) times.add(point.timestamp)
    timestamps = [...times].sort((a, b) => Date.parse(a) - Date.parse(b))
  }
  // Keyed by instant, not by string: the grid writes .000Z, the API may not.
  const index = new Map(timestamps.map((at, i) => [Date.parse(at), i]))

  const byService = new Map<string, AlignedTrend>()
  for (const trend of trends) {
    const calls = new Array<number>(timestamps.length).fill(0)
    const errors = new Array<number>(timestamps.length).fill(0)
    const p95 = new Array<number | null>(timestamps.length).fill(null)
    for (const point of trend.points ?? []) {
      const i = index.get(Date.parse(point.timestamp))
      if (i === undefined) continue
      calls[i] = point.calls
      errors[i] = point.errors
      p95[i] = point.p95_ns
    }
    byService.set(trend.service, { calls, errors, p95 })
  }
  return { timestamps, byService }
}

/** The listed services' calls and error rate per bucket. A bucket with no
 *  calls has no error rate, and gets the one before it so the line does not
 *  dive to zero where nothing was measured. */
export function totalsOf(aligned: AlignedTrends, services: readonly string[]): { calls: number[]; errorRate: number[] } {
  const length = aligned.timestamps.length
  const calls = new Array<number>(length).fill(0)
  const errors = new Array<number>(length).fill(0)
  for (const name of services) {
    const trend = aligned.byService.get(name)
    if (!trend) continue
    for (let i = 0; i < length; i += 1) {
      calls[i]! += trend.calls[i]!
      errors[i]! += trend.errors[i]!
    }
  }
  const errorRate: number[] = []
  for (let i = 0; i < length; i += 1) {
    errorRate.push(calls[i]! > 0 ? errors[i]! / calls[i]! : (errorRate[i - 1] ?? 0))
  }
  return { calls, errorRate }
}
