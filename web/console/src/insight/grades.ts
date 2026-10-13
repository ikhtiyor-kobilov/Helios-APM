import type { RequestBreakdown, RequestBucket, RequestCategory } from '../lib/api'

/* Values only: a module constant holding a label would freeze the language
   that loaded first. Labels are `insight.category.<id>`. */
export const GRADE_VAR: Record<RequestCategory, string> = {
  normal: 'var(--grade-normal)',
  slow: 'var(--grade-slow)',
  very_slow: 'var(--grade-very-slow)',
  stalled: 'var(--grade-stalled)',
  error: 'var(--grade-error)',
  '5xx': 'var(--grade-error)',
  '4xx': 'var(--grade-4xx)',
  suspicious: 'var(--grade-suspicious)',
}

const EMPTY: RequestBreakdown = {
  calls: 0,
  normal: 0,
  slow: 0,
  very_slow: 0,
  stalled: 0,
  errors: 0,
  http_4xx: 0,
  http_5xx: 0,
  suspicious: 0,
  duration_sum_ns: 0,
  p50_ns: 0,
  p95_ns: 0,
  p99_ns: 0,
}

/**
 * Every bucket of the window, with the empty ones filled in as zero.
 *
 * The API returns only buckets that had requests; a chart drawn from that
 * alone joins 14:00 to 14:30 with a straight line and hides the half hour in
 * which nothing arrived — which is exactly the outage. Buckets are aligned to
 * the epoch, as ClickHouse's toStartOfInterval aligns them.
 */
export function fillRequestBuckets(series: RequestBucket[], from: string, to: string, stepSeconds: number): RequestBucket[] {
  const step = stepSeconds * 1000
  if (step <= 0) return series
  const start = Math.floor(Date.parse(from) / step) * step
  const end = Date.parse(to)
  if (!Number.isFinite(start) || !Number.isFinite(end) || (end - start) / step > 2000) return series

  const byTime = new Map(series.map((bucket) => [Date.parse(bucket.ts), bucket]))
  const out: RequestBucket[] = []
  for (let at = start; at < end; at += step) {
    out.push(byTime.get(at) ?? { ...EMPTY, ts: new Date(at).toISOString() })
  }
  return out
}

/** Mean duration, or null for a bucket with no requests: zero would be a
 *  measurement, and the chart leaves a gap for "nothing to measure". */
export function meanNs(b: RequestBreakdown): number | null {
  return b.calls > 0 ? b.duration_sum_ns / b.calls : null
}

/** The worst grade a bucket has any of — what a click on it most likely
 *  wants to see. */
export function worstCategory(b: RequestBreakdown): RequestCategory | '' {
  if (b.errors > 0) return 'error'
  if (b.stalled > 0) return 'stalled'
  if (b.very_slow > 0) return 'very_slow'
  if (b.slow > 0) return 'slow'
  return ''
}
