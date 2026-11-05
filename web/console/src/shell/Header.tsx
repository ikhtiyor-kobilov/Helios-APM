import { Link, useLocation, useNavigate } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { useQueryState } from '../state/query'
import { withoutApp } from '../lib/app'
import { isAbsolute } from '../lib/timeRange'
import { formatClock } from '../lib/format'
import { useI18n } from '../i18n/I18nProvider'
import { NAV_GROUPS, visibleGroups } from './Sidebar'
import { SavedViews } from './SavedViews'
import { AccountMenu } from './AccountMenu'
import { withoutPages } from '../ui/Pager'
import { useWhatsNew } from '../whatsnew/WhatsNewProvider'
import '../whatsnew/whatsNew.css'

/*
 * The sections, in the classic APM Controller's order. Settings has no tab:
 * the header's gear and help icons open it.
 */
const SECTIONS = [
  { id: 'applications', labelKey: 'nav.applications', paths: ['/applications', '/services', '/transactions'] },
  { id: 'databases', labelKey: 'nav.databases', paths: ['/databases', '/backends'] },
  { id: 'servers', labelKey: 'nav.servers', paths: ['/infrastructure'] },
  { id: 'analytics', labelKey: 'nav.analytics', paths: ['/traces', '/logs', '/metrics', '/changes'] },
  { id: 'dashboards', labelKey: 'nav.dashboardsReports', paths: ['/dashboards', '/report'] },
  { id: 'alerts', labelKey: 'nav.alertRespond', paths: ['/events', '/alerts', '/incidents', '/slos'] },
  { id: 'settings', labelKey: 'nav.settings', paths: ['/setup', '/admin', '/guide', '/glossary', '/whats-new', '/account'], tab: false },
]

/** The section a page belongs to. With an application picked every page is
 *  that application's; a page no section lists (a service, the home page)
 *  is the applications'. */
export function sectionOf(pathname: string, app: string): string {
  const found = app ? undefined : SECTIONS.find((section) => section.paths.some((to) => pathname === to || pathname.startsWith(`${to}/`)))
  return (found ?? SECTIONS[0]!).id
}

/*
 * The Controller's header, as a classic APM draws it: one tab per
 * section, and on the right what is about the console rather than the page —
 * whether the numbers are live, saved views, help, settings and the account.
 *
 * A tab leaves the selected application, and the Applications tab clicked
 * while one is open goes back to the list of them: with a hundred
 * applications, switching is two clicks, never a hunt for "none".
 */
export function Header({ menuOpen, onMenu }: { menuOpen: boolean; onMenu: () => void }) {
  const { t, tn } = useI18n()
  const { unseen } = useWhatsNew()
  const navigate = useNavigate()
  const { pathname, search } = useLocation()
  const { principal, logout, can } = useAuth()
  const { app, services, health, live, range } = useQueryState()

  const open = sectionOf(pathname, app)
  // A tab opens its first link this principal can reach, and goes when none.
  const reachable = new Set(visibleGroups(NAV_GROUPS, can, health.data?.pillars).flatMap((group) => group.items.map((item) => item.to)))
  const tabs = SECTIONS.filter((section) => section.tab !== false)
    .map((section) => ({ ...section, to: section.paths.find((to) => reachable.has(to)) }))
    .filter((section) => section.to)
  const away = withoutPages(withoutApp(search))

  const version = health.data?.version
  const up = health.error === null
  const fixed = isAbsolute(range)

  return (
    <header className="appbar">
      {/* Only drawn on a phone, where the rail is a drawer rather than a
          column: the one way to the links the tabs do not carry. */}
      <button
        type="button"
        className="appbar-icon appbar-menu"
        aria-expanded={menuOpen}
        aria-controls="primary-nav"
        aria-label={menuOpen ? t('shell.menu.close') : t('shell.menu.open')}
        onClick={onMenu}
      >
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <path d={menuOpen ? 'M3.5 3.5l9 9M12.5 3.5l-9 9' : 'M2.5 4.5h11M2.5 8h11M2.5 11.5h11'} />
        </svg>
      </button>

      <nav className="appbar-tabs" aria-label={t('shell.sectionNav')}>
        {tabs.map((section) => (
          <Link
            key={section.id}
            className={section.id === open ? 'appbar-tab is-active' : 'appbar-tab'}
            aria-current={section.id === open ? 'page' : undefined}
            to={{ pathname: section.to, search: away }}
          >
            {t(section.labelKey)}
          </Link>
        ))}
      </nav>

      <div className="topbar-right">
        {/* A wall display is only trustworthy if it can say it has stopped
            being live: one capsule holds the stream, the last load and the
            API, so "are these numbers current" is answered in one glance. */}
        <div
          className={up ? 'topbar-status' : 'topbar-status is-down'}
          title={
            up
              ? `${live.connected ? t('shell.live.title') : t('shell.live.off.title')}${version ? ` — ${version}` : ''}`
              : t('shell.api.unreachable')
          }
        >
          <span
            className={!up ? 'live-dot live-down' : live.connected ? 'live-dot live-on' : 'live-dot live-off'}
            role="img"
            aria-label={
              !up ? t('shell.api.unreachable') : live.connected ? t('shell.live.connected') : t('shell.live.disconnected')
            }
          />
          <span className="topbar-status-word">
            {!up ? t('shell.status.down') : fixed ? t('shell.status.fixed') : live.connected ? t('shell.status.live') : t('shell.status.polling')}
          </span>
          {services.updatedAt && (
            <span className="topbar-updated num" title={t('shell.updated')}>
              {formatClock(services.updatedAt)}
            </span>
          )}
        </div>

        <SavedViews />

        <Link
          className={pathname === '/whats-new' ? 'appbar-icon appbar-bell is-active' : 'appbar-icon appbar-bell'}
          to={{ pathname: '/whats-new', search: away }}
          aria-label={unseen.length > 0 ? tn('whatsnew.bell', unseen.length) : t('whatsnew.title')}
          title={t('whatsnew.title')}
        >
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <path d="M4 11.5V7.2a4 4 0 0 1 8 0v4.3l1.2 1.3H2.8L4 11.5zM6.6 14.4a1.5 1.5 0 0 0 2.8 0" />
          </svg>
          {unseen.length > 0 && <span className="appbar-bell__dot" aria-hidden="true" />}
        </Link>
        <Link className="appbar-icon" to={{ pathname: '/guide', search: away }} aria-label={t('nav.guide')} title={t('nav.guide')}>
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <circle cx="8" cy="8" r="6.4" />
            <path d="M6.2 6.2a1.9 1.9 0 1 1 2.6 1.8c-.5.2-.8.6-.8 1.1v.5M8 11.6v.1" />
          </svg>
        </Link>
        <Link
          className={open === 'settings' ? 'appbar-icon is-active' : 'appbar-icon'}
          to={{ pathname: '/setup', search: away }}
          aria-label={t('nav.settings')}
          title={t('nav.settings')}
        >
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <circle cx="8" cy="8" r="2.2" />
            <path d="M8 1.6v2M8 12.4v2M1.6 8h2M12.4 8h2M3.5 3.5l1.4 1.4M11.1 11.1l1.4 1.4M3.5 12.5l1.4-1.4M11.1 4.9l1.4-1.4" />
          </svg>
        </Link>

        <AccountMenu
          principal={principal}
          version={version}
          onSignOut={() => {
            void logout().then(() => navigate('/login', { replace: true }))
          }}
        />
      </div>
    </header>
  )
}
