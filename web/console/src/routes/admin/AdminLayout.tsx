import { NavLink, Outlet } from 'react-router'

import { useAuth } from '../../auth/AuthProvider'
import './admin.css'
import { useT } from '../../i18n/I18nProvider'

/*
 * The administration section.
 *
 * Tabs are filtered by permission for the same reason the sidebar is: the API
 * refuses on its own, and showing a tab that answers 403 teaches somebody that
 * the console is unreliable rather than that they lack a permission.
 */

interface Tab {
  to: string
  /** A catalogue key, like the sidebar's: a label here would be the one
   *  piece of navigation that stayed English. */
  labelKey: string
  permission: string
}

const tabs: Tab[] = [
  { to: '/admin/users', labelKey: 'admin.tab.users', permission: 'users:read' },
  { to: '/admin/invitations', labelKey: 'admin.tab.invitations', permission: 'users:read' },
  { to: '/admin/teams', labelKey: 'admin.tab.teams', permission: 'teams:read' },
  { to: '/admin/keys', labelKey: 'admin.tab.keys', permission: 'apikeys:read' },
  { to: '/admin/registry', labelKey: 'admin.tab.registry', permission: 'services:read' },
  { to: '/admin/rules', labelKey: 'admin.tab.rules', permission: 'alerts:read' },
  { to: '/admin/policies', labelKey: 'admin.tab.policies', permission: 'alerts:read' },
  { to: '/admin/synthetics', labelKey: 'admin.tab.synthetics', permission: 'alerts:read' },
  { to: '/admin/channels', labelKey: 'admin.tab.channels', permission: 'channels:read' },
  { to: '/admin/settings', labelKey: 'admin.tab.settings', permission: 'settings:read' },
  { to: '/admin/audit', labelKey: 'admin.tab.audit', permission: 'audit:read' },
  { to: '/admin/system', labelKey: 'admin.tab.system', permission: 'settings:read' },
]

export function AdminLayout() {
  const t = useT()
  const { can } = useAuth()
  const visible = tabs.filter((tab) => can(tab.permission))

  return (
    <section className="admin">
      <header className="admin-head">
        <h1 className="page-title">{t('admin.title')}</h1>
        <p className="admin-lede">{t('admin.lede')}</p>
      </header>

      <nav className="admin-tabs" aria-label={t('admin.title')}>
        {visible.map((tab) => (
          <NavLink
            key={tab.to}
            to={tab.to}
            className={({ isActive }) => (isActive ? 'admin-tab admin-tab-active' : 'admin-tab')}
          >
            {t(tab.labelKey)}
          </NavLink>
        ))}
      </nav>

      {/* One surface for whichever screen is open, like every other page's
          panels: a table floating on the backdrop read as unfinished. */}
      <div className="admin-surface">
        <Outlet />
      </div>
    </section>
  )
}
