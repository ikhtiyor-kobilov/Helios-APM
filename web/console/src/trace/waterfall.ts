import type { TraceSpan } from '../lib/api'

/*
 * Turning a bag of spans into the rows a waterfall draws.
 *
 * All of it is pure: the component decides pixels, this decides order, depth
 * and proportion. That split is what makes the awkward cases — an unsampled
 * parent, a child that outlives its root, a parent cycle from broken
 * instrumentation — testable rather than something you find during an
 * incident.
 *
 * Positions are fractions of the trace window rather than pixels, so a resize
 * is a re-render with the same numbers and no recomputation.
 */

/** An instant kept as milliseconds plus the nanoseconds inside that
 *  millisecond. Absolute nanoseconds since the epoch would exceed the safe
 *  integer range, and Date alone would round a 200 µs span to nothing. */
export interface Instant {
  ms: number
  subNs: number
}

const NS_PER_MS = 1_000_000

/** Parses an RFC 3339 timestamp without losing the sub-millisecond digits. */
export function parseInstant(iso: string): Instant {
  const ms = Date.parse(iso)
  if (!Number.isFinite(ms)) return { ms: NaN, subNs: 0 }

  const fraction = /\.(\d+)/.exec(iso)?.[1] ?? ''
  const nanos = Number(fraction.slice(0, 9).padEnd(9, '0') || '0')
  return { ms, subNs: nanos % NS_PER_MS }
}

/** Nanoseconds from `base` to `instant`. The result is a span's offset inside
 *  one trace, so it stays far below the safe integer range. */
export function relativeNs(instant: Instant, base: Instant): number {
  return (instant.ms - base.ms) * NS_PER_MS + (instant.subNs - base.subNs)
}

export interface WaterfallRow {
  span: TraceSpan
  depth: number
  /** Where the span starts in the trace window, 0..1. */
  offset: number
  /** How much of the trace window the span covers, 0..1. */
  width: number
  /** Nanoseconds from the start of the trace to the start of this span. */
  startNs: number
  /** Time the span did not spend inside a child, in nanoseconds. */
  selfNs: number
  /** How many children this span made. Fan-out: one call that becomes forty
   *  is a different shape of problem from one that becomes slow. */
  childCount: number
  /** The parent is not in this trace: it was not sampled, or the store has
   *  not caught up with it. The span is shown at the top level rather than
   *  dropped, because a missing parent is not a missing call. */
  orphan: boolean
  hasError: boolean
  /** Failed by waiting rather than outright. The two have different causes:
   *  a refused connection is the callee's problem, and a timeout is a
   *  disagreement between its latency and this caller's budget. */
  isTimeout: boolean
  /** Which attempt at this call this span is: 0 for the first, 1 for the
   *  first retry. Counted from the earlier siblings that made the same call,
   *  because nothing in OTLP marks a retry. */
  attempt: number
  /** On the critical path: the chain of spans that, made faster, would make
   *  the whole trace faster. A call running in parallel with a slower sibling
   *  is not on it, however slow it looks. */
  critical: boolean
  /** Nanoseconds of the trace this span is charged on the critical path: the
   *  time it was the one holding the request up. Sums to the root's duration. */
  criticalNs: number
}

/** The vocabulary that makes a failure a timeout. The same list the backend
 *  uses, kept in step by the test that reads both. */
const TIMEOUT_WORDS = [
  'timeout',
  'timed out',
  'deadline exceeded',
  'context deadline',
  'read timed out',
  'etimedout',
  'operation timed out',
]

function isTimeoutSpan(span: TraceSpan): boolean {
  if (span.http_status_code === 504) return true
  if (span.status !== 'error') return false
  const message = (span.status_message ?? '').toLowerCase()
  return TIMEOUT_WORDS.some((word) => message.includes(word))
}

/** What makes two spans attempts at the same call. Not the span id, obviously,
 *  and not the duration: a retry is the same operation against the same peer,
 *  issued again by the same parent. */
function callKey(span: TraceSpan): string {
  return [span.service, span.operation, span.peer_service ?? '', span.http_route ?? ''].join('\u0000')
}

export interface Waterfall {
  rows: WaterfallRow[]
  /** First instant in the trace, the origin of every offset. */
  start: Instant
  /** Width of the trace window in nanoseconds. */
  durationNs: number
  /** Services in the order they first appear, so colours stay stable down the
   *  page and between renders. */
  services: string[]
  maxDepth: number
  errorCount: number
}

