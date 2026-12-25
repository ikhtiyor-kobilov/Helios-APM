import type {
  HostPoint,
  LogVolume,
  LogVolumePoint,
  MetricResult,
  REDPoint,
  REDSeries,
  TimeRangeJSON,
  TransactionPoint,
  TransactionSeries,
} from '../lib/api'

/** The API's own ceiling on a series (maxSeriesBuckets): past it the window
 *  and step did not come from a chart request, and the series is left alone. */
const MAX_BUCKETS = 5000

/**
 * The start of every bucket the window touches, in epoch milliseconds, or null
 * when the window and step cannot be placed.
 *
 * Every store query buckets with intDiv(unix time, step) * step, so the grid is
 * aligned to the epoch, not to the window's start. The store returns only the
 * buckets that had something in them, and the chart places points by index, not
 * by time: without this grid a quiet minute is not drawn at all, the minutes on
 * either side of it are drawn next to each other, and the axis starts at the
 * first point instead of at the window's start.
 */
export function timeGrid(range: TimeRangeJSON | undefined, stepSeconds: number | undefined): number[] | null {
  const step = (stepSeconds ?? 0) * 1000
  const from = Date.parse(range?.from ?? '')
  const to = Date.parse(range?.to ?? '')
  if (!(step > 0) || Number.isNaN(from) || Number.isNaN(to) || to <= from) return null
  if ((to - from) / step > MAX_BUCKETS) return null

  const grid: number[] = []
  for (let at = Math.floor(from / step) * step; at < to; at += step) grid.push(at)
  return grid
}

/** What the rollups behind a rate are kept by. */
const ROLLUP_MS = 60_000
/** The least of a bucket worth drawing (minRateWindow in the store). */
const MIN_RATE_MS = 30_000

/**
 * The grid of a series of rates: the window's buckets less an end one the
 * window barely reaches.
 *
 * A minute is read when it starts inside the window, so a first bucket with no
 * whole minute left in it never has a row, and a last one that began seconds
 * ago has next to none. Filled with zeros, both were drawn as an outage at the
 * edges of a chart of steady traffic.
 */
function rateGrid(range: TimeRangeJSON | undefined, stepSeconds: number | undefined): number[] | null {
  const grid = timeGrid(range, stepSeconds)
  if (!grid) return null
  const step = stepSeconds! * 1000
  const firstMinute = Math.ceil(Date.parse(range!.from) / ROLLUP_MS) * ROLLUP_MS
  const to = Date.parse(range!.to)
  const drawn = grid.filter((at) => at + step > firstMinute && to - at >= Math.min(step, MIN_RATE_MS))
  return drawn.length > 0 ? drawn : grid
}

/** The grid of a series of counts: only buckets the window covers whole. A
 *  count cannot be scaled up the way a rate is, and half a minute of calls
 *  beside whole ones is a dip that never happened. */
export function countGrid(range: TimeRangeJSON | undefined, stepSeconds: number | undefined): number[] | null {
  const grid = timeGrid(range, stepSeconds)
  if (!grid) return null
  const from = Date.parse(range!.from)
  const to = Date.parse(range!.to)
  const whole = grid.filter((at) => at >= from && at + stepSeconds! * 1000 <= to)
  return whole.length > 0 ? whole : grid
}

/** Each grid bucket's point, undefined where the store had none. */
function onGrid<T extends { timestamp: string }>(grid: number[], points: readonly T[]): (T | undefined)[] {
  const byTime = new Map(points.map((point) => [Date.parse(point.timestamp), point]))
  return grid.map((at) => byTime.get(at))
}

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
  const grid = rateGrid(series.range, series.step_seconds)
  if (!grid) return series.points

  return onGrid(grid, series.points).map(
    (point, i) =>
      point ?? {
        timestamp: new Date(grid[i]!).toISOString(),
        calls: 0,
        errors: 0,
        error_rate: 0,
        calls_per_sec: 0,
        latency: { p50_ns: 0, p95_ns: 0, p99_ns: 0 },
      },
  )
}

/**
 * The log histogram over the whole window, an empty bucket as zero lines.
 *
 * A count has a true zero, so a quiet minute is a zero and not a gap: seven
 * lines spread over a day are seven spikes, not one flat line at 1.
 */
export function fillLogVolume(
  volume: Pick<LogVolume, 'step_seconds' | 'points'> & { range?: LogVolume['range'] },
): LogVolumePoint[] {
  const points = volume.points ?? []
  const grid = timeGrid(volume.range, volume.step_seconds)
  // No lines at all is the page's empty state, not a window of zeros.
  if (!grid || points.length === 0) return points

  return onGrid(grid, points).map(
    (point, i) => point ?? { timestamp: new Date(grid[i]!).toISOString(), total: 0, errors: 0, warnings: 0 },
  )
}

/**
 * A metric query's lines on one shared axis, a bucket a line did not report as
 * null.
 *
 * Not zero: a gauge that did not report has no value, and drawing it at zero
 * would chart an outage that never happened. The chart leaves a null as a gap.
 * Each line is placed by its own timestamps, so one that started late or
 * skipped a bucket is not shifted onto another line's buckets.
 */
export function metricChart(result: MetricResult): { timestamps: string[]; values: (number | null)[][] } {
  const lines = result.lines ?? []
  const grid = timeGrid(result.range, result.step_seconds)

  if (!grid) {
    // Unplaceable: the longest line carries the axis, as before the grid.
    let longest: string[] = []
    for (const line of lines) {
      const points = line.points ?? []
      if (points.length > longest.length) longest = points.map((p) => p.timestamp)
    }
    return { timestamps: longest, values: lines.map((line) => (line.points ?? []).map((p) => p.value)) }
  }

  return {
    timestamps: grid.map((at) => new Date(at).toISOString()),
    values: lines.map((line) => onGrid(grid, line.points ?? []).map((point) => point?.value ?? null)),
  }
}

/** One transaction's series over the whole window, a quiet bucket as zero
 *  calls in every grade. The page turns latency and error rate into gaps
 *  where there were no calls, as the service charts do. */
export function fillTransactionPoints(series: TransactionSeries): TransactionPoint[] {
  const grid = rateGrid(series.range, series.step_seconds)
  if (!grid) return series.points

  return onGrid(grid, series.points).map(
    (point, i) =>
      point ?? {
        timestamp: new Date(grid[i]!).toISOString(),
        calls: 0,
        errors: 0,
        error_rate: 0,
        calls_per_sec: 0,
        latency: { p50_ns: 0, p95_ns: 0, p99_ns: 0 },
        normal: 0,
        slow: 0,
        very_slow: 0,
        stalled: 0,
        failed: 0,
      },
  )
}

/** A host's CPU and memory on the window grid. Gauges: a bucket the agent did
 *  not report in has no value, so it is a gap, not a zero. */
export function hostSeries(
  points: readonly HostPoint[],
  range: TimeRangeJSON,
  stepSeconds: number,
): { cpu: (number | null)[]; memory: (number | null)[] } {
  const grid = timeGrid(range, stepSeconds)
  const slots = grid ? onGrid(grid, points) : points
  return { cpu: slots.map((p) => p?.cpu ?? null), memory: slots.map((p) => p?.memory ?? null) }
}
