import type { TraceSummary } from '../lib/api'
import type { Waterfall, WaterfallRow } from './waterfall'

/*
 * Two traces of the same request, side by side: where did the time go that
 * one of them spent and the other did not?
 *
 * Spans are matched by their call path — service and operation, from the
 * root down — not by id, which two traces never share. Each path's time on the
 * critical path is the measure: critical time sums to the root's duration, so
 * the per-path differences add up to the whole difference between the two
 * traces, and the list ranks exactly the calls that made one of them slower.
 * Raw duration would not: a slow call running beside a slower one cost
 * nothing.
 */

export interface CallStats {
  calls: number
  durationNs: number
  selfNs: number
  criticalNs: number
  errors: number
  /** The first span on this path, to open it in its own trace. */
  firstSpanId: string
}

export interface CallDiff {
  /** The call path, root first, as "service › operation" steps. */
  path: string[]
  service: string
  operation: string
  depth: number
  /** Null where the path did not happen in that trace at all. */
  slow: CallStats | null
  base: CallStats | null
  /** Critical time in the slow trace minus the baseline's. */
  deltaNs: number
}

export interface TraceComparison {
  slowNs: number
  baseNs: number
  deltaNs: number
  /** Ranked by how much of the difference each call path accounts for. */
  diffs: CallDiff[]
}

const STEP = ' › '

interface ProfiledPath {
  path: string[]
  service: string
  operation: string
  depth: number
  stats: CallStats
}

/** Every call path in a trace, with what it did there summed. */
export function callProfile(rows: readonly WaterfallRow[]): Map<string, ProfiledPath> {
  const out = new Map<string, ProfiledPath>()
  const stack: string[] = []
  for (const row of rows) {
    // Rows come parents first, so the stack holds this row's ancestors once
    // it is cut back to the row's depth.
    stack.length = row.depth
    stack.push(`${row.span.service}${STEP}${row.span.operation}`)
    const key = stack.join('\n')
    const existing = out.get(key)
    const failed = row.hasError ? 1 : 0
    if (existing) {
      existing.stats.calls++
      existing.stats.durationNs += row.span.duration_ns
      existing.stats.selfNs += row.selfNs
      existing.stats.criticalNs += row.criticalNs
      existing.stats.errors += failed
      continue
    }
    out.set(key, {
      path: [...stack],
      service: row.span.service,
      operation: row.span.operation,
      depth: row.depth,
      stats: {
        calls: 1,
        durationNs: row.span.duration_ns,
        selfNs: row.selfNs,
        criticalNs: row.criticalNs,
        errors: failed,
        firstSpanId: row.span.span_id,
      },
    })
  }
  return out
}

export function compareTraces(slow: Waterfall, base: Waterfall): TraceComparison {
  const a = callProfile(slow.rows)
  const b = callProfile(base.rows)
  const diffs: CallDiff[] = []
  for (const key of new Set([...a.keys(), ...b.keys()])) {
    const left = a.get(key)
    const right = b.get(key)
    const shape = (left ?? right)!
    diffs.push({
      path: shape.path,
      service: shape.service,
      operation: shape.operation,
      depth: shape.depth,
      slow: left?.stats ?? null,
      base: right?.stats ?? null,
      deltaNs: (left?.stats.criticalNs ?? 0) - (right?.stats.criticalNs ?? 0),
    })
  }
  diffs.sort((x, y) => Math.abs(y.deltaNs) - Math.abs(x.deltaNs) || x.depth - y.depth)
  return { slowNs: slow.durationNs, baseNs: base.durationNs, deltaNs: slow.durationNs - base.durationNs, diffs }
}

/** What changed on one path, in one word the page can say. */
export type DiffKind = 'only-slow' | 'only-base' | 'more-calls' | 'fewer-calls' | 'failed' | 'slower' | 'faster' | 'same'

export function diffKind(diff: CallDiff, tolerance = 0.05): DiffKind {
  if (!diff.base) return 'only-slow'
  if (!diff.slow) return 'only-base'
  if (diff.slow.errors > diff.base.errors) return 'failed'
  if (diff.slow.calls > diff.base.calls) return 'more-calls'
  if (diff.slow.calls < diff.base.calls) return 'fewer-calls'
  const scale = Math.max(diff.slow.criticalNs, diff.base.criticalNs, 1)
  if (Math.abs(diff.deltaNs) / scale <= tolerance) return 'same'
  return diff.deltaNs > 0 ? 'slower' : 'faster'
}

/**
 * The trace to hold one up against: the median of the same request's
 * successful traces, never the trace itself. Null when there is none.
 */
export function pickBaseline(candidates: readonly TraceSummary[], exclude: string): TraceSummary | null {
  const others = candidates.filter((c) => c.trace_id !== exclude && c.error_count === 0)
  if (others.length === 0) return null
  const sorted = [...others].sort((x, y) => x.duration_ns - y.duration_ns)
  return sorted[Math.floor((sorted.length - 1) / 2)]!
}
