import { describe, expect, it } from 'vitest'

import {
  ageOf,
  chainSteps,
  cursorAt,
  focusServices,
  focusTopology,
  sectionsFor,
  splitAtCursor,
  windowAround,
} from './investigation'
import type { CausalGraph, Investigation, SignalEvent, Topology } from '../lib/api'

/*
 * The view's decisions: what is shown, in what order, and what a focus or a
 * cursor leaves out. The engine's own judgements are tested in Go.
 */

function event(id: string, minute: number, extra: Partial<SignalEvent> = {}): SignalEvent {
  return {
    id,
    timestamp: `2026-09-06T10:${String(minute).padStart(2, '0')}:00Z`,
    type: 'error',
    ...extra,
  }
}

function investigation(extra: Partial<Investigation> = {}): Investigation {
  return {
    range: { from: '2026-09-06T09:45:00Z', to: '2026-09-06T10:30:00Z' },
    engine: 'deterministic-v1',
    source: 'worker',
    computed_at: '2026-09-06T10:30:00Z',
    candidates: [],
    weights: {
      first_anomaly: 20,
      direct_dependency: 15,
      temporal_relation: 15,
      trace_evidence: 20,
      error_propagation: 10,
      deployment_correlation: 10,
      resource_saturation: 5,
      blast_radius_consistency: 5,
      competing_evidence: 10,
    },
    explanation: { subject: 'checkout', reasons: [], summary: '' },
    causal_graph: { events: [], edges: [] },
    blast_radius: {
      services: [],
      endpoints: [],
      dependencies: [],
      service_count: 0,
      endpoint_count: 0,
      trace_count: 0,
      request_count: 0,
      error_count: 0,
      timeout_count: 0,
      summary: '',
    },
    severity: { level: 'high', score: 71, factors: [], summary: '' },
    timeline: [],
    issues: [],
    anomalies: [],
    deployments: [],
    playbooks: [],
    ...extra,
  }
}

describe('sectionsFor', () => {
  it('keeps the order the question is asked in, not the order of confidence', () => {
    const sections = sectionsFor(
      investigation({
        root_cause: {
          component: 'payments-db',
          kind: 'dependency',
          score: 82,
          score_label: 'strong',
          terms: [],
          evidence: [{ kind: 'first_anomaly', source: 'payments-db', relation: 'cause', summary: 'first' }],
          summary: 'payments-db saturated its pool',
        },
        explanation: { subject: 'checkout', reasons: ['it was first'], summary: 'because' },
        first_bad_event: { event: event('e1', 0), reason: 'earliest with no upstream' },
        causal_graph: {
          events: [event('e1', 0), event('e2', 2)],
          edges: [
            {
              source_event: 'e1',
              target_event: 'e2',
              relationship_type: 'caused',
              time_delta_seconds: 120,
              evidence_count: 3,
              confidence_score: 0.8,
              explanation: 'a failing trace holds both',
            },
          ],
        },
        blast_radius: { ...investigation().blast_radius, service_count: 3, services: ['checkout'] },
        timeline: [event('e1', 0)],
        deployments: [],
        trace_samples: ['abc'],
        playbooks: [],
      }),
    ).map((section) => section.id)

    expect(sections).toEqual([
      'root-cause',
      'why',
      'first-bad-event',
      'evidence',
      'causal-chain',
      'blast-radius',
      'timeline',
      'code',
      'traces',
      'autopsy',
    ])
  })

  it('drops a section with nothing behind it rather than rendering it empty', () => {
    // An "Evidence" heading over the words "no evidence" reads as a broken
    // engine; a missing section reads as a quiet window, which is the truth.
    const sections = sectionsFor(investigation()).map((section) => section.id)

    expect(sections).toEqual(['code', 'autopsy'])
  })

  it('has nothing to show when nothing has been computed', () => {
    expect(sectionsFor(null)).toEqual([])
  })
})

