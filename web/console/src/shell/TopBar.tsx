import { Link, useLocation, useNavigate } from 'react-router'

import { useQueryState } from '../state/query'
import { useAuth } from '../auth/AuthProvider'
import { RANGE_PRESETS, REFRESH_OPTIONS } from '../lib/timeRange'
import { formatClock } from '../lib/format'
import { useI18n } from '../i18n/I18nProvider'
import { SavedViews } from './SavedViews'
import { LOCALE_NAMES } from '../i18n/i18n'
import type { Locale } from '../i18n/i18n'

export function TopBar() {
  const { t, locale, setLocale, locales } = useI18n()
  const { search } = useLocation()
  const navigate = useNavigate()
  const { principal, logout } = useAuth()
  const {
    range,
    env,
    refresh,
    setRangeId,
    setEnv,
    setRefreshId,
    environments,
    services,
    health,
    live,
  } = useQueryState()

  const version = health.data?.version
  const reachable = health.error === null

  return (
    <header className="topbar">
      <Link className="brand" to={{ pathname: '/', search }} aria-label="HELIOS home">
        <span className="brand-mark" aria-hidden="true" />
        <span className="brand-name">HELIOS</span>
      </Link>

      <div className="topbar-controls">
        <label className="control">
          <span className="control-label">{t('shell.environment')}</span>
          <select
            className="select"
            value={env}
            onChange={(event) => setEnv(event.target.value)}
            disabled={environments.length === 0}
          >
            <option value="">{t('shell.environment.all')}</option>
            {environments.map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </select>
        </label>

        <label className="control">
          <span className="control-label">{t('shell.window')}</span>
          <select
            className="select"
            value={range.id}
            onChange={(event) => setRangeId(event.target.value)}
          >
            {RANGE_PRESETS.map((preset) => (
              <option key={preset.id} value={preset.id}>
                {preset.label}
              </option>
            ))}
          </select>
        </label>

        <label className="control">
          <span className="control-label">{t('shell.refresh')}</span>
          <select
            className="select"
            value={refresh.id}
            onChange={(event) => setRefreshId(event.target.value)}
          >
            {REFRESH_OPTIONS.map((option) => (
              <option key={option.id} value={option.id}>
                {option.label}
              </option>
            ))}
          </select>
        </label>

        {/* The language sits with the window and the environment because it is
            the same kind of control: it changes how everything on every page
            reads, not what this page is showing. */}
        <label className="control">
          <span className="control-label">{t('shell.language')}</span>
          <select
            className="select"
            value={locale}
            onChange={(event) => setLocale(event.target.value as Locale)}
          >
            {locales.map((code) => (
              <option key={code} value={code}>
                {LOCALE_NAMES[code]}
              </option>
            ))}
          </select>
        </label>

        <button
          type="button"
          className="button"
          onClick={services.reload}
          disabled={services.refreshing}
        >
          {services.refreshing ? t('shell.refreshing') : t('shell.refreshNow')}
        </button>
      </div>

      <SavedViews />

      <div className="topbar-status">
        {/* A wall display is only trustworthy if it can say it has stopped
            being live: the dot is the difference between fresh numbers and
            numbers that stopped arriving an hour ago. */}
        <span
          className={live.connected ? 'live-dot live-on' : 'live-dot live-off'}
          title={
            live.connected
              ? 'Live: updates are pushed as they happen'
              : 'Not live: falling back to the refresh interval'
          }
          role="img"
          aria-label={live.connected ? t('shell.live.connected') : t('shell.live.disconnected')}
        />
        {services.updatedAt && (
          <span className="topbar-updated num" title={t('shell.updated')}>
            {formatClock(services.updatedAt)}
          </span>
        )}
        <span
          className={reachable ? 'api-dot api-ok' : 'api-dot api-down'}
          title={
            reachable
              ? `${t('shell.api.reachable')}${version ? ` — ${version}` : ''}`
              : t('shell.api.unreachable')
          }
          role="img"
          aria-label={reachable ? t('shell.api.reachable') : t('shell.api.unreachable')}
        />
        {version && <span className="topbar-version">{version}</span>}

        {principal && principal.auth_enabled && (
          <div className="topbar-user">
            <span className="topbar-email" title={principal.user.email}>
              {principal.user.display_name || principal.user.email}
            </span>
            <span className="role-badge">{principal.user.role}</span>
            <button
              type="button"
              className="button"
              onClick={() => {
                void logout().then(() => navigate('/login', { replace: true }))
              }}
            >
              {t('shell.signOut')}
            </button>
          </div>
        )}
      </div>
    </header>
  )
}