interface Timed {
  span: TraceSpan
  start: Instant
  startNs: number
  endNs: number
}

export function buildWaterfall(spans: readonly TraceSpan[]): Waterfall {
  if (spans.length === 0) {
    return {
      rows: [],
      start: { ms: 0, subNs: 0 },
      durationNs: 0,
      services: [],
      maxDepth: 0,
      errorCount: 0,
    }
  }

  const parsed = spans.map((span) => ({ span, start: parseInstant(span.start) }))

  // The origin is the earliest span, which is not always the root: a root that
  // was sampled out, or a clock a few milliseconds behind, both put another
  // span first.
  let origin = parsed[0]!.start
  for (const { start } of parsed) {
    if (start.ms < origin.ms || (start.ms === origin.ms && start.subNs < origin.subNs)) {
      origin = start
    }
  }

  const timed: Timed[] = parsed.map(({ span, start }) => {
    const startNs = relativeNs(start, origin)
    return { span, start, startNs, endNs: startNs + Math.max(0, span.duration_ns) }
  })

  // The window runs to the last end, not to the root's end: an async handler
  // that outlives the request it was spawned from is exactly the thing a
  // waterfall is opened to see.
  const durationNs = timed.reduce((widest, item) => Math.max(widest, item.endNs), 0)

  const byId = new Map<string, Timed>()
  for (const item of timed) byId.set(item.span.span_id, item)

  const children = new Map<string, Timed[]>()
  const roots: Timed[] = []
  for (const item of timed) {
    const parent = item.span.parent_span_id
    if (parent && byId.has(parent) && parent !== item.span.span_id) {
      const siblings = children.get(parent)
      if (siblings) siblings.push(item)
      else children.set(parent, [item])
    } else {
      roots.push(item)
    }
  }

  for (const siblings of children.values()) siblings.sort(compare)
  roots.sort(compare)

  // Attempt numbers, decided before the walk because they are a property of a
  // span's position among its siblings rather than of the tree.
  const attempts = new Map<string, number>()
  for (const siblings of [...children.values(), roots]) {
    const madeSoFar = new Map<string, number>()
    for (const sibling of siblings) {
      const key = callKey(sibling.span)
      const before = madeSoFar.get(key) ?? 0
      attempts.set(sibling.span.span_id, before)
      madeSoFar.set(key, before + 1)
    }
  }

  const criticalNs = criticalPath(roots, children)

  const rows: WaterfallRow[] = []
  const seen = new Set<string>()
  const scale = durationNs > 0 ? 1 / durationNs : 0

  const walk = (item: Timed, depth: number, orphan: boolean) => {
    // A parent cycle is a real thing badly instrumented services produce. Stop
    // at the second visit rather than recursing until the stack gives out.
    if (seen.has(item.span.span_id)) return
    seen.add(item.span.span_id)

    const kids = children.get(item.span.span_id) ?? []
    rows.push({
      span: item.span,
      depth,
      offset: item.startNs * scale,
      width: Math.max(0, item.endNs - item.startNs) * scale,
      startNs: item.startNs,
      selfNs: selfTime(item, kids),
      childCount: kids.length,
      orphan,
      hasError: item.span.status === 'error',
      isTimeout: isTimeoutSpan(item.span),
      attempt: attempts.get(item.span.span_id) ?? 0,
      critical: criticalNs.has(item.span.span_id),
      criticalNs: criticalNs.get(item.span.span_id) ?? 0,
    })

    for (const child of kids) walk(child, depth + 1, false)
  }

  for (const root of roots) {
    walk(root, 0, Boolean(root.span.parent_span_id))
  }

  // Anything still unvisited is in a cycle that no root reaches. Show it at the
  // top level: a span the console cannot place is still evidence.
  for (const item of timed) {
    if (!seen.has(item.span.span_id)) walk(item, 0, true)
  }

  const services: string[] = []
  let errorCount = 0
  let maxDepth = 0
  for (const row of rows) {
    if (!services.includes(row.span.service)) services.push(row.span.service)
    if (row.hasError) errorCount += 1
    maxDepth = Math.max(maxDepth, row.depth)
  }

  return { rows, start: origin, durationNs, services, maxDepth, errorCount }
}

/** The critical path, walked backwards from the end of the longest root.
 *
 * At each step the child that finished last before the cursor is the one the
 * parent was waiting for; the gap between that child's end and the cursor is
 * the parent's own time. Then the cursor moves to that child's start and the
 * search repeats, so a child running entirely inside a slower sibling is never
 * reached. Returns each span on the path with the nanoseconds charged to it. */
