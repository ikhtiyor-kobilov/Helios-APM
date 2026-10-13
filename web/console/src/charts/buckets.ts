import type { REDPoint, REDSeries } from '../lib/api'

/** The API's own ceiling on a series (maxSeriesBuckets): past it the window
 *  and step did not come from a chart request, and the series is left alone. */
const MAX_BUCKETS = 5000

/**
 * Every bucket of the window, the empty ones as zero calls.
 *
 * The store returns only the buckets that had spans in them, so a service that
 * stopped answering forty minutes ago came back as a series that simply ended —
 * and the chart drew its axis to the last point, hiding the one thing an
 * operator most needs to see. A bucket with no calls has a rate of zero and no
 * error rate or latency; the chart turns those into gaps itself.
 */
export function fillBuckets(series: REDSeries): REDPoint[] {
  const step = series.step_seconds * 1000
  const from = Date.parse(series.range.from)
  const to = Date.parse(series.range.to)
  if (!(step > 0) || Number.isNaN(from) || Number.isNaN(to) || to <= from) return series.points
  if ((to - from) / step > MAX_BUCKETS) return series.points

  const byTime = new Map(series.points.map((point) => [Date.parse(point.timestamp), point]))
  const filled: REDPoint[] = []
  // Buckets are aligned to the epoch, as the store aligns them.
  for (let at = Math.floor(from / step) * step; at < to; at += step) {
    filled.push(
      byTime.get(at) ?? {
        timestamp: new Date(at).toISOString(),
        calls: 0,
        errors: 0,
        error_rate: 0,
        calls_per_sec: 0,
        latency: { p50_ns: 0, p95_ns: 0, p99_ns: 0 },
      },
    )
  }
  return filled
}
