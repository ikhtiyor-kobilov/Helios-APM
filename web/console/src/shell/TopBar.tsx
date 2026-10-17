import { useEffect, useId } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { useQueryState } from '../state/query'
import { useAuth } from '../auth/AuthProvider'
import { getApplications } from '../lib/api'
import { UNASSIGNED_APP, appTarget, isStaleApp } from '../lib/app'
import { useResource } from '../hooks/useResource'
import { REFRESH_OPTIONS, isAbsolute, resolveRange } from '../lib/timeRange'
import { formatClock } from '../lib/format'
import { useI18n } from '../i18n/I18nProvider'
import { Select } from '../ui/Select'
import { SavedViews } from './SavedViews'
import { AccountMenu } from './AccountMenu'
import { TimeRangePicker } from './TimeRangePicker'

/*
 * What is on the screen, and nothing else.
 *
 * This bar carried thirteen things and at 1440 the refresh button was already
 * wrapping onto a second line. The five that are not about the current view —
 * the language, the build, the email, the role and the way out — moved into
 * the account menu at the end of it. What is left answers one question: what
 * am I looking at, and are the numbers still arriving.
 */

export function TopBar() {
  const { t } = useI18n()
  /* Each control prints its name beside itself, so the control points at that
     text instead of carrying a second copy in an aria-label: a screen reader
     given both reads "Environment" and then "Environment combobox". */
  const labelID = useId()
  const navigate = useNavigate()
  const { principal, logout } = useAuth()
  const { env, app, refresh, setEnv, setApp, setRefreshId, environments, services, health, live, range } = useQueryState()
  const { search } = useLocation()

  // The picker lists every application whatever is selected, so it asks
  // without ?app=: the window and the environment decide what exists.
  const applications = useResource(
    (signal) => getApplications({ ...resolveRange(range), ...(env ? { env } : {}) }, signal),
    [range.id, env],
  )
  // A selection nothing answers to would turn every page into a 404 with a
  // picker that cannot show it; drop it once the current list is in.
  const settled = applications.data && !applications.loading && !applications.refreshing
  useEffect(() => {
    const known = applications.data
    if (!settled || !known) return
    if (isStaleApp(app, { applications: known.applications ?? [], unassigned: known.unassigned ?? [] })) setApp('')
  }, [settled, applications.data, app, setApp])

  const appOptions = [
    { value: '', label: t('shell.app.none') },
    ...(applications.data?.applications ?? []).map((a) => ({ value: a.name, label: a.name })),
    ...((applications.data?.unassigned ?? []).length > 0 || app === UNASSIGNED_APP
      ? [{ value: UNASSIGNED_APP, label: t('shell.app.unassigned') }]
      : []),
  ]

  const version = health.data?.version
  const reachable = health.error === null
  // A fixed window in the past does not move, so polling it is a request a
  // minute for an answer that cannot change; the interval is shown as off.
  const fixed = isAbsolute(range)

  return (
    <header className="topbar">
      <div className="topbar-controls">
        {/* The window first: it is the one control every number on the page
            depends on, and the one changed most during an incident. */}
        <TimeRangePicker />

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

        {/* The application is a place, not only a filter: picking one opens it,
            and picking none goes back to the list of them. */}
        <div className="control">
          <span className="control-label" id={`${labelID}-app`}>
            {t('shell.app')}
          </span>
          <Select
            label={t('shell.app')}
            labelledBy={`${labelID}-app`}
            value={app}
            onChange={(next) => navigate(appTarget(next, search))}
            disabled={applications.data === null && !app}
            empty={t('shell.app.none')}
            options={appOptions}
          />
        </div>

        <div className="control control-refresh">
          <button
            type="button"
            className={services.refreshing ? 'refresh-now is-spinning' : 'refresh-now'}
            onClick={services.reload}
            disabled={services.refreshing}
            aria-label={services.refreshing ? t('shell.refreshing') : t('shell.refreshNow')}
            title={t('shell.refreshNow')}
          >
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <path d="M13.2 6.4A5.4 5.4 0 0 0 3.4 4.6M2.8 9.6a5.4 5.4 0 0 0 9.8 1.8" />
              <path d="M3.2 1.8v3h3M12.8 14.2v-3h-3" />
            </svg>
          </button>
          <span className="visually-hidden" id={`${labelID}-refresh`}>
            {t('shell.refresh')}
          </span>
          <Select
            label={t('shell.refresh')}
            labelledBy={`${labelID}-refresh`}
            value={fixed ? 'off' : refresh.id}
            onChange={setRefreshId}
            disabled={fixed}
            options={REFRESH_OPTIONS.map((option) => ({
              value: option.id,
              label: option.id === 'off' ? t('shell.refresh.off') : option.label,
            }))}
          />
        </div>
      </div>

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