describe('chainSteps', () => {
  const graph: CausalGraph = {
    events: [event('e1', 0, { service: 'payments-db' }), event('e2', 2, { service: 'checkout' })],
    edges: [
      {
        source_event: 'e1',
        target_event: 'e2',
        relationship_type: 'caused',
        time_delta_seconds: 120,
        evidence_count: 4,
        confidence_score: 0.9,
        explanation: 'a failing trace holds both, in this order',
      },
    ],
    chain: ['e1', 'e2'],
    chain_labels: ['payments-db pool exhausted', 'checkout 5xx'],
  }

  it('carries the relationship that produced each step', () => {
    const steps = chainSteps(graph)

    expect(steps.map((step) => step.label)).toEqual([
      'payments-db pool exhausted',
      'checkout 5xx',
    ])
    // The first step is where it started, so nothing got there.
    expect(steps[0].edge).toBeNull()
    expect(steps[1].edge?.relationship_type).toBe('caused')
    expect(steps[1].event?.service).toBe('checkout')
  })

  it('is empty when the engine drew no chain', () => {
    expect(chainSteps({ events: [], edges: [] })).toEqual([])
    expect(chainSteps(null)).toEqual([])
  })
})

describe('focus mode', () => {
  const red = { calls: 10, errors: 1, error_rate: 0.1, calls_per_sec: 1, latency: { p50_ns: 1, p95_ns: 2, p99_ns: 3 } }

  const topology: Topology = {
    range: { from: '', to: '' },
    nodes: [
      { name: 'checkout', kind: 'service', environments: [], versions: null, last_seen: '', ...red },
      { name: 'payments', kind: 'service', environments: [], versions: null, last_seen: '', ...red },
      { name: 'search', kind: 'service', environments: [], versions: null, last_seen: '', ...red },
    ],
    edges: [
      { client: 'checkout', server: 'payments', connection_type: 'http', timeout_rate: 0, ...red },
      { client: 'checkout', server: 'search', connection_type: 'http', timeout_rate: 0, ...red },
    ],
  }

  it('keeps the candidates beside what they broke', () => {
    const focus = focusServices(
      investigation({
        blast_radius: { ...investigation().blast_radius, services: ['checkout'], service_count: 1 },
        candidates: [
          {
            component: 'payments-db',
            kind: 'dependency',
            service: 'payments',
            score: 70,
            score_label: 'strong',
            terms: [],
            evidence: [],
            summary: '',
          },
        ],
      }),
    )

    // A cause that is not yet breaking anything is exactly the node a
    // symptom-only filter would drop.
    expect(focus).toEqual(['checkout', 'payments'])
  })

  it('drops an edge as soon as either end leaves the map', () => {
    const focused = focusTopology(topology, ['checkout', 'payments'])

    expect(focused.nodes.map((node) => node.name)).toEqual(['checkout', 'payments'])
    expect(focused.edges).toHaveLength(1)
    expect(focused.edges[0].server).toBe('payments')
  })

  it('leaves the map alone when nothing is focused', () => {
    expect(focusTopology(topology, [])).toBe(topology)
  })
})

describe('the time machine', () => {
  it('moves the cursor around the incident, not around now', () => {
    expect(cursorAt('2026-09-06T10:00:00Z', -15)).toBe('2026-09-06T09:45:00.000Z')
    expect(cursorAt('2026-09-06T10:00:00Z', 30)).toBe('2026-09-06T10:30:00.000Z')
  })

  it('asks about the span before the cursor and never after it', () => {
    const window = windowAround('2026-09-06T10:00:00Z', 15)

    expect(window).toEqual({ from: '2026-09-06T09:45:00.000Z', to: '2026-09-06T10:00:00.000Z' })
  })

  it('splits the timeline at the cursor, keeping what came later', () => {
    const events = [event('c', 10), event('a', 0), event('b', 5)]

    const { before, after } = splitAtCursor(events, '2026-09-06T10:05:00Z')

    expect(before.map((one) => one.id)).toEqual(['a', 'b'])
    expect(after.map((one) => one.id)).toEqual(['c'])
  })

  it('shows the whole timeline when no cursor is set', () => {
    const { before, after } = splitAtCursor([event('a', 0), event('b', 5)], null)

    expect(before).toHaveLength(2)
    expect(after).toHaveLength(0)
  })
})

describe('ageOf', () => {
  it('measures the analysis against a clock the caller passes', () => {
    expect(
      ageOf(investigation({ computed_at: '2026-09-06T10:30:00Z' }), new Date('2026-09-06T10:32:00Z')),
    ).toBe(120)
    expect(ageOf(null)).toBe(0)
  })
})
