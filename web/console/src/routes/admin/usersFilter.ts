import type { AdminUser, Role } from '../../lib/api'

/*
 * What the people list can be narrowed to, as pure functions.
 *
 * "Dormant" is an active account that has not signed in for a quarter: the
 * account most likely to belong to somebody who has left, and still able to
 * sign in. "Never" is an active account that has not signed in at all — an
 * invitation accepted and forgotten, or a password nobody was told.
 */

export const DORMANT_MS = 90 * 24 * 60 * 60 * 1000

export type UserState = 'active' | 'dormant' | 'never' | 'inactive'

export function userState(user: AdminUser, now: number): UserState {
  if (!user.is_active) return 'inactive'
  if (!user.last_login_at) return 'never'
  return Date.parse(user.last_login_at) < now - DORMANT_MS ? 'dormant' : 'active'
}

export interface UserFilter {
  role: Role | ''
  state: UserState | ''
}

export function filterUsers(users: readonly AdminUser[], filter: UserFilter, now: number): AdminUser[] {
  return users.filter((user) => (!filter.role || user.role === filter.role) && (!filter.state || userState(user, now) === filter.state))
}

/** Two letters for the avatar: the initials of the name, else of the address. */
export function initials(user: Pick<AdminUser, 'display_name' | 'email'>): string {
  const name = (user.display_name || user.email.split('@')[0] || '?').trim()
  const parts = name.split(/[\s._-]+/).filter(Boolean)
  const letters = parts.length > 1 ? parts[0]![0]! + parts[1]![0]! : name.slice(0, 2)
  return letters.toUpperCase()
}
