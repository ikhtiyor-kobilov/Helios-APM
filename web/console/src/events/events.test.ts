import { describe, expect, it } from 'vitest'

import { buildEvents, countByType, density, inApplication } from './events'
import type { StreamEvent } from './events'
import type { Alert, Anomaly, ChangeEvent, Incident } from '../lib/api'

const from = Date.parse('2026-10-11T10:00:00Z')
const to = Date.parse('2026-10-11T11:00:00Z')

const deploy = {
  id: 7, kind: 'deploy', service: 'checkout', environment: 'production',
  version: '2.15.0', previous_version: '2.14.3', author: 'dilnoza', source: 'gitlab',
  occurred_at: '2026-10-11T10:12:00Z',
} as ChangeEvent

const alert = {
  fingerprint: 'abc', rule_id: 1, rule: 'checkout p99', severity: 'critical', service: 'checkout',
  phase: 'firing', summary: 'p99 is 2.4s', value: 2.4, since: '2026-10-11T10:20:00Z',
  firing_since: '2026-10-11T10:21:00Z',
} as Alert

const incident = {
  id: 3, title: 'Checkout slow', status: 'open', severity: 'warning', service: 'checkout',
  started_at: '2026-10-11T10:22:00Z',
} as Incident

const anomaly = {
  subject: 'checkout', service: 'checkout', metric: 'latency_p99', kind: 'latency',
  timestamp: '2026-10-11T10:15:00Z', baseline: 0.2, current: 2.4, deviation: 6, unit: 's',
  detector: 'ewma', severity: 'high', summary: 'checkout p99 rose 12×',
} as unknown as Anomaly

const old = { ...deploy, id: 1, occurred_at: '2026-10-11T08:00:00Z' } as ChangeEvent

describe('the event stream', () => {
  it('merges the four sources newest first and drops what is outside the window', () => {
    const events = buildEvents({ changes: [deploy, old], alerts: [alert], incidents: [incident], anomalies: [anomaly] }, from, to)
    expect(events.map((event) => event.type)).toEqual(['incident', 'alert', 'anomaly', 'deploy'])
    expect(events.find((event) => event.type === 'deploy')?.title).toBe('deploy 2.14.3 → 2.15.0')
    expect(events.find((event) => event.type === 'incident')?.href).toBe('/incidents/3')
  })

  it('dates an alert from when it started firing and grades by severity', () => {
    const [event] = buildEvents({ alerts: [alert] }, from, to)
    expect(new Date(event!.at).toISOString()).toBe('2026-10-11T10:21:00.000Z')
    expect(event!.level).toBe('critical')

    const [resolved] = buildEvents({ alerts: [{ ...alert, phase: 'resolved' }] }, from, to)
    expect(resolved!.level).toBe('info')
  })

  it('treats a rollback as a deploy worth a second look', () => {
    const [rollback] = buildEvents({ changes: [{ ...deploy, kind: 'rollback' }] }, from, to)
    expect(rollback!.type).toBe('deploy')
    expect(rollback!.level).toBe('warning')
  })

  it('keeps the server sentence in catalogue form for alerts and incidents', () => {
    const phrase = { key: 'alert.heartbeat', args: { silent_ns: 630e9, allowed_ns: 600e9 } }
    const events = buildEvents({ alerts: [{ ...alert, summary_phrase: phrase }], incidents: [{ ...incident, summary_phrase: phrase }] }, from, to)
    expect(events.map((event) => event.detailPhrase)).toEqual([phrase, phrase])
  })

  it('survives a source that did not load', () => {
    expect(buildEvents({ changes: null, alerts: undefined }, from, to)).toEqual([])
  })

  it('counts and bins', () => {
    const events = buildEvents({ changes: [deploy], alerts: [alert], incidents: [incident], anomalies: [anomaly] }, from, to)
    expect(countByType(events)).toEqual({ deploy: 1, change: 0, alert: 1, incident: 1, anomaly: 1 })
    const bins = density(events, from, to, 6)
    expect(bins).toHaveLength(6)
    // 10:12 and 10:15 fall in the second ten minutes, 10:21 and 10:22 in the third.
    expect(bins[1]).toMatchObject({ critical: 1, info: 1 })
    expect(bins[2]).toMatchObject({ critical: 1, warning: 1 })
  })
})

describe('inApplication', () => {
  const at = (service: string) => ({ id: service, at: 0, type: 'deploy', level: 'info', service, title: '', detail: '', href: '' }) as StreamEvent

  it('keeps its services’ events and the ones naming no service', () => {
    const events = [at('orders'), at('billing'), at('')]
    expect(inApplication(events, ['orders']).map((e) => e.id)).toEqual(['orders', ''])
  })

  it('keeps everything with no application selected', () => {
    expect(inApplication([at('orders'), at('billing')], null)).toHaveLength(2)
  })
})
