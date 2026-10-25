import { useCallback, useEffect, useState } from 'react'
import type { ReactNode } from 'react'
import { NavLink, useLocation, useNavigate } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { UNASSIGNED_APP, appTarget } from '../lib/app'
import { useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'

/*
 * Navigation keeps the query string.
 *
 * Moving from the service list to the map is a change of view, not a change of
 * question: dropping ?range and ?env on the way would re-ask about the last
 * fifteen minutes of every environment and quietly lose the incident.
 *
 * And it is grouped, which it was not.
 *
 * Fourteen links in one flat column is a rail somebody who already knows this
 * console can use and nobody else can: nothing on the screen said that traces,
 * logs and metrics are three ways of asking one question, or that
 * alerts and incidents are what happens when the answer is bad. The groups are
 * those questions — what is running, why is it doing that, what is wrong — so
 * a link can be found by what it is for rather than by having been seen
 * before.
 */

interface Item {
  to: string
  /** A catalogue key, not a label: the navigation is the first thing a
   *  non-English operator reads, and a hard-coded string here would leave the
   *  rest of a translated console reachable only through English menus. */
  labelKey: string
  icon: ReactNode
  end?: boolean
  /** Hidden from a principal that does not hold this. The API refuses too;
   *  this only saves them a click that was always going to 403. */
  permission?: string
  /** Hidden when the instance does not store this pillar. Its routes are not
   *  registered at all, so the link would only ever reach a 404. */
  pillar?: 'logs' | 'metrics'
  /** Clicked again while already open, the link leaves the application for
   *  the list of them: with a hundred applications, switching should not mean
   *  hunting for "none" in the picker first. */
  leaveOnRepeat?: boolean
}

interface Group {
  /** A catalogue key. The last group has none: setup, the guide and the admin
   *  screens are not a question about the system but the console's own
   *  furniture, and a heading over them would say less than the gap does. */
  labelKey?: string
  /** A title that is not a catalogue word: the selected application's name. */
  label?: string
  items: Item[]
  /** The section's id, for the header tab that opens it. */
  id?: string
  /** False for a section reached from the header's icons, not a tab. */
  tab?: boolean
  /** The heading folds the group, as a classic APM's tree does; 'closed' starts
   *  it folded unless the open page is inside it. */
  fold?: 'open' | 'closed'
}

/* What the services call but do not run: a node with lines leaving it. */
const REMOTE: Item = {
  to: '/backends',
  labelKey: 'nav.remote',
  icon: (
    <svg viewBox="0 0 16 16" aria-hidden="true">
      <circle cx="4" cy="8" r="2.2" />
      <path d="M6.2 8h3.6M8.6 4.4l3 0M8.6 11.6h3" />
      <circle cx="13" cy="4.4" r="1.4" />
      <circle cx="13" cy="11.6" r="1.4" />
    </svg>
  ),
}

/* What is running. The applications are the front door; the service list is
   the same fleet one service at a time, and a dashboard is either of those
   with the questions already chosen. The map is not here: it is always one
   application's, so it lives in that application's group (navGroups). */
const WATCH: Item[] = [
  {
    /* Services grouped into what a team ships: boxes inside a frame. */
    to: '/applications',
    labelKey: 'nav.applications',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <rect x="1.4" y="1.8" width="13.2" height="12.4" rx="2" />
        <rect x="3.6" y="4.4" width="3.6" height="3.2" rx="0.8" />
        <rect x="8.8" y="4.4" width="3.6" height="3.2" rx="0.8" />
        <rect x="3.6" y="9.2" width="8.8" height="2.6" rx="0.8" />
      </svg>
    ),
  },
  {
    to: '/services',
    labelKey: 'nav.services',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <rect x="1.5" y="2.5" width="13" height="3" rx="1.2" />
        <rect x="1.5" y="6.5" width="13" height="3" rx="1.2" />
        <rect x="1.5" y="10.5" width="13" height="3" rx="1.2" />
      </svg>
    ),
  },
  {
    /* A request entering and crossing: what a customer asked for, end to end. */
    to: '/transactions',
    labelKey: 'nav.transactions',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M1.8 8h9.4M8.6 4.6 12 8l-3.4 3.4" />
        <circle cx="13.6" cy="8" r="1.2" />
      </svg>
    ),
  },
  {
    /* A cylinder: the one shape every operator reads as "the database". The
       page holds every other backend too — caches, brokers, outside APIs. */
    to: '/databases',
    labelKey: 'nav.databases',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <ellipse cx="8" cy="3.6" rx="5.4" ry="2.1" />
        <path d="M2.6 3.6v8.8c0 1.2 2.4 2.1 5.4 2.1s5.4-.9 5.4-2.1V3.6" />
        <path d="M2.6 8c0 1.2 2.4 2.1 5.4 2.1s5.4-.9 5.4-2.1" />
      </svg>
    ),
  },
  REMOTE,
  {
    /* A rack of two machines: what the services run on. */
    to: '/infrastructure',
    labelKey: 'nav.infrastructure',
    pillar: 'metrics',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <rect x="2" y="2.4" width="12" height="4.8" rx="1.2" />
        <rect x="2" y="8.8" width="12" height="4.8" rx="1.2" />
        <path d="M4.6 4.8h.01M4.6 11.2h.01M7 4.8h4.4M7 11.2h4.4" />
      </svg>
    ),
  },
  {
    to: '/dashboards',
    labelKey: 'nav.dashboards',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <rect x="1.8" y="2.2" width="5.6" height="5.2" rx="1" />
        <rect x="8.8" y="2.2" width="5.4" height="3" rx="1" />
        <rect x="1.8" y="8.8" width="5.6" height="5" rx="1" />
        <rect x="8.8" y="6.6" width="5.4" height="7.2" rx="1" />
      </svg>
    ),
  },
]

