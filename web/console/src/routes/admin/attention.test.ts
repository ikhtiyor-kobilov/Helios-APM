import { describe, expect, it } from 'vitest'

import type { AdminUser, ApiKey, Invitation, RegistryEntry } from '../../lib/api'
import { attention } from './attention'

const NOW = Date.parse('2026-11-07T12:00:00Z')
const days = (n: number) => new Date(NOW - n * 86_400_000).toISOString()

const user = (over: Partial<AdminUser>) =>
  ({ id: 1, email: 'a@b.c', display_name: 'a', role: 'viewer', scope_mode: 'all', is_active: true, last_login_at: days(1), created_at: days(9), ...over }) as AdminUser

const empty = { users: null, invitations: null, keys: null, registry: null, channels: null }
const keys = (list: ReturnType<typeof attention>) => list.map((item) => item.key)

describe('what wants an administrator', () => {
  it('says nothing about a list the caller may not read', () => {
    expect(attention(empty, NOW)).toEqual([])
  })

  it('finds a locked account and one that never signed in', () => {
    const found = attention({ ...empty, users: [user({ locked_until: days(-1) }), user({ last_login_at: undefined })] }, NOW)
    expect(keys(found)).toEqual(['locked', 'neverSignedIn'])
  })

  it('warns of a single owner only when there is somebody else', () => {
    expect(keys(attention({ ...empty, users: [user({ role: 'owner' })] }, NOW))).toEqual([])
    expect(keys(attention({ ...empty, users: [user({ role: 'owner' }), user({})] }, NOW))).toEqual(['oneOwner'])
  })

  it('does not count a disabled account', () => {
    expect(attention({ ...empty, users: [user({ is_active: false, last_login_at: undefined })] }, NOW)).toEqual([])
  })

  it('counts invitations by what they need, problems first', () => {
    const invitations = [{ status: 'pending' }, { status: 'pending' }, { status: 'expired' }, { status: 'accepted' }] as Invitation[]
    expect(attention({ ...empty, invitations }, NOW).map((item) => [item.key, item.count, item.level])).toEqual([
      ['expiredInvitations', 1, 'warn'],
      ['pendingInvitations', 2, 'info'],
    ])
  })

  it('finds a key nothing has used in a quarter', () => {
    const list = [
      { created_at: days(200), last_used_at: days(100) },
      { created_at: days(200), last_used_at: days(1) },
      { created_at: days(100) },
    ] as ApiKey[]
    expect(attention({ ...empty, keys: list }, NOW)[0]).toMatchObject({ key: 'staleKeys', count: 2 })
  })

  it('counts a service filed under nothing, and not a retired one', () => {
    const registry = [{ service: 'a' }, { service: 'b', namespace: 'shop' }, { service: 'c', application: 'shop' }, { service: 'd', retired_at: days(1) }] as RegistryEntry[]
    expect(attention({ ...empty, registry }, NOW)[0]).toMatchObject({ key: 'unfiled', count: 1 })
  })

  it('says when no alert can reach anybody', () => {
    expect(keys(attention({ ...empty, channels: [] }, NOW))).toEqual(['noChannels'])
  })
})
