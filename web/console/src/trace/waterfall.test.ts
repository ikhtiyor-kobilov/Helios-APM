import { describe, expect, it } from 'vitest'

import type { TraceSpan } from '../lib/api'
import { buildWaterfall, completeness, parseInstant, relativeNs, visibleRows } from './waterfall'

/*
 * The waterfall is where a trace stops being a list and becomes an
 * explanation, so the rules it applies to a partial or malformed trace matter
 * as much as the ones it applies to a clean one. Sampling drops parents,
 * clocks disagree between hosts, and a broken instrumentation can produce a
 * parent cycle; none of those may lose a span or hang the page.
 */

function span(overrides: Partial<TraceSpan> & { span_id: string }): TraceSpan {
  return {
    parent_span_id: '',
    service: 'checkout',
    service_version: 'v1',
    operation: 'POST /checkout',
    kind: 'server',
    start: '2026-09-02T10:00:00.000000000Z',
    duration_ns: 1_000_000,
    status: 'ok',
    ...overrides,
  }
}

/** Shorthand: a span starting `offsetMs` into the trace, lasting `durationMs`. */
function at(id: string, parent: string, offsetMs: number, durationMs: number): TraceSpan {
  const start = new Date(Date.parse('2026-09-02T10:00:00.000Z') + offsetMs).toISOString()
  return span({
    span_id: id,
    parent_span_id: parent,
    start,
    duration_ns: durationMs * 1_000_000,
  })
}

describe('parseInstant', () => {
  it('keeps the sub-millisecond digits the API sends', () => {
    const instant = parseInstant('2026-09-02T10:00:00.123456789Z')

    expect(instant.ms).toBe(Date.parse('2026-09-02T10:00:00.123Z'))
    expect(instant.subNs).toBe(456_789)
  })

  it('reads a timestamp with no fraction at all', () => {
    expect(parseInstant('2026-09-02T10:00:00Z').subNs).toBe(0)
  })

  it('measures a microsecond gap that milliseconds would round away', () => {
    const from = parseInstant('2026-09-02T10:00:00.000100000Z')
    const to = parseInstant('2026-09-02T10:00:00.000300000Z')

    expect(relativeNs(to, from)).toBe(200_000)
  })
})

describe('buildWaterfall', () => {
  it('nests each span under its parent, deepening one level at a time', () => {
    const { rows } = buildWaterfall([
      at('a', '', 0, 100),
      at('b', 'a', 10, 40),
      at('c', 'b', 20, 10),
    ])

    expect(rows.map((row) => [row.span.span_id, row.depth])).toEqual([
      ['a', 0],
      ['b', 1],
      ['c', 2],
    ])
  })

  it('orders siblings by when they started, not by arrival order', () => {
    const { rows } = buildWaterfall([
      at('root', '', 0, 100),
      at('late', 'root', 60, 10),
      at('early', 'root', 5, 10),
    ])

    expect(rows.map((row) => row.span.span_id)).toEqual(['root', 'early', 'late'])
  })

  it('places a span in the trace window as a fraction of its width', () => {
    const { rows, durationNs } = buildWaterfall([at('root', '', 0, 100), at('half', 'root', 50, 25)])

    expect(durationNs).toBe(100_000_000)
    const child = rows[1]!
    expect(child.offset).toBeCloseTo(0.5, 6)
    expect(child.width).toBeCloseTo(0.25, 6)
  })

  it('treats a span whose parent was not sampled as a root, and says so', () => {
    const { rows } = buildWaterfall([at('orphan', 'missing-parent', 0, 10)])

    expect(rows).toHaveLength(1)
    expect(rows[0]!.depth).toBe(0)
    expect(rows[0]!.orphan).toBe(true)
  })

  it('keeps every span when instrumentation reports a parent cycle', () => {
    const { rows } = buildWaterfall([at('x', 'y', 0, 10), at('y', 'x', 1, 8)])

    expect(rows.map((row) => row.span.span_id).sort()).toEqual(['x', 'y'])
  })

  it('spans the window from the first start to the last end, root or not', () => {
    // The root ends early; a child outlives it, as an async handler does.
    const { durationNs } = buildWaterfall([at('root', '', 0, 20), at('async', 'root', 10, 90)])

    expect(durationNs).toBe(100_000_000)
  })

  it('reports self time as the parent minus the time its children held', () => {
    const { rows } = buildWaterfall([
      at('root', '', 0, 100),
      at('one', 'root', 10, 20),
      at('two', 'root', 40, 20),
    ])

    expect(rows[0]!.selfNs).toBe(60_000_000)
  })

  it('counts overlapping children once, so self time is never negative', () => {
    const { rows } = buildWaterfall([
      at('root', '', 0, 50),
      at('one', 'root', 0, 50),
      at('two', 'root', 0, 50),
    ])

    expect(rows[0]!.selfNs).toBe(0)
  })

  it('flags a span that failed and the services it saw, in first-seen order', () => {
    const { rows, services } = buildWaterfall([
      at('root', '', 0, 100),
      span({
        span_id: 'db',
        parent_span_id: 'root',
        service: 'payment',
        status: 'error',
        start: '2026-09-02T10:00:00.010Z',
        duration_ns: 5_000_000,
      }),
    ])

    expect(services).toEqual(['checkout', 'payment'])
    expect(rows[1]!.hasError).toBe(true)
  })

  it('is empty, not broken, for a trace whose spans all fell outside the store', () => {
    const empty = buildWaterfall([])

    expect(empty.rows).toEqual([])
    expect(empty.durationNs).toBe(0)
  })
})

