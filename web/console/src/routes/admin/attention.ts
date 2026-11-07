import type { AdminUser, ApiKey, Invitation, NotificationChannel, RegistryEntry } from '../../lib/api'

/*
 * What is worth an administrator's look, from what the lists already say. A list
 * the caller may not read is null, and says nothing rather than "none".
 */

const STALE_KEY_MS = 90 * 24 * 60 * 60 * 1000

export interface Attention {
  key: 'locked' | 'oneOwner' | 'neverSignedIn' | 'pendingInvitations' | 'expiredInvitations' | 'staleKeys' | 'unfiled' | 'noChannels'
  count: number
  to: string
}

export function attention(
  lists: {
    users: readonly AdminUser[] | null
    invitations: readonly Invitation[] | null
    keys: readonly ApiKey[] | null
    registry: readonly RegistryEntry[] | null
    channels: readonly NotificationChannel[] | null
  },
  now: number,
): Attention[] {
  const out: Attention[] = []
  const add = (key: Attention['key'], count: number, to: string) => {
    if (count > 0) out.push({ key, count, to })
  }

  if (lists.users) {
    const active = lists.users.filter((user) => user.is_active)
    add('locked', active.filter((user) => user.locked_until && Date.parse(user.locked_until) > now).length, '/admin/users')
    // The one account that can never be locked out of its own instance is a second owner.
    if (active.filter((user) => user.role === 'owner').length === 1 && active.length > 1) add('oneOwner', 1, '/admin/users')
    add('neverSignedIn', active.filter((user) => !user.last_login_at).length, '/admin/users')
  }
  if (lists.invitations) {
    add('pendingInvitations', lists.invitations.filter((inv) => inv.status === 'pending').length, '/admin/invitations')
    add('expiredInvitations', lists.invitations.filter((inv) => inv.status === 'expired').length, '/admin/invitations')
  }
  if (lists.keys) {
    add(
      'staleKeys',
      lists.keys.filter((key) => Date.parse(key.last_used_at ?? key.created_at) < now - STALE_KEY_MS).length,
      '/admin/keys',
    )
  }
  if (lists.registry) {
    add(
      'unfiled',
      lists.registry.filter((entry) => !entry.retired_at && !entry.application && !entry.namespace).length,
      '/admin/registry?unfiled=1',
    )
  }
  if (lists.channels && lists.channels.length === 0) out.push({ key: 'noChannels', count: 1, to: '/admin/channels' })
  return out
}
