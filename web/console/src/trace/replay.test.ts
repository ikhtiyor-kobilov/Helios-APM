import { describe, expect, it } from 'vitest'

import type { TraceSpan } from '../lib/api'
import { buildWaterfall } from './waterfall'
import { flagFor, frameAt, marksFor, phaseAt, replayStops, slowThresholdNs, stopAt } from './replay'

/*
 * Replay's decisions: what a span is doing at a moment, what is worth
 * highlighting, and which moments are worth stopping on. The trace itself is
 * the waterfall's problem and is tested beside it.
 */

function at(
  id: string,
  parent: string,
  offsetMs: number,
  durationMs: number,
  extra: Partial<TraceSpan> = {},
): TraceSpan {
  return {
    span_id: id,
    parent_span_id: parent,
    service: 'checkout',
    service_version: 'v1',
    operation: 'POST /checkout',
    kind: 'server',
    start: new Date(Date.parse('2026-09-02T10:00:00.000Z') + offsetMs).toISOString(),
    duration_ns: durationMs * 1_000_000,
    status: 'ok',
    ...extra,
  }
}

const ms = (n: number) => n * 1_000_000

describe('phaseAt', () => {
  const waterfall = buildWaterfall([at('a', '', 0, 100), at('b', 'a', 20, 30)])
  const child = waterfall.rows.find((row) => row.span.span_id === 'b')!

  it('tells a span that has not started from one that is over', () => {
    expect(phaseAt(child, ms(10))).toBe('pending')
    expect(phaseAt(child, ms(30))).toBe('running')
    expect(phaseAt(child, ms(50))).toBe('finished')
  })

  it('ends a span at its end, not one frame later', () => {
    expect(phaseAt(child, ms(49.999))).toBe('running')
    expect(phaseAt(child, ms(50))).toBe('finished')
  })
})

describe('flagFor', () => {
  const waterfall = buildWaterfall([
    at('a', '', 0, 100),
    at('timeout', 'a', 10, 80, { status: 'error', status_message: 'context deadline exceeded' }),
    at('gateway', 'a', 10, 80, { status: 'error', http_status_code: 504 }),
    at('failed', 'a', 10, 5, { status: 'error', status_message: 'invalid card' }),
    at('slow', 'a', 10, 60),
    at('quick', 'a', 10, 1),
  ])
  const threshold = slowThresholdNs(waterfall)
  const row = (id: string) => waterfall.rows.find((r) => r.span.span_id === id)!

  it('calls a deadline a timeout, not a plain error', () => {
    expect(flagFor(row('timeout'), threshold)).toBe('timeout')
    // The status-code half of the rule is the SQL twin's: 504 is a timeout
    // wherever it is counted.
    expect(flagFor(row('gateway'), threshold)).toBe('timeout')
  })

  it('ranks an error above merely being slow', () => {
    expect(flagFor(row('failed'), threshold)).toBe('error')
    expect(flagFor(row('slow'), threshold)).toBe('slow')
    expect(flagFor(row('quick'), threshold)).toBeNull()
  })

  it('measures slow against this trace rather than an absolute duration', () => {
    const long = buildWaterfall([at('a', '', 0, 40_000), at('b', 'a', 10, 60)])
    const b = long.rows.find((r) => r.span.span_id === 'b')!
    // The same 60ms span is noise in a forty-second trace.
    expect(flagFor(b, slowThresholdNs(long))).toBeNull()
  })
})

describe('marksFor', () => {
  const waterfall = buildWaterfall([
    at('a', '', 0, 100),
    at('db', 'a', 20, 40, { service: 'postgres', status: 'error', operation: 'SELECT' }),
    at('pay', 'a', 70, 20, { service: 'payments', status: 'error', operation: 'POST /charge' }),
  ])

  it('marks one span once, with the strongest claim about it', () => {
    const marks = marksFor(waterfall, { firstBadSpanID: 'db', rootCauseService: 'postgres' })
    const forDB = marks.filter((mark) => mark.spanID === 'db')
    expect(forDB).toHaveLength(1)
    expect(forDB[0]!.kind).toBe('first-bad')
  })

  it('orders marks by when they happened', () => {
    const marks = marksFor(waterfall, { firstBadSpanID: 'db' })
    expect(marks.map((mark) => mark.spanID)).toEqual(['db', 'pay'])
  })

  it('falls back to the first bad service when no span id is known', () => {
    const marks = marksFor(waterfall, { firstBadService: 'payments' })
    expect(marks.find((mark) => mark.kind === 'first-bad')?.spanID).toBe('pay')
  })
})

describe('replayStops', () => {
  const waterfall = buildWaterfall([at('a', '', 0, 100), at('b', 'a', 20, 30)])

  it('stops where something starts or ends, not on an even tick', () => {
    expect(replayStops(waterfall)).toEqual([0, ms(20), ms(50), ms(100)])
  })

  it('lands a scrub on the last event at or before it', () => {
    const stops = replayStops(waterfall)
    expect(stopAt(stops, ms(35))).toBe(ms(20))
    expect(stopAt(stops, ms(50))).toBe(ms(50))
    expect(stopAt(stops, 0)).toBe(0)
  })
})

describe('frameAt', () => {
  const waterfall = buildWaterfall([
    at('a', '', 0, 100),
    at('db', 'a', 20, 10, { service: 'postgres', status: 'error' }),
    at('late', 'a', 80, 10, { status: 'error' }),
  ])
  const marks = marksFor(waterfall, {})

  it('shows only what has gone wrong so far', () => {
    const early = frameAt(waterfall, marks, ms(40))
    expect(early.marks.map((mark) => mark.spanID)).toEqual(['db'])
    expect(early.running.map((row) => row.span.span_id)).toEqual(['a'])
    expect(early.finished.map((row) => row.span.span_id)).toEqual(['db'])

    const end = frameAt(waterfall, marks, ms(100))
    expect(end.marks).toHaveLength(2)
    expect(end.running).toHaveLength(0)
  })
})