describe('visibleRows', () => {
  it('hides the whole subtree under a collapsed span', () => {
    const { rows } = buildWaterfall([
      at('root', '', 0, 100),
      at('branch', 'root', 10, 50),
      at('leaf', 'branch', 20, 10),
      at('sibling', 'root', 70, 10),
    ])

    const visible = visibleRows(rows, new Set(['branch']))

    expect(visible.map((row) => row.span.span_id)).toEqual(['root', 'branch', 'sibling'])
  })

  it('returns every row when nothing is collapsed', () => {
    const { rows } = buildWaterfall([at('root', '', 0, 10), at('child', 'root', 1, 2)])

    expect(visibleRows(rows, new Set())).toHaveLength(2)
  })
})

describe('retries and timeouts', () => {
  it('numbers repeated calls to the same operation as attempts', () => {
    const parent = span({ span_id: 'root', operation: 'POST /checkout' })
    const first = span({
      span_id: 'a', parent_span_id: 'root', kind: 'client',
      operation: 'POST /charge', start: '2026-09-02T10:00:00.100000000Z',
    })
    const second = span({
      span_id: 'b', parent_span_id: 'root', kind: 'client',
      operation: 'POST /charge', start: '2026-09-02T10:00:00.200000000Z',
    })
    const other = span({
      span_id: 'c', parent_span_id: 'root', kind: 'client',
      operation: 'GET /inventory', start: '2026-09-02T10:00:00.300000000Z',
    })

    const rows = buildWaterfall([parent, first, second, other]).rows
    const byId = new Map(rows.map((row) => [row.span.span_id, row]))

    // The first call is not a retry. Numbering it 1 would report a retry on
    // every request the system makes.
    expect(byId.get('a')?.attempt).toBe(0)
    expect(byId.get('b')?.attempt).toBe(1)
    // A different operation is a different call, not the second attempt at
    // this one.
    expect(byId.get('c')?.attempt).toBe(0)
  })

  it('separates a call that timed out from one that failed outright', () => {
    const timedOut = span({
      span_id: 'a', status: 'error', status_message: 'context deadline exceeded',
    })
    const gateway = span({ span_id: 'b', status: 'error', http_status_code: 504 })
    const refused = span({
      span_id: 'c', status: 'error', status_message: 'connection refused',
    })

    const rows = buildWaterfall([timedOut, gateway, refused]).rows
    const byId = new Map(rows.map((row) => [row.span.span_id, row]))

    expect(byId.get('a')?.isTimeout).toBe(true)
    expect(byId.get('b')?.isTimeout).toBe(true)
    expect(byId.get('c')?.isTimeout).toBe(false)
  })
})

describe('completeness', () => {
  it('counts spans without their parent and children that start before it', () => {
    const { rows } = buildWaterfall([
      at('root', '', 10, 100),
      at('ok', 'root', 20, 10),
      // Starts 5 ms before its parent: the hosts' clocks disagree.
      at('early', 'root', 5, 10),
      // Its parent was never stored.
      at('lost', 'missing', 30, 10),
    ])
    expect(completeness(rows)).toEqual({ orphans: 1, skewed: 1 })
  })

  it('forgives under a millisecond, which is rounding rather than skew', () => {
    const { rows } = buildWaterfall([
      span({ span_id: 'root', start: '2026-09-02T10:00:00.001000000Z' }),
      span({ span_id: 'kid', parent_span_id: 'root', start: '2026-09-02T10:00:00.000500000Z' }),
    ])
    expect(completeness(rows).skewed).toBe(0)
  })
})

describe('critical path', () => {
  // root 0..100: a (12..30) inside b (10..60), then c (65..95).
  // b ends after a, so the path is root → c, root → b, and a is off it: making
  // a faster would not make the request faster.
  const spans = [
    at('root', '', 0, 100),
    at('a', 'root', 12, 18),
    at('b', 'root', 10, 50),
    at('b1', 'b', 15, 40),
    at('c', 'root', 65, 30),
  ]

  const byId = (id: string) => buildWaterfall(spans).rows.find((row) => row.span.span_id === id)!

  it('follows the child that finished last, and leaves the parallel one off', () => {
    expect(byId('root').critical).toBe(true)
    expect(byId('c').critical).toBe(true)
    expect(byId('b').critical).toBe(true)
    expect(byId('b1').critical).toBe(true)
    expect(byId('a').critical).toBe(false)
  })

  it('charges each span only the time nothing under it was running', () => {
    // root: 95..100, 60..65, 0..10 → 20 ms; b: 10..15 and 55..60 → 10 ms.
    expect(byId('root').criticalNs).toBe(20_000_000)
    expect(byId('b').criticalNs).toBe(10_000_000)
    expect(byId('b1').criticalNs).toBe(40_000_000)
    expect(byId('c').criticalNs).toBe(30_000_000)
    expect(byId('a').criticalNs).toBe(0)
    // Every nanosecond of the root is charged to exactly one span.
    const total = buildWaterfall(spans).rows.reduce((sum, row) => sum + row.criticalNs, 0)
    expect(total).toBe(100_000_000)
  })
})
