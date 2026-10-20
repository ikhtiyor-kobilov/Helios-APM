import { describe, expect, it } from 'vitest'

import type { Application, ChangeEvent, Incident, ServiceSummary, SLO } from '../lib/api'
import { appExtras } from './appExtras'

const app = (name: string, services: string[]) => ({ name, services }) as Application

describe('appExtras', () => {
  const apps = [app('shop', ['cart', 'checkout']), app('billing', ['ledger'])]

  it('joins each source to the application whose service it names', () => {
    const got = appExtras(apps, {
      slos: [{ service: 'cart', budget: { remaining_fraction: 0.4 } }, { service: 'checkout', budget: { remaining_fraction: -0.1 } }] as SLO[],
      incidents: [{ service: 'cart', status: 'open' }, { service: 'cart', status: 'resolved' }, { service: 'ledger', status: 'acknowledged' }] as Incident[],
      changes: [
        { id: 1, kind: 'deploy', service: 'cart', occurred_at: '2026-10-20T09:00:00Z' },
        { id: 2, kind: 'config', service: 'cart', occurred_at: '2026-10-20T11:00:00Z' },
        { id: 3, kind: 'rollback', service: 'checkout', occurred_at: '2026-10-20T10:00:00Z' },
      ] as ChangeEvent[],
      services: [
        { name: 'cart', last_seen: '2026-10-20T11:59:00Z' },
        { name: 'checkout', last_seen: '2026-10-20T11:58:00Z' },
        { name: 'ledger', last_seen: '0001-01-01T00:00:00Z' },
      ] as ServiceSummary[],
    })
    expect(got.get('shop')).toMatchObject({ budget: -0.1, incidents: 1, lastSeen: '2026-10-20T11:59:00Z' })
    // The newest deploy or rollback; a config change is not a deploy.
    expect(got.get('shop')?.lastDeploy?.id).toBe(3)
    // Go's zero time is "never seen", not a timestamp.
    expect(got.get('billing')).toMatchObject({ budget: null, incidents: 1, lastSeen: null, lastDeploy: null })
  })

  it('says unknown, not zero, for a source it could not read', () => {
    expect(appExtras(apps, {}).get('shop')).toMatchObject({ incidents: null, budget: null })
    expect(appExtras(apps, { incidents: [] }).get('shop')?.incidents).toBe(0)
  })
})
