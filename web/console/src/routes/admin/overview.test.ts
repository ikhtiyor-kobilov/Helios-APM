import { describe, expect, it } from 'vitest'

import type { Overview } from './overview'
import { badgeFor, setupSteps, systemSigns } from './overview'
import type { SystemHealth } from '../../lib/api'

const none: Overview = {
  users: null,
  invitations: null,
  teams: null,
  keys: null,
  registry: null,
  channels: null,
  policies: null,
  settings: null,
  system: null,
  agents: null,
  audit: null,
  security: null,
}

describe('setup steps', () => {
  it('says nothing about what it may not read', () => {
    expect(setupSteps(none)).toBeNull()
  })

  it('marks each step from the lists it can see', () => {
    const steps = setupSteps({
      ...none,
      channels: [],
      users: [{ is_active: true } as never],
      invitations: [{ status: 'pending' } as never],
      settings: { otlp_http_endpoint: '', otlp_grpc_endpoint: 'h:4317' } as never,
    })
    expect(steps?.map((step) => [step.key, step.done])).toEqual([
      ['endpoint', true],
      ['channel', false],
      ['person', true],
    ])
  })
})

describe('system signs', () => {
  const system = {
    ready: [{ name: 'clickhouse', ok: true, latency_ms: 1 }, { name: 'postgres', ok: false, latency_ms: 0 }],
    workers: [{ name: 'alerts', leader: true, runs: 3, failures: 1, last_duration_ms: 1, last_error: 'boom' }],
    storage: { disks: [{ name: 'a', path: '/', free_bytes: 50, total_bytes: 100 }, { name: 'b', path: '/b', free_bytes: 5, total_bytes: 100 }] },
    notifications: { recent: 4, failed: 0 },
  } as unknown as SystemHealth

  it('reads the worst of each part', () => {
    const signs = systemSigns(system, [{ disconnected_at: '2026-12-01T00:00:00Z' } as never, { healthy: true } as never])
    expect(signs.map((sign) => [sign.key, sign.health])).toEqual([
      ['ready', 'critical'],
      ['disk', 'critical'],
      ['workers', 'critical'],
      ['notifications', 'ok'],
      ['agents', 'warn'],
    ])
    expect(signs[0]!.params.names).toBe('postgres')
    expect(signs[1]!.params.free).toBe(5)
  })
})

describe('sidebar badges', () => {
  it('adds up what points at a page and says whether any of it is a problem', () => {
    const items = [
      { key: 'pendingInvitations', count: 2, to: '/admin/invitations', level: 'info' },
      { key: 'expiredInvitations', count: 1, to: '/admin/invitations', level: 'warn' },
      { key: 'unfiled', count: 4, to: '/admin/registry?unfiled=1', level: 'info' },
    ] as const
    expect(badgeFor('/admin/invitations', items)).toEqual({ count: 3, warn: true })
    expect(badgeFor('/admin/registry', items)).toEqual({ count: 4, warn: false })
    expect(badgeFor('/admin/users', items)).toBeNull()
  })
})
