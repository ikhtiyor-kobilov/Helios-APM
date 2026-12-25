import { beforeAll, describe, expect, it } from 'vitest'

import { loadCatalog } from '../i18n/catalogs'
import { translate } from '../i18n/i18n'
import { en } from '../i18n/locales/en'
import { uz } from '../i18n/locales/uz'
import { sayPhrase } from '../i18n/phrase'
import type { IncidentEvent } from '../lib/api'
import { eventText, incidentStatusLabel } from './eventText'

const tz = (key: string, params?: Record<string, string | number>) => translate({ en, uz }, 'uz', key, params)
const sayUz = (phrase: Parameters<typeof sayPhrase>[1], english?: string) => sayPhrase('uz', phrase, english)

beforeAll(async () => {
  await loadCatalog('uz')
})

function event(partial: Partial<IncidentEvent>): IncidentEvent {
  return { id: 1, kind: 'comment', actor: 'sirius', text: '', occurred_at: '2026-11-26T04:48:54Z', ...partial }
}

/*
 * prod incident 77 in uz: every system row of the timeline was English, as the
 * server stores it. The rows are said from their metadata; rows written before
 * the metadata carried a reason are recognised by their exact text.
 */
describe('eventText', () => {
  it('says a status change and a recovery in the reader’s language', () => {
    expect(eventText(tz, sayUz, event({ kind: 'status', text: 'status changed from open to acknowledged', metadata: { from: 'open', to: 'acknowledged' } }))).toBe(
      tz('incident.event.statusChange', { from: uz['incident.state.open'], to: uz['incident.state.acknowledged'] }),
    )
    const recovered = { kind: 'status' as const, metadata: { from: 'open', to: 'resolved' } }
    expect(eventText(tz, sayUz, event({ ...recovered, text: 'x', metadata: { ...recovered.metadata, reason: 'alert_recovered' } }))).toBe(
      uz['incident.event.recovered'],
    )
    expect(eventText(tz, sayUz, event({ ...recovered, text: 'the alert recovered, so the incident was resolved' }))).toBe(
      uz['incident.event.recovered'],
    )
    expect(eventText(tz, sayUz, event({ ...recovered, text: 'x', metadata: { ...recovered.metadata, reason: 'alert_removed' } }))).toBe(
      uz['incident.event.alertRemoved'],
    )
  })

  it('says the alert summary from its phrase, and keeps the English where there is none', () => {
    const phrase = JSON.stringify({ key: 'incident.state.open' })
    expect(eventText(tz, sayUz, event({ kind: 'detected', text: 'p99 latency is 52.985ms', metadata: { phrase } }))).toBe(uz['incident.state.open'])
    expect(eventText(tz, sayUz, event({ kind: 'detected', text: 'p99 latency is 52.985ms' }))).toBe('p99 latency is 52.985ms')
  })

  it('says why an incident is still open after its alert ended unmeasured', () => {
    expect(eventText(tz, sayUz, event({ kind: 'alert', text: 'x', metadata: { reason: 'unmeasured' } }))).toBe(uz['incident.event.unmeasured'])
  })

  it('says a re-fire, new or stored before the reason was', () => {
    expect(eventText(tz, sayUz, event({ kind: 'alert', text: 'x', metadata: { reason: 'refired', summary: 'p99 is 1.4s' } }))).toBe(
      tz('incident.event.refired', { summary: 'p99 is 1.4s' }),
    )
    expect(eventText(tz, sayUz, event({ kind: 'alert', text: 'the alert fired again: p99 is 1.4s' }))).toBe(
      tz('incident.event.refired', { summary: 'p99 is 1.4s' }),
    )
  })

  it('says who an incident was given to, or that nobody owns it', () => {
    expect(eventText(tz, sayUz, event({ kind: 'assigned', text: 'assigned to ali', metadata: { assignee: 'ali' } }))).toBe(
      tz('incident.event.assignedTo', { who: 'ali' }),
    )
    expect(eventText(tz, sayUz, event({ kind: 'assigned', text: 'unassigned', metadata: { assignee: '' } }))).toBe(uz['incident.event.unassigned'])
  })

  it('leaves what a person wrote as they wrote it', () => {
    expect(eventText(tz, sayUz, event({ kind: 'comment', text: 'restarted the pool' }))).toBe('restarted the pool')
  })

  it('names a status, and shows an unknown one as sent', () => {
    expect(incidentStatusLabel(tz, 'resolved')).toBe(uz['incident.state.resolved'])
    expect(incidentStatusLabel(tz, 'archived')).toBe('archived')
  })
})
