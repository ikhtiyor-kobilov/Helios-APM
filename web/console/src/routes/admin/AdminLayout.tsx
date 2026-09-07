import { NavLink, Outlet } from 'react-router'

import { useAuth } from '../../auth/AuthProvider'
import './admin.css'

/*
 * The administration section.
 *
 * Tabs are filtered by permission for the same reason the sidebar is: the API
 * refuses on its own, and showing a tab that answers 403 teaches somebody that
 * the console is unreliable rather than that they lack a permission.
 */

interface Tab {
  to: string
  label: string
  permission: string
}

const tabs: Tab[] = [
  { to: '/admin/users', label: 'Users', permission: 'users:read' },
  { to: '/admin/invitations', label: 'Invitations', permission: 'users:read' },
  { to: '/admin/teams', label: 'Teams', permission: 'teams:read' },
  { to: '/admin/keys', label: 'API keys', permission: 'apikeys:read' },
  { to: '/admin/registry', label: 'Services', permission: 'services:read' },
  // Behind the same permission as the service registry: a repository is part
  // of a service's registration, not a separate kind of thing to govern.
  { to: '/admin/repositories', label: 'Repositories', permission: 'services:read' },
  { to: '/admin/rules', label: 'Alert rules', permission: 'alerts:read' },
  { to: '/admin/channels', label: 'Channels', permission: 'channels:read' },
  { to: '/admin/settings', label: 'Settings', permission: 'settings:read' },
  { to: '/admin/audit', label: 'Audit', permission: 'audit:read' },
]

export function AdminLayout() {
  const { can } = useAuth()
  const visible = tabs.filter((tab) => can(tab.permission))

  return (
    <section className="admin">
      <header className="admin-head">
        <h1>Administration</h1>
        <p className="admin-lede">
          Who may sign in, what they may see, how services are described, and how
          long telemetry is kept.
        </p>
      </header>

      <nav className="admin-tabs" aria-label="Administration">
        {visible.map((tab) => (
          <NavLink
            key={tab.to}
            to={tab.to}
            className={({ isActive }) => (isActive ? 'admin-tab admin-tab-active' : 'admin-tab')}
          >
            {tab.label}
          </NavLink>
        ))}
      </nav>

      <Outlet />
    </section>
  )
}
