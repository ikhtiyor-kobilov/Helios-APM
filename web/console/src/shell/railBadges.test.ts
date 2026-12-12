import { describe, expect, it } from 'vitest'

import type { Alert, Incident } from '../lib/api'
import { railBadges } from './railBadges'

const incident = (service: string, status = 'open') => ({ id: 1, service, status }) as unknown as Incident
const alert = (service: string, extra: Partial<Alert> = {}) =>
  ({ fingerprint: service, service, phase: 'firing', severity: 'warning', ...extra }) as Alert

describe('railBadges', () => {
  it('says nothing when all is well', () => {
    expect(railBadges({ incidents: [], alerts: [], errors: 0, members: null })).toEqual({})
  })

  it('counts open incidents and firing alerts across the estate', () => {
    const got = railBadges({
      incidents: [incident('a'), incident('b'), incident('c', 'resolved')],
      alerts: [alert('a'), alert('b', { phase: 'pending' }), alert('c', { severity: 'critical' })],
      errors: 3,
      members: null,
    })
    expect(got['/incidents']).toEqual({ count: 2, tone: 'critical' })
    expect(got['/alerts']).toEqual({ count: 2, tone: 'critical' })
    expect(got['/errors']).toEqual({ tone: 'warning' })
  })

  it('narrows to the open application and leaves silenced alerts out', () => {
    const got = railBadges({
      incidents: [incident('a'), incident('z')],
      alerts: [alert('a', { silenced: 'sre' }), alert('a'), alert('z', { severity: 'critical' })],
      errors: 0,
      members: ['a'],
    })
    expect(got['/incidents']).toEqual({ count: 1, tone: 'critical' })
    expect(got['/alerts']).toEqual({ count: 1, tone: 'warning' })
    expect(got['/errors']).toBeUndefined()
  })
})
