import type { AdminSecurity, ApiKey } from '../../lib/api'
import { keyHealth } from './keyHealth'

/*
 * The admin home's security card: three questions an administrator should be
 * able to answer at a glance, each "fine" or "look here" with the page that
 * fixes it. A list the caller cannot read is left out rather than read as
 * fine — "no keys are expired" is not what "you may not see the keys" means.
 */

export interface SecurityCheck {
  key: 'twoFactor' | 'sessions' | 'keys'
  ok: boolean
  params: Record<string, string | number>
  to: string
}

export function securityChecks(security: AdminSecurity | null, keys: readonly ApiKey[] | null, now: number): SecurityCheck[] {
  const out: SecurityCheck[] = []
  if (security) {
    const missing = security.without_2fa
    out.push({
      key: 'twoFactor',
      ok: missing.length === 0,
      params: { count: missing.length, who: missing.map((user) => user.email).join(', ') },
      // One account is one page; several are the list.
      to: missing.length === 1 ? `/admin/users/${missing[0]!.id}` : '/admin/users',
    })
    out.push({
      key: 'sessions',
      ok: security.sessions.idle === 0,
      params: { active: security.sessions.active, idle: security.sessions.idle },
      to: '/admin/users',
    })
  }
  if (keys) {
    const counts = { expired: 0, expiring: 0, stale: 0 }
    for (const key of keys) {
      const health = keyHealth(key, now)
      if (health === 'expired' || health === 'expiring' || health === 'stale') counts[health]++
    }
    out.push({ key: 'keys', ok: counts.expired + counts.expiring + counts.stale === 0, params: { total: keys.length, ...counts }, to: '/admin/keys' })
  }
  return out
}
