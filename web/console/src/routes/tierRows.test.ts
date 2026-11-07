import { describe, expect, it } from 'vitest'

import type { Incident, ServiceSummary, TopologyEdge } from '../lib/api'
import { tierRows } from './tierRows'

const red = { calls: 10, errors: 0, error_rate: 0, calls_per_sec: 1, latency: { p50_ns: 1, p95_ns: 2, p99_ns: 3, max_ns: 4 } }
const service = (name: string) => ({ name, environments: [], versions: [], last_seen: '', ...red }) as ServiceSummary
const edge = (client: string, server: string) => ({ client, server, connection_type: '', timeout_rate: 0, ...red }) as TopologyEdge
const incident = (svc: string, status: string) => ({ service: svc, status }) as Incident

describe('tierRows', () => {
  it('counts each neighbour once, in either direction, and not itself', () => {
    const rows = tierRows(
      [service('a'), service('b')],
      [edge('a', 'b'), edge('b', 'a'), edge('a', 'postgresql'), edge('a', 'a')],
      [],
    )
    expect(rows.map((r) => r.dependencies)).toEqual([2, 1])
  })

  it('counts only incidents still open, and says unknown when they were not readable', () => {
    const incidents = [incident('a', 'open'), incident('a', 'acknowledged'), incident('a', 'resolved'), incident('b', 'resolved')]
    expect(tierRows([service('a'), service('b')], [], incidents).map((r) => r.incidents)).toEqual([2, 0])
    expect(tierRows([service('a')], null, null)[0]).toMatchObject({ incidents: null, dependencies: 0 })
  })
})
