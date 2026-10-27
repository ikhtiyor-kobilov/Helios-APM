import type { LinkedSpan, Trace, TraceSpan } from '../lib/api'

/*
 * The traces on either side of this one.
 *
 * A queue, a scheduled job or a batch cuts one flow into several traces: the
 * producer's ends when the message is published, the consumer's starts when it
 * is picked up. Span links are what joins them, and they point one way — the
 * consumer names the producer. The API reads them in both directions; this
 * puts them in the two lists the page shows.
 */

/** A trace this one continues, by way of one of its own spans. */
export interface Upstream {
  traceId: string
  spanId: string
  /** The span here that names it. */
  from: TraceSpan
}

export interface TraceLinks {
  /** What this trace carries on from: the producers of what it consumed. */
  upstream: Upstream[]
  /** What carries on from this trace: the consumers of what it published. */
  downstream: LinkedSpan[]
  /** The downstream search failed, so an empty list is not an answer. */
  unavailable: boolean
}

export function traceLinks(trace: Pick<Trace, 'trace_id' | 'spans' | 'linked_from' | 'linked_from_unavailable'>): TraceLinks {
  const seen = new Set<string>()
  const upstream: Upstream[] = []
  for (const span of trace.spans) {
    for (const link of span.links ?? []) {
      // A link inside the trace is a second parent, which the waterfall
      // already draws; only another trace is somewhere to go.
      if (link.trace_id === trace.trace_id) continue
      const key = `${link.trace_id}/${link.span_id}`
      if (seen.has(key)) continue
      seen.add(key)
      upstream.push({ traceId: link.trace_id, spanId: link.span_id, from: span })
    }
  }

  const downstream = [...(trace.linked_from ?? [])].sort((a, b) => a.start.localeCompare(b.start))
  return { upstream, downstream, unavailable: trace.linked_from_unavailable === true }
}

/** The spans elsewhere that link to one span of this trace. */
export function linkedTo(spanId: string, downstream: readonly LinkedSpan[]): LinkedSpan[] {
  return downstream.filter((linked) => linked.target_span_id === spanId)
}

/** Where a link goes: the other trace, opened on the span it names. */
export function linkTarget(traceId: string, spanId: string): string {
  return `/traces/${encodeURIComponent(traceId)}?${new URLSearchParams({ span: spanId })}`
}
