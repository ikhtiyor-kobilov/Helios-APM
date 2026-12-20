import { describe, expect, it } from 'vitest'

import type { ApiKey } from '../../lib/api'
import { securityChecks } from './security'

const now = Date.parse('2026-12-21T00:00:00Z')
const day = 24 * 3600_000
const key = (over: Partial<ApiKey>): ApiKey => ({ id: 1, name: 'k', prefix: 'hk_', scopes: [], created_at: new Date(now - day).toISOString(), last_used_at: new Date(now).toISOString(), ...over }) as ApiKey

describe('securityChecks', () => {
  it('points at the one owner without a second factor, and counts idle sessions', () => {
    const checks = securityChecks({ without_2fa: [{ id: 3, email: 'o@x', role: 'owner' }], sessions: { active: 64, idle: 60 } }, null, now)
    expect(checks).toEqual([
      { key: 'twoFactor', ok: false, params: { count: 1, who: 'o@x' }, to: '/admin/users/3' },
      { key: 'sessions', ok: false, params: { active: 64, idle: 60 }, to: '/admin/users' },
    ])
  })

  it('judges the keys it can see, and says nothing of what it cannot', () => {
    const checks = securityChecks(null, [key({ expires_at: new Date(now - day).toISOString() }), key({}), key({ last_used_at: new Date(now - 100 * day).toISOString() })], now)
    expect(checks).toEqual([{ key: 'keys', ok: false, params: { total: 3, expired: 1, expiring: 0, stale: 1 }, to: '/admin/keys' }])
    expect(securityChecks(null, null, now)).toEqual([])
  })

  it('is all clear when nothing is wrong', () => {
    const checks = securityChecks({ without_2fa: [], sessions: { active: 2, idle: 0 } }, [key({})], now)
    expect(checks.every((check) => check.ok)).toBe(true)
  })
})