/* Why it is doing that. Four readings of one system, and the log of what was
   changed to it — which is the first thing to check during a regression and
   used to sit eight links away from the traces it explains. */
const INVESTIGATE: Item[] = [
  {
    to: '/traces',
    labelKey: 'nav.traces',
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
    labelKey: 'nav.logs',
    pillar: 'logs',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M2.6 3.6h10.8M2.6 6.6h7.6M2.6 9.6h10.8M2.6 12.6h5.4" />
      </svg>
    ),
  },
  {
    to: '/metrics',
    labelKey: 'nav.metrics',
    pillar: 'metrics',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M1.8 12.4 5.4 7.6l3 2.6 5.8-6.6" />
        <path d="M1.8 14.2h12.4" />
      </svg>
    ),
  },
  {
    to: '/changes',
    labelKey: 'nav.changes',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M8 1.8v12.4" />
        <circle cx="8" cy="4.4" r="1.8" />
        <circle cx="8" cy="11.4" r="1.8" />
      </svg>
    ),
  },
]

/* What is wrong now, and what was promised. */
const RESPOND: Item[] = [
  {
    to: '/events',
    labelKey: 'nav.events',
    permission: 'telemetry:read',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M3 2.5v11" />
        <circle cx="3" cy="4.4" r="1.3" />
        <circle cx="3" cy="11.6" r="1.3" />
        <path d="M6 4.4h7.4M6 8h5.2M6 11.6h6.4" />
      </svg>
    ),
  },
  {
    to: '/alerts',
    labelKey: 'nav.alerts',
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
    labelKey: 'nav.incidents',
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
    labelKey: 'nav.slos',
    permission: 'slo:read',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M2 12.6A6.4 6.4 0 1 1 14 12.6" />
        <path d="M8 12.4 11.4 6" />
      </svg>
    ),
  },
  {
    to: '/report',
    labelKey: 'nav.report',
    permission: 'settings:read',
    icon: (
      /* A page with lines: the week, written down. */
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <rect x="3" y="1.5" width="10" height="13" rx="1.2" />
        <path d="M5.5 5h5M5.5 8h5M5.5 11h3" />
      </svg>
    ),
  },
]

