import type { ReactNode } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { useQueryState } from '../state/query'
import { withoutApp } from '../lib/app'
import { formatClock } from '../lib/format'
import { isAbsolute } from '../lib/timeRange'
import { livePreset } from './TimeScrubber'
import { useI18n } from '../i18n/I18nProvider'
import { AccountMenu } from './AccountMenu'
import { withoutPages } from '../ui/Pager'
import { useWhatsNew } from '../whatsnew/WhatsNewProvider'
import '../whatsnew/whatsNew.css'

/*
 * The parts of the console, by the pages in each. The header draws no tab for
 * them any more; the settings icon reads it to light up on its own pages.
 */
const SECTIONS = [
  { id: 'applications', paths: ['/applications', '/services', '/transactions'] },
  { id: 'databases', paths: ['/databases'] },
  { id: 'servers', paths: ['/infrastructure', '/resources'] },
  { id: 'analytics', paths: ['/traces', '/logs', '/changes'] },
  { id: 'alerts', paths: ['/events', '/alerts', '/incidents'] },
  { id: 'settings', paths: ['/setup', '/admin', '/guide', '/glossary', '/whats-new', '/account'] },
]

/** The section a page belongs to. With an application picked every page is
 *  that application's; a page no section lists (a service, the home page)
 *  is the applications'. */
export function sectionOf(pathname: string, app: string): string {
  const found = app ? undefined : SECTIONS.find((section) => section.paths.some((to) => pathname === to || pathname.startsWith(`${to}/`)))
  return (found ?? SECTIONS[0]!).id
}

/*
 * The console's header: on the left the controls every page is read through
 * (the window, the environment, the application, the refresh), on the right
 * what is about the console rather than the page — whether the numbers are
 * live, help, settings and the account.
 *
 * It carries no section tabs. The rail is the one way between pages: a second
 * row of links over it named the same places twice (Servers here,
 * Infrastructure there) and left a reader asking which of the two to press.
 */
export function Header({ menuOpen, onMenu, children }: { menuOpen: boolean; onMenu: () => void; children?: ReactNode }) {
  const { t, tn } = useI18n()
  const { unseen } = useWhatsNew()
  const navigate = useNavigate()
  const { pathname, search } = useLocation()
  const { principal, logout } = useAuth()
  const { app, services, health, range, setRangeId } = useQueryState()

  const open = sectionOf(pathname, app)
  const away = withoutPages(withoutApp(search))

  const version = health.data?.version
  const up = health.error === null
  // Reading a fixed window in the past looks exactly like reading now, and
  // mistaking one for the other is the costliest misreading during an
  // incident. Only on the pages the window controls (they are the children).
  const past = Boolean(children) && isAbsolute(range)

  return (
    <header className={past ? 'appbar is-past' : 'appbar'}>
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

      <div className="appbar-controls">{children}</div>

      <div className="topbar-right">
        {past && (
          <div className="past-chip" role="status">
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <path d="M5.6 3.6v8.8M10.4 3.6v8.8" />
            </svg>
            <span className="past-chip-word">{t('shell.past')}</span>
            <button type="button" className="past-chip-live" onClick={() => setRangeId(livePreset(range.seconds))}>
              {t('shell.past.live')}
            </button>
          </div>
        )}
        {/* Nothing while all is well. The one thing worth saying up here is that
            the numbers have stopped being current. */}
        {!up && (
          <div className="topbar-status is-down" title={t('shell.api.unreachable')}>
            <span className="live-dot live-down" role="img" aria-label={t('shell.api.unreachable')} />
            <span className="topbar-status-word">{t('shell.status.down')}</span>
            {services.updatedAt && (
              <span className="topbar-updated num" title={t('shell.updated')}>
                {formatClock(services.updatedAt)}
              </span>
            )}
          </div>
        )}

        <Link className="appbar-icon" to={{ pathname: '/tv', search }} aria-label={t('tv.title')} title={t('tv.open.hint')}>
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <rect x="1.8" y="2.6" width="12.4" height="8.6" rx="1.4" />
            <path d="M5.6 13.6h4.8M8 11.2v2.4" />
          </svg>
        </Link>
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
