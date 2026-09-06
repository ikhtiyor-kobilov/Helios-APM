import type { ReactNode } from 'react'
import { NavLink, useLocation } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { useQueryState } from '../state/query'

/*
 * Navigation keeps the query string.
 *
 * Moving from the service list to the map is a change of view, not a change of
 * question: dropping ?range and ?env on the way would re-ask about the last
 * fifteen minutes of every environment and quietly lose the incident.
 */

interface Item {
  to: string
  label: string
  icon: ReactNode
  end?: boolean
  /** Hidden from a principal that does not hold this. The API refuses too;
   *  this only saves them a click that was always going to 403. */
  permission?: string
  /** Hidden when the instance does not store this pillar. Its routes are not
   *  registered at all, so the link would only ever reach a 404. */
  pillar?: 'logs' | 'metrics' | 'profiles'
}

const items: Item[] = [
  {
    to: '/',
    label: 'Services',
    end: true,
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <rect x="1.5" y="2.5" width="13" height="3" rx="1.2" />
        <rect x="1.5" y="6.5" width="13" height="3" rx="1.2" />
        <rect x="1.5" y="10.5" width="13" height="3" rx="1.2" />
      </svg>
    ),
  },
  {
    to: '/map',
    label: 'Service map',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M4.6 5.6L11 3.4M4.9 8.6l6.1 3.2M12 5.4v5" />
        <circle cx="3.2" cy="4.6" r="2" />
        <circle cx="12.6" cy="3.2" r="1.7" />
        <circle cx="12.6" cy="12.6" r="1.7" />
        <circle cx="3.2" cy="9.6" r="2" />
      </svg>
    ),
  },
  {
    to: '/traces',
    label: 'Traces',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <rect x="1.8" y="3" width="10" height="2.4" rx="1.2" />
        <rect x="4.4" y="6.8" width="9.8" height="2.4" rx="1.2" />
        <rect x="6.6" y="10.6" width="5.6" height="2.4" rx="1.2" />
      </svg>
    ),
  },
  {
    to: '/logs',
    label: 'Logs',
    pillar: 'logs',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M2.6 3.6h10.8M2.6 6.6h7.6M2.6 9.6h10.8M2.6 12.6h5.4" />
      </svg>
    ),
  },
  {
    to: '/metrics',
    label: 'Metrics',
    pillar: 'metrics',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M1.8 12.4 5.4 7.6l3 2.6 5.8-6.6" />
        <path d="M1.8 14.2h12.4" />
      </svg>
    ),
  },
  {
    to: '/profiles',
    label: 'Profiles',
    pillar: 'profiles',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <rect x="1.8" y="2.6" width="12.4" height="2.6" rx="1" />
        <rect x="1.8" y="6.7" width="8.4" height="2.6" rx="1" />
        <rect x="1.8" y="10.8" width="4.6" height="2.6" rx="1" />
      </svg>
    ),
  },
  {
    to: '/changes',
    label: 'Changes',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M8 1.8v12.4" />
        <circle cx="8" cy="4.4" r="1.8" />
        <circle cx="8" cy="11.4" r="1.8" />
      </svg>
    ),
  },
  {
    to: '/alerts',
    label: 'Alerts',
    permission: 'alerts:read',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M4 6.6a4 4 0 0 1 8 0c0 2.6.8 3.8 1.4 4.4H2.6C3.2 10.4 4 9.2 4 6.6Z" />
        <path d="M6.6 13.2a1.6 1.6 0 0 0 2.8 0" />
      </svg>
    ),
  },
  {
    to: '/incidents',
    label: 'Incidents',
    permission: 'incidents:read',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M8 2.2 14.4 13.4H1.6L8 2.2Z" />
        <path d="M8 6.4v3.2M8 11.4v.2" />
      </svg>
    ),
  },
  {
    to: '/slos',
    label: 'SLOs',
    permission: 'slo:read',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M2 12.6A6.4 6.4 0 1 1 14 12.6" />
        <path d="M8 12.4 11.4 6" />
      </svg>
    ),
  },
  {
    to: '/setup',
    label: 'Quick setup',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M8 1.6v3.2M8 11.2v3.2M1.6 8h3.2M11.2 8h3.2" />
        <circle cx="8" cy="8" r="3.1" />
      </svg>
    ),
  },
  {
    to: '/admin',
    label: 'Administration',
    permission: 'users:read',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <circle cx="6" cy="5.2" r="2.6" />
        <path d="M1.6 13.4c0-2.5 2-4.2 4.4-4.2s4.4 1.7 4.4 4.2" />
        <path d="M11 3.2a2.6 2.6 0 0 1 0 4.6M12.2 9.6c1.4.5 2.2 1.9 2.2 3.8" />
      </svg>
    ),
  },
]

export function Sidebar() {
  const { search } = useLocation()
  const { can } = useAuth()
  const { health } = useQueryState()

  // An API that does not report its pillars is an older one, and every pillar
  // is assumed on: hiding a working view is worse than offering one that turns
  // out to be empty.
  const pillars = health.data?.pillars
  const visible = items.filter(
    (item) =>
      (!item.permission || can(item.permission)) &&
      (!item.pillar || !pillars || pillars[item.pillar]),
  )

  return (
    <nav className="sidebar" aria-label="Primary">
      <ul className="nav-list">
        {visible.map((item) => (
          <li key={item.to}>
            <NavLink
              to={{ pathname: item.to, search }}
              end={item.end}
              className={({ isActive }) => (isActive ? 'nav-item nav-item-active' : 'nav-item')}
            >
              <span className="nav-icon">{item.icon}</span>
              {item.label}
            </NavLink>
          </li>
        ))}
      </ul>

      <div className="nav-footer">
        <p className="nav-note">
          Root cause analysis sits on each service page. Quick setup issues an
          ingest key and says whether the first span arrived.
        </p>
      </div>
    </nav>
  )
}
