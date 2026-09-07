/*
 * Trace replay: the same waterfall, walked forward in time.
 *
 * A waterfall shows a trace as a shape. Replay shows it as a sequence — what
 * had started when the first error was thrown, what was still running when the
 * gateway gave up — which is the question asked at every incident review and
 * the one a static bar chart cannot answer.
 *
 * Everything here is pure. The cursor is nanoseconds from the start of the
 * trace, and nothing in this file decides how fast it moves.
 */

import type { TraceSpan } from '../lib/api'
import type { Waterfall, WaterfallRow } from './waterfall'

export type SpanPhase = 'pending' | 'running' | 'finished'

/** Where a span is at the cursor. `pending` is not the same as `finished`
 *  drawn faintly: a span that has not started yet did not contribute to
 *  anything the cursor is standing on. */
export function phaseAt(row: WaterfallRow, cursorNs: number): SpanPhase {
  const endNs = row.startNs + Math.max(0, row.span.duration_ns)
  if (cursorNs < row.startNs) return 'pending'
  if (cursorNs >= endNs) return 'finished'
  return 'running'
}

export type SpanFlag = 'error' | 'timeout' | 'slow' | null

/*
 * What is worth highlighting on a span, in the order the product spec asks for
 * it: an error outranks a timeout, and both outrank being merely slow.
 *
 * The timeout test is the twin of the one the API runs in ClickHouse
 * (`codeTimeoutExpr` in internal/storage/clickhouse/code.go): status text,
 * exception type, or a status code that only ever means one thing. The two are
 * written out separately because one runs in SQL, and keeping them in step
 * matters — a span the server counted as a timeout in a proof must not be
 * drawn as a plain error here.
 */
export function flagFor(row: WaterfallRow, slowThresholdNs: number): SpanFlag {
  const span = row.span
  if (isTimeout(span)) return 'timeout'
  if (span.status === 'error' || row.hasError) return 'error'
  if (row.selfNs >= slowThresholdNs && slowThresholdNs > 0) return 'slow'
  return null
}

function isTimeout(span: TraceSpan): boolean {
  const text = `${span.status_message ?? ''} ${span.attributes?.['exception.type'] ?? ''}`.toLowerCase()
  if (text.includes('timeout') || text.includes('deadline')) return true
  return span.http_status_code === 408 || span.http_status_code === 504
}

/*
 * "Slow" is a share of this trace, never an absolute duration.
 *
 * A 200ms span is the whole story in a 220ms checkout and noise in a
 * forty-second batch job, so the threshold is a share of the trace window —
 * self time, not total, because a parent that spent all its time waiting for a
 * child is not itself slow.
 */
export const SLOW_SHARE = 0.2

export function slowThresholdNs(waterfall: Waterfall): number {
  return waterfall.durationNs * SLOW_SHARE
}

export interface ReplayMark {
  atNs: number
  kind: 'first-bad' | 'root-cause' | 'error'
  label: string
  spanID: string
}

/*
 * The moments worth stopping on.
 *
 * The first bad event and the root-cause candidate come from the
 * investigation, which reasons over services rather than spans, so they are
 * matched here by span id when one is known and by service otherwise. Errors
 * are marked from the trace itself.
 *
 * Marks are sorted by time and deduplicated by span: one span that is both the
 * first bad event and an error is one mark, because two overlapping pins on a
 * timeline read as two separate failures.
 */
export function marksFor(
  waterfall: Waterfall,
  context: { firstBadSpanID?: string; firstBadService?: string; rootCauseService?: string } = {},
): ReplayMark[] {
  const marks = new Map<string, ReplayMark>()
  const claim = (row: WaterfallRow, kind: ReplayMark['kind'], label: string) => {
    const existing = marks.get(row.span.span_id)
    // first-bad outranks root-cause outranks error: the strongest claim about
    // a span is the one worth drawing.
    const rank = { 'first-bad': 3, 'root-cause': 2, error: 1 }
    if (existing && rank[existing.kind] >= rank[kind]) return
    marks.set(row.span.span_id, { atNs: row.startNs, kind, label, spanID: row.span.span_id })
  }

  for (const row of waterfall.rows) {
    if (row.span.status === 'error') {
      claim(row, 'error', `${row.span.service} ${row.span.operation} failed`)
    }
    if (context.rootCauseService && row.span.service === context.rootCauseService) {
      claim(row, 'root-cause', `${row.span.service} is the leading root-cause candidate`)
    }
    const isFirstBad =
      (context.firstBadSpanID && row.span.span_id === context.firstBadSpanID) ||
      (!context.firstBadSpanID &&
        context.firstBadService === row.span.service &&
        row.span.status === 'error')
    if (isFirstBad) {
      claim(row, 'first-bad', `first bad event: ${row.span.service} ${row.span.operation}`)
    }
  }

  return [...marks.values()].sort((a, b) => a.atNs - b.atNs)
}

/*
 * The cursor positions replay steps through.
 *
 * Every span start and every span end, deduplicated and in order — not an even
 * time step. A fixed step over a trace whose work is in its first 40ms spends
 * most of its frames watching nothing happen, and the moments an operator
 * wants to stop on are exactly the ones where something started or ended.
 */
export function replayStops(waterfall: Waterfall): number[] {
  const stops = new Set<number>([0])
  for (const row of waterfall.rows) {
    stops.add(row.startNs)
    stops.add(row.startNs + Math.max(0, row.span.duration_ns))
  }
  stops.add(waterfall.durationNs)
  return [...stops].sort((a, b) => a - b)
}

/** The stop at or before a cursor, so a scrub lands on an event rather than
 *  between two of them. */
export function stopAt(stops: number[], cursorNs: number): number {
  let best = stops.length > 0 ? stops[0]! : 0
  for (const stop of stops) {
    if (stop > cursorNs) break
    best = stop
  }
  return best
}

export interface ReplayFrame {
  cursorNs: number
  running: WaterfallRow[]
  finished: WaterfallRow[]
  /** Marks at or before the cursor. What has gone wrong *so far* — a timeline
   *  that shows the whole trace's failures at t=0 is not a replay. */
  marks: ReplayMark[]
}

export function frameAt(
  waterfall: Waterfall,
  marks: ReplayMark[],
  cursorNs: number,
): ReplayFrame {
  const running: WaterfallRow[] = []
  const finished: WaterfallRow[] = []
  for (const row of waterfall.rows) {
    const phase = phaseAt(row, cursorNs)
    if (phase === 'running') running.push(row)
    else if (phase === 'finished') finished.push(row)
  }
  return {
    cursorNs,
    running,
    finished,
    marks: marks.filter((mark) => mark.atNs <= cursorNs),
  }
}
