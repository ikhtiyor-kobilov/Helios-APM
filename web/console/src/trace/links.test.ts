import { describe, expect, it } from 'vitest'

import type { Trace, TraceSpan } from '../lib/api'
import { linkTarget, linkedTo, traceLinks } from './links'

const SELF = '4bf92f3577b34da6a3ce929d0e0e4736'
const PRODUCER = '0af7651916cd43dd8448eb211c80319c'

function span(id: string, extra: Partial<TraceSpan> = {}): TraceSpan {
  return {
    span_id: id,
    parent_span_id: '',
    service: 'billing',
    service_version: '',
    operation: 'orders process',
    kind: 'consumer',
    start: '2026-10-27T12:00:00Z',
    duration_ns: 1_000_000,
    status: 'ok',
    ...extra,
  }
}

function trace(extra: Partial<Trace>): Trace {
  return {
    trace_id: SELF,
    start: '2026-10-27T12:00:00Z',
    end: '2026-10-27T12:00:01Z',
    duration_ns: 1_000_000_000,
    root_service: 'billing',
    root_operation: 'orders process',
    span_count: 1,
    error_count: 0,
    services: ['billing'],
    environment: 'production',
    spans: [],
    ...extra,
  }
}

describe('traceLinks', () => {
  it('lists the traces this one continues, once each, with the span that names them', () => {
    const consumer = span('00000000000000a1', {
      links: [
        { trace_id: PRODUCER, span_id: '00000000000000b1' },
        { trace_id: PRODUCER, span_id: '00000000000000b1' },
      ],
    })
    const got = traceLinks(trace({ spans: [consumer] }))
    expect(got.upstream).toEqual([{ traceId: PRODUCER, spanId: '00000000000000b1', from: consumer }])
  })

  it('leaves out a link back into the same trace', () => {
    const got = traceLinks(trace({ spans: [span('00000000000000a1', { links: [{ trace_id: SELF, span_id: '00000000000000a2' }] })] }))
    expect(got.upstream).toEqual([])
  })

  it('orders what continues this trace by when it started', () => {
    const later = { trace_id: 'b', span_id: '2', service: 's', operation: 'o', start: '2026-10-27T12:05:00Z', target_span_id: 'x' }
    const sooner = { ...later, trace_id: 'a', start: '2026-10-27T12:01:00Z' }
    const got = traceLinks(trace({ linked_from: [later, sooner] }))
    expect(got.downstream.map((linked) => linked.trace_id)).toEqual(['a', 'b'])
  })

  it('says when the search for what continues it could not be made', () => {
    expect(traceLinks(trace({ linked_from: [], linked_from_unavailable: true })).unavailable).toBe(true)
    // An older API sends neither field: nothing is known, nothing failed.
    expect(traceLinks(trace({}))).toEqual({ upstream: [], downstream: [], unavailable: false })
  })
})

describe('linkedTo', () => {
  it('keeps the spans that name the one asked about', () => {
    const base = { span_id: '1', service: 's', operation: 'o', start: '' }
    const got = linkedTo('aa', [
      { ...base, trace_id: 'x', target_span_id: 'aa' },
      { ...base, trace_id: 'y', target_span_id: 'bb' },
    ])
    expect(got.map((linked) => linked.trace_id)).toEqual(['x'])
  })
})

describe('linkTarget', () => {
  it('opens the other trace on the linked span', () => {
    expect(linkTarget(PRODUCER, '00000000000000b1')).toBe(`/traces/${PRODUCER}?span=00000000000000b1`)
  })
})
