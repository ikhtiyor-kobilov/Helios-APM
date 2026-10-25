import { Link, useLocation, useNavigate } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { useQueryState } from '../state/query'
import { withoutApp } from '../lib/app'
import { isAbsolute } from '../lib/timeRange'
import { formatClock } from '../lib/format'
import { useT } from '../i18n/I18nProvider'
import { BrandMark } from './BrandMark'
import { NAV_GROUPS, sectionOf, visibleGroups } from './Sidebar'
import { SavedViews } from './SavedViews'
import { AccountMenu } from './AccountMenu'

/*
 * The Controller's header, as a classic APM draws it: the brand, one tab per
 * section, and on the right what is about the console rather than the page —
 * whether the numbers are live, saved views, help, settings and the account.
 *
 * A tab leaves the selected application, and the Applications tab clicked
 * while one is open goes back to the list of them: with a hundred
 * applications, switching is two clicks, never a hunt for "none".
 */
export function Header() {
  const t = useT()
  const navigate = useNavigate()
  const { pathname, search } = useLocation()
  const { principal, logout, can } = useAuth()
  const { app, services, health, live, range } = useQueryState()

  const open = sectionOf(pathname, app).id
  const tabs = visibleGroups(NAV_GROUPS, can, health.data?.pillars).filter((group) => group.tab)
  const away = withoutApp(search)

  const version = health.data?.version
  const reachable = health.error === null
  const fixed = isAbsolute(range)

  return (
    <header className="appbar">
      <Link className="brand" to={{ pathname: '/', search }} aria-label={t('shell.home')}>
        <BrandMark />
        <span className="brand-name">HELIOS</span>
      </Link>

      <nav className="appbar-tabs" aria-label={t('shell.primaryNav')}>
        {tabs.map((group) => (
          <Link
            key={group.id}
            className={group.id === open ? 'appbar-tab is-active' : 'appbar-tab'}
            aria-current={group.id === open ? 'page' : undefined}
            to={{ pathname: group.items[0]!.to, search: away }}
          >
            {t(group.labelKey!)}
          </Link>
        ))}
      </nav>

      <div className="topbar-right">
        {/* A wall display is only trustworthy if it can say it has stopped
            being live: one capsule holds the stream, the last load and the
            API, so "are these numbers current" is answered in one glance. */}
        <div
          className={reachable ? 'topbar-status' : 'topbar-status is-down'}
          title={
            reachable
              ? `${live.connected ? t('shell.live.title') : t('shell.live.off.title')}${version ? ` — ${version}` : ''}`
              : t('shell.api.unreachable')
          }
        >
          <span
            className={!reachable ? 'live-dot live-down' : live.connected ? 'live-dot live-on' : 'live-dot live-off'}
            role="img"
            aria-label={
              !reachable ? t('shell.api.unreachable') : live.connected ? t('shell.live.connected') : t('shell.live.disconnected')
            }
          />
          <span className="topbar-status-word">
            {!reachable ? t('shell.status.down') : fixed ? t('shell.status.fixed') : live.connected ? t('shell.status.live') : t('shell.status.polling')}
          </span>
          {services.updatedAt && (
            <span className="topbar-updated num" title={t('shell.updated')}>
              {formatClock(services.updatedAt)}
            </span>
          )}
        </div>

        <SavedViews />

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
