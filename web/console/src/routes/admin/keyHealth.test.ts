import { describe, expect, it } from 'vitest'

import type { ApiKey } from '../../lib/api'
import { expiryFrom, keyHealth } from './keyHealth'

const NOW = Date.parse('2026-12-13T00:00:00Z')
const key = (patch: Partial<ApiKey>): ApiKey => ({ id: 1, name: 'k', prefix: 'hk_1', scopes: ['ingest'], created_by: 1, created_at: '2026-12-01T00:00:00Z', ...patch })

describe('key health', () => {
  it('reads the dates in order of urgency', () => {
    expect(keyHealth(key({ expires_at: '2026-12-01T00:00:00Z', last_used_at: '2026-12-12T00:00:00Z' }), NOW)).toBe('expired')
    expect(keyHealth(key({ expires_at: '2026-12-20T00:00:00Z' }), NOW)).toBe('expiring')
    expect(keyHealth(key({ last_used_at: '2026-08-01T00:00:00Z' }), NOW)).toBe('stale')
    expect(keyHealth(key({ created_at: '2026-01-01T00:00:00Z' }), NOW)).toBe('stale')
    expect(keyHealth(key({}), NOW)).toBe('unused')
    expect(keyHealth(key({ last_used_at: '2026-12-12T00:00:00Z', expires_at: '2027-06-01T00:00:00Z' }), NOW)).toBe('ok')
  })

  it('turns a number of days into an expiry, and 0 into none', () => {
    expect(expiryFrom(30, NOW)).toBe('2027-01-12T00:00:00.000Z')
    expect(expiryFrom(0, NOW)).toBeUndefined()
  })
})
