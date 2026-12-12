/*
 * The control page's screens, grouped. Values only — labels are catalogue
 * keys resolved at render — and in a module of its own so the command
 * palette can list them without pulling the admin screens into the main
 * bundle.
 */

export interface Tab {
  to: string
  /** A catalogue key, like the sidebar's: a label here would be the one
   *  piece of navigation that stayed English. */
  labelKey: string
  permission: string
  end?: boolean
}

export interface Group {
  labelKey: string
  tabs: Tab[]
}

export const ADMIN_GROUPS: Group[] = [
  {
    labelKey: 'admin.group.people',
    tabs: [
      { to: '/admin/users', labelKey: 'admin.tab.users', permission: 'users:read' },
      { to: '/admin/access', labelKey: 'admin.tab.access', permission: 'users:read' },
      { to: '/admin/invitations', labelKey: 'admin.tab.invitations', permission: 'users:read' },
      { to: '/admin/teams', labelKey: 'admin.tab.teams', permission: 'teams:read' },
      { to: '/admin/keys', labelKey: 'admin.tab.keys', permission: 'apikeys:read' },
    ],
  },
  {
    labelKey: 'admin.group.watching',
    tabs: [
      { to: '/admin/registry', labelKey: 'admin.tab.registry', permission: 'services:read' },
      { to: '/admin/rules', labelKey: 'admin.tab.rules', permission: 'alerts:read' },
      { to: '/admin/policies', labelKey: 'admin.tab.policies', permission: 'alerts:read' },
      { to: '/admin/synthetics', labelKey: 'admin.tab.synthetics', permission: 'alerts:read' },
      { to: '/admin/channels', labelKey: 'admin.tab.channels', permission: 'channels:read' },
    ],
  },
  {
    labelKey: 'admin.group.instance',
    tabs: [
      { to: '/admin/settings', labelKey: 'admin.tab.settings', permission: 'settings:read' },
      { to: '/admin/audit', labelKey: 'admin.tab.audit', permission: 'audit:read' },
      { to: '/admin/system', labelKey: 'admin.tab.system', permission: 'settings:read' },
      { to: '/admin/agents', labelKey: 'admin.tab.agents', permission: 'settings:read' },
    ],
  },
]
