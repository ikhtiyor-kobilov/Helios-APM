/*
 * The usual range of a series: for each bucket, the 10th to 90th percentile
 * of the same bucket on each of the previous seven days.
 *
 * Same hour of the day, not the previous hour: traffic has a daily shape, and
 * 03:00 compared with the 02:00 before it calls the morning rise an anomaly.
 * Seven days rather than one, so one bad yesterday does not become today's
 * normal. Everything here is real past telemetry — where a day has no data
 * (retention, a new service) it simply is not a sample.
 */

import type { Series } from './scale'

export const DAY_MS = 24 * 3600 * 1000

/** Past days asked about. */
export const BASELINE_DAYS = 7

/** Fewer samples than this and a bucket has no usual range: two days do not
 *  make a habit. */
export const MIN_SAMPLES = 3

/** The widest window a band is drawn for: past a day, "the same hour on the
 *  previous days" overlaps the window itself. */
export const MAX_BASELINE_SECONDS = 24 * 3600

/** One past day's series, by bucket start in epoch milliseconds. */
export interface PastDay {
  daysBack: number
  values: ReadonlyMap<number, number | null>
}

export interface Band {
  lower: Series
  upper: Series
}

/** Linear-interpolated quantile of a sorted list. */
export function quantile(sorted: readonly number[], q: number): number {
  if (sorted.length === 0) return NaN
  const at = (sorted.length - 1) * q
  const low = Math.floor(at)
  const high = Math.ceil(at)
  return sorted[low]! + (sorted[high]! - sorted[low]!) * (at - low)
}

export function baselineBand(bucketStarts: readonly number[], days: readonly PastDay[]): Band {
  const lower: (number | null)[] = []
  const upper: (number | null)[] = []
  for (const at of bucketStarts) {
    const samples: number[] = []
    for (const day of days) {
      const value = day.values.get(at - day.daysBack * DAY_MS)
      if (value !== null && value !== undefined && Number.isFinite(value)) samples.push(value)
    }
    if (samples.length < MIN_SAMPLES) {
      lower.push(null)
      upper.push(null)
      continue
    }
    samples.sort((a, b) => a - b)
    lower.push(quantile(samples, 0.1))
    upper.push(quantile(samples, 0.9))
  }
  return { lower, upper }
}

/**
 * The buckets that left the band: above it by a fifth, or — where falling is
 * news too, as for traffic — below it by a fifth. The margin keeps a value a
 * hair over a narrow band from ringing every quiet night.
 */
export function outsideBand(
  values: Series,
  band: Band,
  { below = false, minDelta = 0 }: { below?: boolean; /** How far past the edge counts at all: an error
     *  rate of 0.1% over a band of zero is not news. */ minDelta?: number } = {},
): number[] {
  const out: number[] = []
  values.forEach((value, index) => {
    const low = band.lower[index]
    const high = band.upper[index]
    if (value === null || value === undefined || low === null || low === undefined || high === null || high === undefined) return
    if (value > high * 1.2 && value - high > minDelta) out.push(index)
    else if (below && value < low * 0.8 && low - value > minDelta) out.push(index)
  })
  return out
}
