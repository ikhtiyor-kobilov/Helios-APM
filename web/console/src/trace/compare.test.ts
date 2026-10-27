import { describe, expect, it } from 'vitest'

import type { TraceSpan, TraceSummary } from '../lib/api'
import { buildWaterfall } from './waterfall'
import { callProfile, compareTraces, diffKind, pickBaseline } from './compare'

const MS = 1_000_000

function span(id: string, parent: string, service: string, operation: string, startMs: number, durMs: number, status = 'ok'): TraceSpan {
  const at = new Date(Date.UTC(2026, 9, 27, 12, 0, 0) + startMs).toISOString()
  return {
    span_id: id,
    parent_span_id: parent,
    service,
    service_version: '',
    operation,
    kind: 'server',
    start: at,
    duration_ns: durMs * MS,
    status,
  }
}

/* checkout calls payment, which runs one or more queries. */
function checkout(chargeMs: number, queries: number, failed = false): TraceSpan[] {
  const spans = [
    span('r', '', 'gateway', 'POST /checkout', 0, 20 + chargeMs),
    span('p', 'r', 'payment', 'POST /charge', 10, chargeMs, failed ? 'error' : 'ok'),
  ]
  for (let i = 0; i < queries; i++) spans.push(span(`q${i}`, 'p', 'payment', 'SELECT ledger', 12 + i * 5, 4))
  return spans
}

describe('callProfile', () => {
  it('groups spans by their path from the root and counts repeated calls', () => {
    const profile = callProfile(buildWaterfall(checkout(100, 3)).rows)
    const query = [...profile.values()].find((p) => p.operation === 'SELECT ledger')!
    expect(query.path).toEqual(['gateway › POST /checkout', 'payment › POST /charge', 'payment › SELECT ledger'])
    expect(query.stats.calls).toBe(3)
    expect(query.stats.durationNs).toBe(12 * MS)
  })
})

describe('compareTraces', () => {
  it('puts the call that made the difference first, and the differences add up to the whole', () => {
    const slow = buildWaterfall(checkout(900, 1))
    const base = buildWaterfall(checkout(100, 1))
    const got = compareTraces(slow, base)

    expect(got.deltaNs).toBe(800 * MS)
    expect(got.diffs[0]!.operation).toBe('POST /charge')
    expect(got.diffs[0]!.deltaNs).toBe(800 * MS)
    expect(got.diffs.reduce((sum, diff) => sum + diff.deltaNs, 0)).toBe(got.deltaNs)
  })

  it('keeps a call that happened in only one of them', () => {
    const got = compareTraces(buildWaterfall(checkout(100, 1)), buildWaterfall(checkout(100, 0)))
    const query = got.diffs.find((d) => d.operation === 'SELECT ledger')!
    expect(query.base).toBeNull()
    expect(diffKind(query)).toBe('only-slow')
  })
})

describe('diffKind', () => {
  const stats = (calls: number, criticalMs: number, errors = 0) => ({
    calls,
    durationNs: criticalMs * MS,
    selfNs: 0,
    criticalNs: criticalMs * MS,
    errors,
    firstSpanId: 'x',
  })
  const diff = (slow: ReturnType<typeof stats> | null, base: ReturnType<typeof stats> | null) => ({
    path: [],
    service: 's',
    operation: 'o',
    depth: 0,
    slow,
    base,
    deltaNs: (slow?.criticalNs ?? 0) - (base?.criticalNs ?? 0),
  })

  it('names what changed', () => {
    expect(diffKind(diff(null, stats(1, 5)))).toBe('only-base')
    expect(diffKind(diff(stats(1, 5, 1), stats(1, 5)))).toBe('failed')
    expect(diffKind(diff(stats(40, 200), stats(1, 5)))).toBe('more-calls')
    expect(diffKind(diff(stats(1, 2), stats(3, 6)))).toBe('fewer-calls')
    expect(diffKind(diff(stats(1, 500), stats(1, 100)))).toBe('slower')
    expect(diffKind(diff(stats(1, 100), stats(1, 500)))).toBe('faster')
    expect(diffKind(diff(stats(1, 102), stats(1, 100)))).toBe('same')
  })
})

describe('pickBaseline', () => {
  const summary = (id: string, ms: number, errors = 0): TraceSummary => ({
    trace_id: id,
    start: '',
    end: '',
    duration_ns: ms * MS,
    root_service: 'gateway',
    root_operation: 'POST /checkout',
    span_count: 1,
    error_count: errors,
    services: null,
    environment: '',
  })

  it('takes the median successful trace, never the one being compared', () => {
    const got = pickBaseline([summary('slow', 900), summary('a', 100), summary('b', 120), summary('c', 140), summary('bad', 110, 1)], 'slow')
    expect(got?.trace_id).toBe('b')
  })

  it('has nothing to offer when no other trace succeeded', () => {
    expect(pickBaseline([summary('slow', 900), summary('bad', 100, 2)], 'slow')).toBeNull()
  })
})