/* The console's own furniture. */
const MANAGE: Item[] = [
  {
    to: '/setup',
    labelKey: 'nav.setup',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M8 1.6v3.2M8 11.2v3.2M1.6 8h3.2M11.2 8h3.2" />
        <circle cx="8" cy="8" r="3.1" />
      </svg>
    ),
  },
  {
    to: '/guide',
    labelKey: 'nav.guide',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M2.2 3.2h4.2c.9 0 1.6.7 1.6 1.6v8.4c0-.7-.7-1.3-1.6-1.3H2.2z" />
        <path d="M13.8 3.2H9.6c-.9 0-1.6.7-1.6 1.6v8.4c0-.7.7-1.3 1.6-1.3h4.2z" />
      </svg>
    ),
  },
  {
    to: '/admin',
    labelKey: 'nav.admin',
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

/* An application's services and the processes behind them: stacked layers. */
const APP_TIERS: Item = {
  to: '/tiers',
  labelKey: 'nav.tiers',
  icon: (
    <svg viewBox="0 0 16 16" aria-hidden="true">
      <path d="M8 1.8 14.2 5 8 8.2 1.8 5z" />
      <path d="M1.8 8 8 11.2 14.2 8M1.8 11 8 14.2 14.2 11" />
    </svg>
  ),
}

/* An application's sections that have no estate-wide entry of their own. */
const APP_ERRORS: Item = {
  to: '/errors',
  labelKey: 'nav.errors',
  icon: (
    <svg viewBox="0 0 16 16" aria-hidden="true">
      <path d="M8 1.8 14.6 13.6H1.4z" />
      <path d="M8 6.2v3.6M8 11.6h.01" />
    </svg>
  ),
}

const APP_PERFORMANCE: Item = {
  to: '/performance',
  labelKey: 'nav.performance',
  icon: (
    <svg viewBox="0 0 16 16" aria-hidden="true">
      <path d="M1.8 12.6 5.4 8l3 2.6 5.8-6.8" />
      <path d="M1.8 14.2h12.4" />
    </svg>
  ),
}

/* An application's own map, drawn as the old estate-wide one was. */
const APP_MAP: Item = {
  to: '/map',
  labelKey: 'nav.appMap',
    icon: (
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M4.6 5.6L11 3.4M4.9 8.6l6.1 3.2M12 5.4v5" />
        <circle cx="3.2" cy="4.6" r="2" />
        <circle cx="12.6" cy="3.2" r="1.7" />
        <circle cx="12.6" cy="12.6" r="1.7" />
        <circle cx="3.2" cy="9.6" r="2" />
      </svg>
    ),
}

const ALL_ITEMS = [...WATCH, ...INVESTIGATE, ...RESPOND, ...MANAGE]
function navItem(to: string): Item {
  const found = ALL_ITEMS.find((candidate) => candidate.to === to)
  if (!found) throw new Error(`no navigation item for ${to}`)
  return found
}

/*
 * The sections, in the classic APM Controller's order: each is a tab in the
 * header and, while it is open, the rail's one group. Settings has no tab: the
 * header's gear and help icons open it.
 */
function section(id: string, labelKey: string, paths: string[], tab = true): Group {
  return { id, labelKey, items: paths.map(navItem), tab }
}

/** Exported for the test, which asserts against the real rail rather than a
 *  fixture that can drift away from it. */
export const NAV_GROUPS: Group[] = [
  section('applications', 'nav.applications', ['/applications', '/services', '/transactions']),
  section('databases', 'nav.databases', ['/databases', '/backends']),
  section('servers', 'nav.servers', ['/infrastructure']),
  section('analytics', 'nav.analytics', ['/traces', '/logs', '/metrics', '/changes']),
  section('dashboards', 'nav.dashboardsReports', ['/dashboards', '/report']),
  section('alerts', 'nav.alertRespond', ['/events', '/alerts', '/incidents', '/slos']),
  section('settings', 'nav.settings', ['/setup', '/admin', '/guide'], false),
]

/** The section a page belongs to. With an application picked every page is
 *  that application's; a page no section lists (a service, the home page)
 *  is the applications'. */
export function sectionOf(pathname: string, app: string): Group {
  const found = app
    ? undefined
    : NAV_GROUPS.find((group) => group.items.some((item) => pathname === item.to || pathname.startsWith(`${item.to}/`)))
  return found ?? NAV_GROUPS[0]!
}

/**
 * The rail: the open section's links, or the selected application's tree.
 *
 * With an application, the rail is its tree as a classic APM draws it: the
 * application's own views first, then Troubleshooting, Analyze and Alert &
 * Respond, all narrowed to it. Leaving it is a header tab away.
 */
export function navGroups(app: string, pathname = ''): Group[] {
  if (!app) {
    // The list of applications is full width in the Controller: it is the
    // one page with nothing to the left of it yet.
    if (pathname === '/' || pathname === '/applications') return []
    return [sectionOf(pathname, app)]
  }

  const unassigned = app === UNASSIGNED_APP
  const overview: Item = {
    ...navItem('/applications'),
    to: `/applications/${encodeURIComponent(app)}`,
    labelKey: 'nav.appDashboard',
    end: true,
    leaveOnRepeat: true,
  }
  // The Controller's order: the dashboard, what the application does, what it
  // runs on and what it calls; then the folded trees.
  const own = [
    // The unassigned services are a selection, not an application: there is
    // no overview page for them to open.
    ...(unassigned ? [] : [overview]),
    APP_MAP,
    navItem('/transactions'),
    // Its tiers stand in for the service list: the same services, with their
    // nodes beneath them.
    APP_TIERS,
    REMOTE,
    navItem('/databases'),
  ]
  return [
    unassigned ? { labelKey: 'nav.group.unassigned', items: own } : { label: app, items: own },
    {
      labelKey: 'nav.group.troubleshoot',
      fold: 'open',
      items: [{ ...APP_PERFORMANCE, labelKey: 'nav.slowTransactions' }, APP_ERRORS, navItem('/traces')],
    },
    // The estate's event stream, narrowed to the application: deploys,
    // alerts, incidents and anomalies on one list.
    { items: [navItem('/events')] },
    { labelKey: 'nav.group.analyze', fold: 'closed', items: ['/logs', '/metrics', '/changes'].map(navItem) },
    { labelKey: 'nav.alertRespond', fold: 'closed', items: ['/alerts', '/slos'].map(navItem) },
  ]
}

/** Whether a folding group starts open: as asked, or because the page on the
 *  screen is one of its links — a folded heading must not hide where you are. */
export function startsOpen(group: Group, pathname: string): boolean {
  return group.fold !== 'closed' || group.items.some((item) => pathname === item.to || pathname.startsWith(`${item.to}/`))
}

/** Where a click on an already-open link goes instead, or null to follow it. */
export function repeatTarget(target: Item, pathname: string, search: string): { pathname: string; search: string } | null {
  return target.leaveOnRepeat && pathname === target.to ? appTarget('', search) : null
}

/**
 * The groups this principal can actually reach: the links they cannot are
 * dropped, and a group emptied by that goes with them.
 *
 * Pure and exported, because the two rules in it are what is worth a test — an
 * editor has no admin screens, and an instance that stores no profiles must
 * not offer a link whose route is not even registered.
 */
export function visibleGroups(
  groups: Group[],
  can: (permission: string) => boolean,
  // An API that does not report its pillars is an older one, and every pillar
  // is assumed on: hiding a working view is worse than offering one that turns
  // out to be empty.
  pillars: Partial<Record<'logs' | 'metrics', boolean>> | undefined,
): Group[] {
  return groups
    .map((group) => ({
      ...group,
      items: group.items.filter(
        (item) =>
          (!item.permission || can(item.permission)) &&
          (!item.pillar || !pillars || pillars[item.pillar]),
      ),
    }))
    .filter((group) => group.items.length > 0)
}

const RAIL_KEY = 'helios.rail'

/** Whether the rail is folded down to its icons, remembered per browser. The
 *  storage can be missing or refuse (a private window, a locked-down kiosk),
 *  and the rail then simply opens unfolded. */
function useRailCollapsed(hidden: boolean): [boolean, () => void] {
  const [collapsed, setCollapsed] = useState(() => {
    try {
      return window.localStorage.getItem(RAIL_KEY) === 'collapsed'
    } catch {
      return false
    }
  })

  const toggle = useCallback(() => setCollapsed((value) => !value), [])

  useEffect(() => {
    document.documentElement.dataset.rail = hidden ? 'none' : collapsed ? 'collapsed' : 'open'
    try {
      window.localStorage.setItem(RAIL_KEY, collapsed ? 'collapsed' : 'open')
    } catch {
      // Remembering is a convenience; the rail works without it.
    }
  }, [collapsed, hidden])

  // `[` folds and unfolds it, as in most editors — but never while typing.
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== '[' || event.metaKey || event.ctrlKey || event.altKey) return
      const target = event.target
      if (target instanceof Element && target.closest('input, textarea, [contenteditable="true"], [role="combobox"]')) return
      toggle()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [toggle])

  return [collapsed, toggle]
}

