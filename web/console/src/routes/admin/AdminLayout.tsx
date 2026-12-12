import { useEffect, useMemo } from 'react'
import { NavLink, Outlet, useLocation, useOutletContext } from 'react-router'

import { useAuth } from '../../auth/AuthProvider'
import { useResource } from '../../hooks/useResource'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'
import {
  getAgents,
  getApiKeys,
  getAudit,
  getChannels,
  getInvitations,
  getPolicies,
  getRegistry,
  getSettings,
  getSystemHealth,
  getTeams,
  getUsers,
} from '../../lib/api'
import type { Resource } from '../../hooks/useResource'
import { attention } from './attention'
import type { Attention } from './attention'
import { badgeFor } from './overview'
import type { Overview } from './overview'

/*
 * The control page and everything it leads to.
 *
 * Twelve screens in one row of tabs read as twelve unrelated things. They are three:
 * who may do what, what is being watched, and how the instance itself is running.
 *
 * Links are filtered by permission for the same reason the sidebar is: the API
 * refuses on its own, and showing a link that answers 403 teaches somebody that the
 * console is unreliable rather than that they lack a permission.
 */

interface Tab {
  to: string
  /** A catalogue key, like the sidebar's: a label here would be the one
   *  piece of navigation that stayed English. */
  labelKey: string
  permission: string
  end?: boolean
}

interface Group {
  labelKey: string
  tabs: Tab[]
}

const groups: Group[] = [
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

export interface AdminContext {
  overview: Resource<Overview>
  alerts: Attention[]
}

/** The overview AdminLayout read, for the home page; null outside the layout
 *  (a test that renders a page alone). */
export function useAdminOverview(): AdminContext | null {
  return useOutletContext<AdminContext | undefined>() ?? null
}

function useOverview(can: (permission: string) => boolean): Resource<Overview> {
  return useResource(
    async (signal) => {
      const read = <T,>(permission: string, get: () => Promise<T>) => (can(permission) ? get().catch(() => null) : Promise.resolve(null))
      const [users, invitations, teams, keys, registry, channels, policies, settings, system, agents, audit] = await Promise.all([
        read('users:read', () => getUsers(signal)),
        read('users:read', () => getInvitations(signal)),
        read('teams:read', () => getTeams(signal)),
        read('apikeys:read', () => getApiKeys(signal)),
        read('services:read', () => getRegistry({ signal })),
        read('channels:read', () => getChannels(signal)),
        read('alerts:read', () => getPolicies(signal)),
        read('settings:read', () => getSettings(signal)),
        read('settings:read', () => getSystemHealth(signal)),
        read('settings:read', () => getAgents(signal)),
        read('audit:read', () => getAudit({ limit: 8 }, signal)),
      ])
      return {
        users: users?.users ?? null,
        invitations: invitations?.invitations ?? null,
        teams: teams?.teams ?? null,
        keys: keys?.api_keys ?? null,
        registry: registry?.services ?? null,
        channels: channels?.channels ?? null,
        policies: policies?.policies ?? null,
        settings: settings?.settings ?? null,
        system: system ?? null,
        agents: agents?.agents ?? null,
        audit: audit?.entries ?? null,
      }
    },
    [can],
    0,
  )
}

export function AdminLayout() {
  const t = useT()
  const { can } = useAuth()
  const { pathname } = useLocation()
  const overview = useOverview(can)
  const data = overview.data
  const alerts = useMemo(() => (data ? attention(data, Date.now()) : []), [data])

  // Coming back to the home page reads again: whatever was fixed on the
  // screen just left should leave the list and the badge with it.
  const { reload } = overview
  useEffect(() => {
    if (pathname === '/admin' && data) reload()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pathname])

  const visible = groups
    .map((group) => ({ ...group, tabs: group.tabs.filter((tab) => can(tab.permission)) }))
    .filter((group) => group.tabs.length > 0)

  return (
    <section className="admin">
      <header className="admin-head">
        <h1 className="page-title">{t('admin.title')}</h1>
        <p className="admin-lede">{t('admin.lede')}</p>
      </header>

      <div className="admin-body">
        <nav className="admin-nav" aria-label={t('admin.title')}>
          <NavLink to="/admin" end className={({ isActive }) => (isActive ? 'admin-tab admin-tab-active' : 'admin-tab')}>
            {t('admin.tab.home')}
          </NavLink>
          {visible.map((group) => (
            <div className="admin-nav-group" key={group.labelKey}>
              <h2 className="admin-nav-title">{t(group.labelKey)}</h2>
              {group.tabs.map((tab) => {
                const badge = badgeFor(tab.to, alerts)
                return (
                  <NavLink key={tab.to} to={tab.to} className={({ isActive }) => (isActive ? 'admin-tab admin-tab-active' : 'admin-tab')}>
                    <span>{t(tab.labelKey)}</span>
                    {badge && (
                      <span className={badge.warn ? 'admin-tab-badge admin-tab-badge-warn' : 'admin-tab-badge'} aria-label={t('admin.badge', { count: badge.count })}>
                        {badge.count}
                      </span>
                    )}
                  </NavLink>
                )
              })}
            </div>
          ))}
        </nav>

        {/* One surface for whichever screen is open, like every other page's
            panels: a table floating on the backdrop read as unfinished. */}
        <div className="admin-surface">
          <Outlet context={{ overview, alerts } satisfies AdminContext} />
        </div>
      </div>
    </section>
  )
}
