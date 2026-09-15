import { describe, expect, it } from 'vitest'

import type { OperationSummary, TopologyEdge, TopologyNode } from '../lib/api'
import { diagnose } from './diagnose'

function red(calls: number, errors = 0, p99 = 40e6) {
  return {
    calls,
    errors,
    error_rate: calls === 0 ? 0 : errors / calls,
    calls_per_sec: calls / 900,
    latency: { p50_ns: p99 / 4, p95_ns: p99 / 1.5, p99_ns: p99 },
  }
}

function node(overrides: Partial<TopologyNode> = {}): TopologyNode {
  return {
    name: 'checkout',
    kind: 'service',
    environments: ['production'],
    versions: null,
    last_seen: '2026-09-16T12:00:00Z',
    ...red(4000),
    ...overrides,
  }
}

function edge(overrides: Partial<TopologyEdge> = {}): TopologyEdge {
  return {
    client: 'edge-gateway',
    server: 'checkout',
    connection_type: 'http',
    timeout_rate: 0,
    ...red(4000),
    ...overrides,
  }
}

const ids = (findings: { id: string }[]) => findings.map((f) => f.id)

describe('diagnose', () => {
  it('says nothing about a node that is fine', () => {
    expect(diagnose({ node: node(), inbound: [], outbound: [] })).toEqual([])
  })

  it('names the failing node and offers somewhere to look', () => {
    const findings = diagnose({ node: node({ ...red(4000, 400) }), inbound: [], outbound: [] })

    expect(ids(findings)).toContain('failing')
    const failing = findings.find((f) => f.id === 'failing')!
    // 10% is the API's "error" band, not its "critical" one: the finding takes
    // the same grade the node was drawn with, so the panel and the colour on
    // the map can never disagree.
    expect(failing.severity).toBe('error')
    expect(failing.solution.key).toBe('map.finding.failing.fix')
    expect(failing.link?.to).toBe('/traces')
    // Every finding carries the numbers it was derived from: a claim nobody
    // can check is a claim nobody should act on.
    expect(failing.evidence.length).toBeGreaterThan(0)
  })

  it('will not do arithmetic on a handful of calls', () => {
    // Two failures out of five is 40%, and it is also nothing. A rule that
    // fires here fills the panel with noise on every quiet service.
    const findings = diagnose({ node: node({ ...red(5, 2) }), inbound: [], outbound: [] })
    expect(ids(findings)).not.toContain('failing')
  })

  it('separates "is bad" from "got worse"', () => {
    const findings = diagnose({
      node: node({ ...red(4000, 120), previous: red(4000, 4) }),
      inbound: [],
      outbound: [],
    })

    expect(ids(findings)).toContain('errors-rose')
    const rose = findings.find((f) => f.id === 'errors-rose')!
    expect(rose.problem.params?.before).toBe('0.10%')
    expect(rose.problem.params?.now).toBe('3.0%')
  })

  it('has nothing to compare a node first seen in this window against', () => {
    const findings = diagnose({ node: node({ ...red(4000, 120) }), inbound: [], outbound: [] })
    expect(ids(findings)).not.toContain('errors-rose')
    expect(ids(findings)).not.toContain('slower')
  })

  it('reports a latency rise as a factor of what it was', () => {
    const findings = diagnose({
      node: node({ ...red(4000, 0, 900e6), previous: red(4000, 0, 200e6) }),
      inbound: [],
      outbound: [],
    })

    const slower = findings.find((f) => f.id === 'slower')!
    expect(slower.problem.params?.factor).toBe('4.5')
  })

  it('points at the dependency a service spends its time inside', () => {
    const findings = diagnose({
      node: node({ ...red(4000, 0, 900e6) }),
      inbound: [],
      outbound: [
        edge({ client: 'checkout', server: 'postgres', connection_type: 'db', ...red(9000, 0, 780e6) }),
        edge({ client: 'checkout', server: 'redis', connection_type: 'db', ...red(9000, 0, 3e6) }),
      ],
    })

    const waiting = findings.find((f) => f.id.startsWith('waiting:'))!
    expect(waiting.id).toBe('waiting:postgres')
    // The database phrasing, not the generic one: "tune the query" and "look
    // at the service" are different instructions.
    expect(waiting.problem.key).toBe('map.finding.waiting.db')
    expect(waiting.solution.key).toBe('map.finding.waiting.fix.db')
  })

  it('reports callers giving up separately from callers getting errors', () => {
    const findings = diagnose({
      node: node({ ...red(4000, 0, 2e9) }),
      inbound: [edge({ client: 'edge-gateway', timeout_rate: 0.08, ...red(4000) })],
      outbound: [],
    })

    const timeouts = findings.find((f) => f.id.startsWith('timeouts:'))!
    expect(timeouts.severity).toBe('critical')
    expect(timeouts.problem.params?.caller).toBe('edge-gateway')
    // The fix names the disagreement rather than the node: a timeout is a
    // caller's budget against a callee's tail, and both ends can move.
    expect(timeouts.solution.params?.latency).toBe('2 s')
  })

  it('names the one endpoint doing the failing', () => {
    const operations: OperationSummary[] = [
      { name: 'POST /checkout', kind: 'server', ...red(400, 380) },
      { name: 'GET /cart', kind: 'server', ...red(3600, 0) },
    ]
    const findings = diagnose({
      node: node({ ...red(4000, 380) }),
      inbound: [],
      outbound: [],
      detail: {
        name: 'checkout',
        environments: null,
        versions: null,
        last_seen: '',
        range: { from: '', to: '' },
        operations,
        upstreams: null,
        downstreams: null,
        ...red(4000, 380),
      },
    })

    const endpoint = findings.find((f) => f.id.startsWith('endpoint:'))!
    expect(endpoint.id).toBe('endpoint:POST /checkout')
    expect(endpoint.problem.params?.endpointRate).toBe('95%')
  })

  it('only mentions a deploy on a node that is not well', () => {
    expect(ids(diagnose({ node: node(), inbound: [], outbound: [], deploys: 2 }))).not.toContain(
      'deployed',
    )
    expect(
      ids(diagnose({ node: node({ ...red(4000, 400) }), inbound: [], outbound: [], deploys: 2 })),
    ).toContain('deployed')
  })

  it('puts the worst finding first, and orders ties the same way twice', () => {
    const input = {
      node: node({ ...red(4000, 400, 900e6), previous: red(4000, 4, 200e6) }),
      inbound: [edge({ timeout_rate: 0.08 })],
      outbound: [edge({ client: 'checkout', server: 'postgres', connection_type: 'db', ...red(9000, 0, 800e6) })],
      deploys: 1,
    }
    const first = diagnose(input)
    expect(first[0]!.severity).toBe('critical')
    expect(ids(first)).toEqual(ids(diagnose(input)))
  })
})
