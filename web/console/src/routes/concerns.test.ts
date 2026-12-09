import { describe, expect, it } from 'vitest'

import { rankConcerns } from './concerns'
import type { Alert, Incident } from '../lib/api'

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

describe('rankConcerns', () => {
  // The row says the server's sentence in the reader's language, so the
  // phrase has to travel with it; without it the overview spoke English.
  it('carries the sentence in catalogue form from an incident and an alert', () => {
    const heartbeat = { key: 'alert.heartbeat', args: { silent_ns: 630e9, allowed_ns: 600e9 } }
    const threshold = { key: 'alert.threshold', args: { metric: 'error_rate' } }
    const { concerns } = rankConcerns({
      incidents: [incident({ summary: 'no telemetry for 10m30s (allowed 10m0s)', summary_phrase: heartbeat })],
      alerts: [alert({ fingerprint: 'other', summary_phrase: threshold })],
    })
    expect(concerns.map((c) => c.detailPhrase)).toEqual([heartbeat, threshold])
  })

  it('says nothing is wrong when nothing is', () => {
    const { concerns, more } = rankConcerns({ incidents: [], alerts: [] })
    expect(concerns).toEqual([])
    expect(more).toBe(0)
  })

  it('puts an incident above a firing alert', () => {
    const { concerns } = rankConcerns({
      incidents: [incident()],
      alerts: [alert({ fingerprint: 'other', service: 'cart' })],
    })
    expect(concerns.map((c) => c.kind)).toEqual(['incident', 'alert'])
  })

  // An alert that already became an incident is one problem, not two. The
  // incident is the row that survives: it carries the assignee and the timeline.
  it('drops an alert that an open incident already covers', () => {
    const { concerns } = rankConcerns({
      incidents: [incident({ fingerprint: 'f1' })],
      alerts: [alert({ fingerprint: 'f1' })],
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
    })
    expect(concerns).toEqual([])
  })

  // A silenced alert is one somebody has already decided not to be told about.
  it('leaves a silenced alert out', () => {
    const { concerns } = rankConcerns({
      incidents: [],
      alerts: [alert({ silenced: 'maintenance' })],
    })
    expect(concerns).toEqual([])
  })

  it('ranks critical above warning within the same kind', () => {
    const { concerns } = rankConcerns({
      incidents: [],
      alerts: [
        alert({ fingerprint: 'w', severity: 'warning', service: 'warned' }),
        alert({ fingerprint: 'c', severity: 'critical', service: 'critical' }),
      ],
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
    const { concerns, more } = rankConcerns({ incidents: [], alerts })
    expect(concerns).toHaveLength(5)
    expect(more).toBe(3)
  })

  it('links each row at what it is about', () => {
    const { concerns } = rankConcerns({
      incidents: [incident({ id: 9 })],
      alerts: [alert({ fingerprint: 'f9', service: 'cart' })],
      search: '?range=1h',
    })
    expect(concerns[0].href).toBe('/incidents/9')
    expect(concerns[1].href).toBe('/services/cart?range=1h')
  })
})
