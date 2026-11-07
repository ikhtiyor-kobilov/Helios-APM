import { describe, expect, it } from 'vitest'

import { indexOverlays } from './overlays'
import type { Alert, ChangeEvent } from '../lib/api'

const alert = (over: Partial<Alert>): Alert => ({
  fingerprint: 'fp',
  rule_id: 1,
  rule: 'rule',
  severity: 'warning',
  service: 'checkout',
  phase: 'firing',
  summary: 'summary',
  value: 1,
  since: '2026-09-14T10:00:00Z',
  ...over,
})

const change = (over: Partial<ChangeEvent>): ChangeEvent => ({
  id: 1,
  kind: 'deploy',
  service: 'checkout',
  environment: 'production',
  occurred_at: '2026-09-14T10:00:00Z',
  ...over,
})

describe('indexOverlays', () => {
  it('keeps only what is still unresolved', () => {
    const index = indexOverlays({
      alerts: [
        alert({ fingerprint: 'a', phase: 'firing' }),
        alert({ fingerprint: 'b', phase: 'pending' }),
        // A resolved alert is history, and history belongs on the alerts page.
        alert({ fingerprint: 'c', phase: 'resolved' }),
      ],
      changes: [],
      env: '',
    })
    expect(index.get('checkout')?.alerts).toHaveLength(2)
  })

  it('reports the worst severity, not the newest', () => {
    const index = indexOverlays({
      alerts: [alert({ fingerprint: 'a', severity: 'info' }), alert({ fingerprint: 'b', severity: 'critical' })],
      changes: [],
      env: '',
    })
    expect(index.get('checkout')?.severity).toBe('critical')
  })

  it('honours the environment the map is filtered to', () => {
    const index = indexOverlays({
      alerts: [
        alert({ fingerprint: 'a', environment: 'production' }),
        alert({ fingerprint: 'b', environment: 'staging' }),
      ],
      changes: [],
      env: 'production',
    })
    expect(index.get('checkout')?.alerts).toHaveLength(1)
  })

  it('counts the deploys and keeps the most recent', () => {
    const index = indexOverlays({
      alerts: [],
      changes: [
        change({ id: 1, occurred_at: '2026-09-14T10:00:00Z', version: '1.0.0' }),
        change({ id: 2, occurred_at: '2026-09-14T11:00:00Z', version: '1.1.0' }),
        // Config changes are changes, but a marker that means "somebody
        // deployed" must not fire for one.
        change({ id: 3, kind: 'config', occurred_at: '2026-09-14T12:00:00Z' }),
      ],
      env: '',
    })
    const overlay = index.get('checkout')
    expect(overlay?.deploys).toBe(2)
    expect(overlay?.lastDeploy?.version).toBe('1.1.0')
  })

  it('has no entry for a service nothing happened to', () => {
    const index = indexOverlays({ alerts: [], changes: [], env: '' })
    expect(index.get('checkout')).toBeUndefined()
  })
})
