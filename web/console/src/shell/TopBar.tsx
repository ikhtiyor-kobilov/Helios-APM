import { useId } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'

import { useQueryState } from '../state/query'
import { useAuth } from '../auth/AuthProvider'
import { RANGE_PRESETS, REFRESH_OPTIONS } from '../lib/timeRange'
import { formatClock } from '../lib/format'
import { useI18n } from '../i18n/I18nProvider'
import { Select } from '../ui/Select'
import { SavedViews } from './SavedViews'
import { LOCALE_NAMES } from '../i18n/i18n'
import type { Locale } from '../i18n/i18n'

export function TopBar() {
  const { t, locale, setLocale, locales } = useI18n()
  /* Each control prints its name beside itself, so the control points at that
     text instead of carrying a second copy in an aria-label: a screen reader
     given both reads "Environment" and then "Environment combobox". */
  const labelID = useId()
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
        {/* Each of these is a Select rather than a <select>: the popup a native
            one opens is drawn by the desktop, so on Linux and Windows the four
            controls an operator uses most opened a white sheet over a dark
            console. See ui/Select.tsx. */}
        <div className="control">
          <span className="control-label" id={`${labelID}-env`}>
            {t('shell.environment')}
          </span>
          <Select
            label={t('shell.environment')}
            labelledBy={`${labelID}-env`}
            value={env}
            onChange={setEnv}
            disabled={environments.length === 0}
            empty={t('shell.environment.all')}
            options={[
              { value: '', label: t('shell.environment.all') },
              ...environments.map((name) => ({ value: name, label: name })),
            ]}
          />
        </div>

        <div className="control">
          <span className="control-label" id={`${labelID}-window`}>
            {t('shell.window')}
          </span>
          <Select
            label={t('shell.window')}
            labelledBy={`${labelID}-window`}
            value={range.id}
            onChange={setRangeId}
            options={RANGE_PRESETS.map((preset) => ({
              value: preset.id,
              label: preset.label,
              // The bucket width is what decides whether a two-minute spike is
              // a spike or an average, and it is not otherwise anywhere on the
              // screen.
              hint: `${preset.step} buckets`,
            }))}
          />
        </div>

        <div className="control">
          <span className="control-label" id={`${labelID}-refresh`}>
            {t('shell.refresh')}
          </span>
          <Select
            label={t('shell.refresh')}
            labelledBy={`${labelID}-refresh`}
            value={refresh.id}
            onChange={setRefreshId}
            options={REFRESH_OPTIONS.map((option) => ({ value: option.id, label: option.label }))}
          />
        </div>

        {/* The language sits with the window and the environment because it is
            the same kind of control: it changes how everything on every page
            reads, not what this page is showing. */}
        <div className="control">
          <span className="control-label" id={`${labelID}-locale`}>
            {t('shell.language')}
          </span>
          <Select
            label={t('shell.language')}
            labelledBy={`${labelID}-locale`}
            value={locale}
            onChange={(next) => setLocale(next as Locale)}
            options={locales.map((code) => ({ value: code, label: LOCALE_NAMES[code] }))}
          />
        </div>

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
