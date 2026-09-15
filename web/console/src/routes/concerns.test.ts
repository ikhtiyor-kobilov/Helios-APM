import { describe, expect, it } from 'vitest'

import { rankConcerns } from './concerns'
import type { Alert, Incident, SLO } from '../lib/api'

function alert(overrides: Partial<Alert> = {}): Alert {
  return {
    fingerprint: 'f1',
    rule_id: 1,
    rule: 'Error rate above 5%',
    severity: 'critical',
    service: 'checkout',
    environment: 'production',
    phase: 'firing',
    summary: 'error_rate is 7.1% (threshold > 5.0%)',
    value: 0.071,
    since: '2026-09-15T14:00:00Z',
    ...overrides,
  }
}

function incident(overrides: Partial<Incident> = {}): Incident {
  return {
    id: 4,
    title: 'checkout is failing',
    status: 'open',
    severity: 'critical',
    service: 'checkout',
    environment: 'production',
    started_at: '2026-09-15T14:01:00Z',
    duration_seconds: 120,
    has_snapshot: false,
    ...overrides,
  }
}

function slo(overrides: Partial<SLO> = {}): SLO {
  return {
    id: 3,
    name: 'Availability',
    service: 'checkout',
    environment: 'production',
    kind: 'availability',
    objective: 0.999,
    window_days: 30,
    enabled: true,
    budget: {
      total: 1000,
      good: 900,
      bad: 100,
      sli: 0.9,
      allowed: 1,
      remaining: 0.1,
      remaining_fraction: 0.1,
      window_burn_rate: 0.9,
      current_burn_rate: 14,
      summary: '10.00% of the budget left, burning at 14.0x',
    },
    ...overrides,
  }
}

describe('rankConcerns', () => {
  it('says nothing is wrong when nothing is', () => {
    const { concerns, more } = rankConcerns({ incidents: [], alerts: [], slos: [] })
    expect(concerns).toEqual([])
    expect(more).toBe(0)
  })

  it('puts an incident above a firing alert and a burning budget', () => {
    const { concerns } = rankConcerns({
      incidents: [incident()],
      alerts: [alert({ fingerprint: 'other', service: 'cart' })],
      slos: [slo({ service: 'orders' })],
    })
    expect(concerns.map((c) => c.kind)).toEqual(['incident', 'alert', 'budget'])
  })

  // An alert that already became an incident is one problem, not two. The
  // incident is the row that survives: it carries the assignee and the timeline.
  it('drops an alert that an open incident already covers', () => {
    const { concerns } = rankConcerns({
      incidents: [incident({ fingerprint: 'f1' })],
      alerts: [alert({ fingerprint: 'f1' })],
      slos: [],
    })
    expect(concerns).toHaveLength(1)
    expect(concerns[0].kind).toBe('incident')
  })

  it('ignores what is already over', () => {
    const { concerns } = rankConcerns({
      incidents: [incident({ status: 'resolved' }), incident({ id: 5, status: 'mitigated' })],
      alerts: [
        alert({ fingerprint: 'a', phase: 'resolved' }),
        alert({ fingerprint: 'b', phase: 'pending' }),
        alert({ fingerprint: 'c', phase: 'ok' }),
      ],
      slos: [],
    })
    expect(concerns).toEqual([])
  })

  // A silenced alert is one somebody has already decided not to be told about.
  it('leaves a silenced alert out', () => {
    const { concerns } = rankConcerns({
      incidents: [],
      alerts: [alert({ silenced: 'maintenance' })],
      slos: [],
    })
    expect(concerns).toEqual([])
  })

  it('reports a budget that is nearly spent or burning fast, and no other', () => {
    const { concerns } = rankConcerns({
      incidents: [],
      alerts: [],
      slos: [
        slo({ id: 1, service: 'spent', budget: { ...slo().budget!, remaining_fraction: 0.1, current_burn_rate: 1 } }),
        slo({ id: 2, service: 'burning', budget: { ...slo().budget!, remaining_fraction: 0.9, current_burn_rate: 14 } }),
        slo({ id: 3, service: 'fine', budget: { ...slo().budget!, remaining_fraction: 0.9, current_burn_rate: 0.5 } }),
        slo({ id: 4, service: 'nodata', budget: undefined }),
      ],
    })
    expect(concerns.map((c) => c.service)).toEqual(['spent', 'burning'])
  })

  it('ranks critical above warning within the same kind', () => {
    const { concerns } = rankConcerns({
      incidents: [],
      alerts: [
        alert({ fingerprint: 'w', severity: 'warning', service: 'warned' }),
        alert({ fingerprint: 'c', severity: 'critical', service: 'critical' }),
      ],
      slos: [],
    })
    expect(concerns.map((c) => c.service)).toEqual(['critical', 'warned'])
  })

  it('keeps only the environment in view, and never drops a row that names none', () => {
    const { concerns } = rankConcerns({
      incidents: [],
      alerts: [
        alert({ fingerprint: 'p', environment: 'production', service: 'prod' }),
        alert({ fingerprint: 's', environment: 'staging', service: 'stage' }),
        alert({ fingerprint: 'n', environment: undefined, service: 'unlabelled' }),
      ],
      slos: [],
      env: 'production',
    })
    expect(concerns.map((c) => c.service)).toEqual(['prod', 'unlabelled'])
  })

  // The band is the top of a page, not a list: six rows of red is the same
  // wall of dashboards this page exists to replace.
  it('shows at most five and counts the rest', () => {
    const alerts = Array.from({ length: 8 }, (_, i) =>
      alert({ fingerprint: `f${i}`, service: `svc-${i}` }),
    )
    const { concerns, more } = rankConcerns({ incidents: [], alerts, slos: [] })
    expect(concerns).toHaveLength(5)
    expect(more).toBe(3)
  })

  it('links each row at what it is about', () => {
    const { concerns } = rankConcerns({
      incidents: [incident({ id: 9 })],
      alerts: [alert({ fingerprint: 'f9', service: 'cart' })],
      slos: [slo({ id: 7, service: 'orders' })],
      search: '?range=1h',
    })
    expect(concerns[0].href).toBe('/incidents/9')
    expect(concerns[1].href).toBe('/services/cart?range=1h')
    expect(concerns[2].href).toBe('/slos?range=1h')
  })
})
