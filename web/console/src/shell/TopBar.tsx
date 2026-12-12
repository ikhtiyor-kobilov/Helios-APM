import { useEffect, useId, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { useQueryState } from '../state/query'
import { getApplications } from '../lib/api'
import { UNASSIGNED_APP, appTarget, isStaleApp } from '../lib/app'
import { useResource } from '../hooks/useResource'
import { REFRESH_OPTIONS, isAbsolute, resolveRange } from '../lib/timeRange'
import { useI18n } from '../i18n/I18nProvider'
import { Select } from '../ui/Select'
import { TimeRangePicker } from './TimeRangePicker'
import { ShareMoment } from './ShareMoment'
import { TimeScrubber, scrubSpan } from './TimeScrubber'

/*
 * What is on the screen: the window, the environment, the application and the
 * refresh — the four things every number on the page depends on. Everything
 * about the console rather than the page lives in the header (shell/Header).
 */

export function TopBar() {
  const { t } = useI18n()
  /* Each control prints its name beside itself, so the control points at that
     text instead of carrying a second copy in an aria-label: a screen reader
     given both reads "Environment" and then "Environment combobox". */
  const labelID = useId()
  const navigate = useNavigate()
  const { env, app, refresh, setEnv, setApp, setRefreshId, environments, services, range } = useQueryState()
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

  // A fixed window in the past does not move, so polling it is a request a
  // minute for an answer that cannot change; the interval is shown as off.
  const fixed = isAbsolute(range)
  const [rewind, setRewind] = useState(false)
  const canRewind = scrubSpan(range.seconds) !== null

  return (
    <div className={rewind && canRewind ? 'topbar has-rewind' : 'topbar'}>
      <div className="topbar-controls">
        {/* The window first: it is the one control every number on the page
            depends on, and the one changed most during an incident. */}
        <TimeRangePicker />
        <button
          type="button"
          className="range-step rewind-toggle"
          aria-pressed={rewind && canRewind}
          disabled={!canRewind}
          onClick={() => setRewind((on) => !on)}
          aria-label={t('shell.rewind')}
          title={t('shell.rewind')}
        >
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <path d="M7.5 4L3 8l4.5 4M13 4L8.5 8l4.5 4" />
          </svg>
        </button>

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

        {/* Beside the window it pins: the link is the window, made fixed. */}
        <ShareMoment />
      </div>
      {rewind && canRewind && <TimeScrubber />}

    </div>
  )
}
