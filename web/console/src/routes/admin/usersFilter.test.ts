import { describe, expect, it } from 'vitest'

import type { AdminUser } from '../../lib/api'
import { filterUsers, initials, userState } from './usersFilter'

const NOW = Date.parse('2026-12-13T00:00:00Z')
const user = (patch: Partial<AdminUser>): AdminUser =>
  ({ id: 1, email: 'ada.lovelace@example.com', display_name: '', role: 'viewer', is_active: true, scope_mode: 'all', last_login_at: '2026-12-10T00:00:00Z', ...patch }) as AdminUser

describe('people filters', () => {
  it('tells a quarter-silent account from one that never signed in', () => {
    expect(userState(user({}), NOW)).toBe('active')
    expect(userState(user({ last_login_at: '2026-08-01T00:00:00Z' }), NOW)).toBe('dormant')
    expect(userState(user({ last_login_at: undefined }), NOW)).toBe('never')
    expect(userState(user({ is_active: false, last_login_at: undefined }), NOW)).toBe('inactive')
  })

  it('narrows by role and state together', () => {
    const list = [user({ id: 1 }), user({ id: 2, role: 'admin' }), user({ id: 3, role: 'admin', last_login_at: '2026-01-01T00:00:00Z' })]
    expect(filterUsers(list, { role: 'admin', state: '' }, NOW).map((u) => u.id)).toEqual([2, 3])
    expect(filterUsers(list, { role: 'admin', state: 'dormant' }, NOW).map((u) => u.id)).toEqual([3])
  })

  it('makes initials from the name, else from the address', () => {
    expect(initials({ display_name: 'Ada Lovelace', email: 'x@y' })).toBe('AL')
    expect(initials({ display_name: '', email: 'ada.lovelace@example.com' })).toBe('AL')
    expect(initials({ display_name: 'sre', email: 'x@y' })).toBe('SR')
  })
})
