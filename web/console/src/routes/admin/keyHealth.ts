import type { ApiKey } from '../../lib/api'

/*
 * What a key's dates say about it. An expired key is refused already; one
 * expiring within a fortnight is a pipeline about to stop; a key unused for a
 * quarter is probably a leaked or forgotten one, and the safest key to revoke.
 */

const DAY = 24 * 60 * 60 * 1000
export const EXPIRING_DAYS = 14
export const STALE_DAYS = 90

export type KeyHealth = 'expired' | 'expiring' | 'stale' | 'unused' | 'ok'

export function keyHealth(key: ApiKey, now: number): KeyHealth {
  if (key.expires_at) {
    const left = Date.parse(key.expires_at) - now
    if (left <= 0) return 'expired'
    if (left < EXPIRING_DAYS * DAY) return 'expiring'
  }
  if (!key.last_used_at) return Date.parse(key.created_at) < now - STALE_DAYS * DAY ? 'stale' : 'unused'
  return Date.parse(key.last_used_at) < now - STALE_DAYS * DAY ? 'stale' : 'ok'
}

/** An expiry a number of days from now, or none for 0. */
export function expiryFrom(days: number, now: number): string | undefined {
  return days > 0 ? new Date(now + days * DAY).toISOString() : undefined
}
