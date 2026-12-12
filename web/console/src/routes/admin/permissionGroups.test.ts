import { describe, expect, it } from 'vitest'

import { groupPermissions } from './permissionGroups'

describe('permissions by area', () => {
  it('groups by the half before the colon and marks what is granted', () => {
    expect(groupPermissions(['alerts:read', 'alerts:write', 'users:read'], ['alerts:read'])).toEqual([
      { area: 'alerts', actions: [{ action: 'read', granted: true }, { action: 'write', granted: false }] },
      { area: 'users', actions: [{ action: 'read', granted: false }] },
    ])
  })
})
