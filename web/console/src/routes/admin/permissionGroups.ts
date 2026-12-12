/*
 * Permissions as somebody reads them: by area, each action granted or not.
 *
 * "alerts:read, alerts:write, alerts:ack" in a flat list of thirty is a
 * string to search; "Alerts — read ✓ write ✓ acknowledge ✓" beside "Users —
 * read ✗ write ✗" answers "can this person …?" at a glance. The area and
 * the action are the two halves of the permission's own name.
 */

export interface PermissionArea {
  area: string
  actions: { action: string; granted: boolean }[]
}

export function groupPermissions(all: readonly string[], granted: readonly string[]): PermissionArea[] {
  const has = new Set(granted)
  const areas = new Map<string, PermissionArea>()
  for (const permission of all) {
    const [area = permission, action = ''] = permission.split(':')
    let entry = areas.get(area)
    if (!entry) {
      entry = { area, actions: [] }
      areas.set(area, entry)
    }
    entry.actions.push({ action, granted: has.has(permission) })
  }
  return [...areas.values()]
}
