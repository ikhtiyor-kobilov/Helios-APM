import type { ReactNode } from 'react'
import { NavLink, useLocation } from 'react-router'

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
]

export function Sidebar() {
  const { search } = useLocation()

  return (
    <nav className="sidebar" aria-label="Primary">
      <ul className="nav-list">
        {items.map((item) => (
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
          Root cause analysis sits on each service page. The change log is fed by
          <code> POST /api/v1/ingest/changes</code>.
        </p>
      </div>
    </nav>
  )
}
