import type { AdminUser, Role } from '../../lib/api'

/*
 * What the people list can be narrowed to, as pure functions.
 *
 * "Dormant" is an active account that has not signed in for a quarter: the
 * account most likely to belong to somebody who has left, and still able to
 * sign in. "Never" is an active account that has not signed in at all — an
 * invitation accepted and forgotten, or a password nobody was told.
 */

const DORMANT_MS = 90 * 24 * 60 * 60 * 1000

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