function criticalPath(roots: readonly Timed[], children: ReadonlyMap<string, Timed[]>): Map<string, number> {
  const charged = new Map<string, number>()
  const root = roots.reduce<Timed | undefined>(
    (longest, item) => (!longest || item.endNs - item.startNs > longest.endNs - longest.startNs ? item : longest),
    undefined,
  )
  if (!root) return charged

  const charge = (item: Timed, ns: number) =>
    charged.set(item.span.span_id, (charged.get(item.span.span_id) ?? 0) + Math.max(0, ns))

  const walk = (item: Timed, bound: number, depth: number) => {
    charge(item, 0)
    let cursor = Math.min(item.endNs, bound)
    // The same guard the tree walk has: a parent cycle must not recurse forever.
    const kids = depth > 256 ? [] : (children.get(item.span.span_id) ?? [])
    while (cursor > item.startNs) {
      let next: Timed | undefined
      for (const kid of kids) {
        if (kid.startNs >= cursor || charged.has(kid.span.span_id)) continue
        if (!next || Math.min(kid.endNs, cursor) > Math.min(next.endNs, cursor)) next = kid
      }
      if (!next) break
      const end = Math.min(next.endNs, cursor)
      charge(item, cursor - end)
      walk(next, end, depth + 1)
      cursor = Math.max(next.startNs, item.startNs)
    }
    charge(item, cursor - item.startNs)
  }

  walk(root, root.endNs, 0)
  return charged
}

/** Sorts by start, then longest first, then by id so the order never depends on
 *  the order the store happened to return. */
function compare(a: Timed, b: Timed): number {
  return (
    a.startNs - b.startNs ||
    b.span.duration_ns - a.span.duration_ns ||
    a.span.span_id.localeCompare(b.span.span_id)
  )
}

/** Time the span spent outside its children.
 *
 * Children are merged before they are subtracted: two calls made in parallel
 * hold the parent for the width of their union, not for the sum of their
 * durations, and summing them is how self time goes negative on a service that
 * fans out. */
function selfTime(parent: Timed, children: readonly Timed[]): number {
  const own = Math.max(0, parent.endNs - parent.startNs)
  if (children.length === 0) return own

  const clipped = children
    .map((child) => ({
      from: Math.max(child.startNs, parent.startNs),
      to: Math.min(child.endNs, parent.endNs),
    }))
    .filter((interval) => interval.to > interval.from)
    .sort((a, b) => a.from - b.from)

  let covered = 0
  let from = -Infinity
  let to = -Infinity
  for (const interval of clipped) {
    if (interval.from > to) {
      if (to > from) covered += to - from
      from = interval.from
      to = interval.to
    } else {
      to = Math.max(to, interval.to)
    }
  }
  if (to > from) covered += to - from

  return Math.max(0, own - covered)
}

/** Drops the rows under a collapsed span. Depth is enough to find them: the
 *  rows are already in depth-first order, so a subtree is a contiguous run. */
export function visibleRows(
  rows: readonly WaterfallRow[],
  collapsed: ReadonlySet<string>,
): WaterfallRow[] {
  if (collapsed.size === 0) return [...rows]

  const visible: WaterfallRow[] = []
  let hiddenBelow: number | null = null

  for (const row of rows) {
    if (hiddenBelow !== null && row.depth > hiddenBelow) continue
    hiddenBelow = null
    visible.push(row)
    if (collapsed.has(row.span.span_id) && row.childCount > 0) hiddenBelow = row.depth
  }
  return visible
}

/** What the waterfall cannot show, counted so the page can say so.
 *
 * `orphans` are spans whose parent is not in the trace — sampled away, still
 * on its way, or dropped by an exporter. `skewed` are spans that start more
 * than a millisecond before their own parent did, which no call can do: the
 * two services' clocks disagree, and every offset between them is off by
 * that much. A trace with either is drawn as it is, and the page says why it
 * may look wrong rather than letting a reader trust it as complete.
 */
export function completeness(rows: readonly WaterfallRow[]): { orphans: number; skewed: number } {
  const start = new Map<string, number>()
  for (const row of rows) start.set(row.span.span_id, row.startNs)
  let orphans = 0
  let skewed = 0
  for (const row of rows) {
    if (row.orphan) orphans += 1
    const parent = row.span.parent_span_id ? start.get(row.span.parent_span_id) : undefined
    if (parent !== undefined && row.startNs < parent - NS_PER_MS) skewed += 1
  }
  return { orphans, skewed }
}