export function Sidebar() {
  const t = useT()
  const { pathname, search } = useLocation()
  const navigate = useNavigate()
  const { can } = useAuth()
  const { health, app } = useQueryState()
  const groups = visibleGroups(navGroups(app, pathname), can, health.data?.pillars)
  const [collapsed, toggle] = useRailCollapsed(groups.length === 0)
  // What the reader folded or unfolded, by heading; the rest start as startsOpen says.
  const [folds, setFolds] = useState<Record<string, boolean>>({})

  if (groups.length === 0) return null

  return (
    <nav className={collapsed ? 'sidebar is-collapsed' : 'sidebar'} aria-label={t('shell.sectionNav')}>
      <div className="nav-groups">
        {groups.map((group, index) => {
          const key = group.labelKey ?? group.label ?? `group-${index}`
          const open = folds[key] ?? startsOpen(group, pathname)
          return (
          <section className={group.fold && !open ? 'nav-group is-folded' : 'nav-group'} key={key}>
            {group.fold ? (
              <h2 className="nav-group-title">
                <button
                  type="button"
                  className="nav-fold"
                  aria-expanded={open}
                  onClick={() => setFolds((value) => ({ ...value, [key]: !open }))}
                >
                  <span className="nav-fold-mark" aria-hidden="true">{open ? '▾' : '▸'}</span>
                  {t(group.labelKey!)}
                </button>
              </h2>
            ) : (group.labelKey || group.label) && (
              <h2 className="nav-group-title">{group.labelKey ? t(group.labelKey) : group.label}</h2>
            )}
            {/* The list carries the heading's words as its own name too: a
                reader asked for what is in this rail should hear named lists
                rather than one list and three decorative words above it. */}
            <ul className="nav-list" aria-label={group.labelKey ? t(group.labelKey) : group.label}>
              {group.items.map((item) => (
                <li key={item.to}>
                  <NavLink
                    to={{ pathname: item.to, search }}
                    end={item.end}
                    onClick={(event) => {
                      const back = repeatTarget(item, pathname, search)
                      if (!back) return
                      event.preventDefault()
                      navigate(back)
                    }}
                    // Folded, the label is gone from the screen; the title is
                    // what a pointer gets, and the accessible name stays the
                    // text inside, which is only visually hidden.
                    title={collapsed ? t(item.labelKey) : undefined}
                    className={({ isActive }) =>
                      isActive ? 'nav-item nav-item-active' : 'nav-item'
                    }
                  >
                    <span className="nav-icon">{item.icon}</span>
                    <span className="nav-label">{t(item.labelKey)}</span>
                  </NavLink>
                </li>
              ))}
            </ul>
          </section>
          )
        })}
      </div>

      <div className="nav-footer">
        <p className="nav-note">{t('nav.note')}</p>
        <button
          type="button"
          className="rail-toggle"
          onClick={toggle}
          aria-pressed={collapsed}
          aria-label={collapsed ? t('shell.rail.expand') : t('shell.rail.collapse')}
          title={`${collapsed ? t('shell.rail.expand') : t('shell.rail.collapse')} ( [ )`}
        >
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <rect x="1.5" y="2.5" width="13" height="11" rx="2.5" />
            <path d="M6 2.8v10.4" />
            <path d={collapsed ? 'M9 6.2l1.8 1.8L9 9.8' : 'M11 6.2L9.2 8l1.8 1.8'} />
          </svg>
          <span className="nav-label">{collapsed ? t('shell.rail.expand') : t('shell.rail.collapse')}</span>
        </button>
      </div>
    </nav>
  )
}
