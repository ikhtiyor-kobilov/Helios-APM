import { useEffect, useId } from 'react'
import type { CSSProperties } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { getApplications } from '../lib/api'
import { UNASSIGNED_APP, appTarget, isStaleApp } from '../lib/app'
import { HEALTH_VAR } from '../lib/health'
import { resolveRange } from '../lib/timeRange'
import { useResource } from '../hooks/useResource'
import { useQueryState } from '../state/query'
import { useI18n } from '../i18n/I18nProvider'
import { TX_LEVEL_HEALTH } from '../transactions/status'
import { Select } from '../ui/Select'

/*
 * The application, at the top of the rail it scopes. It was a picker in the
 * header, far from the links it changes, and the open application's name was
 * printed four times over one screen; here it is the rail's own title, with
 * how it is doing under it.
 */

/** Two letters for the mark, as the application cards draw them: the first
 *  and last words' initials when the name has words, so bugshop and
 *  bugshop-java are BU and BJ rather than two BUs side by side. */
export function appInitials(app: string): string {
  const words = app.split(/[^\p{L}\p{N}]+/u).filter(Boolean)
  if (words.length > 1) return (words[0]![0]! + words[words.length - 1]![0]!).toUpperCase()
  return (words[0] ?? '').slice(0, 2).toUpperCase() || '··'
}

export function AppSwitch() {
  const { t, tn } = useI18n()
  const labelID = useId()
  const navigate = useNavigate()
  const { search } = useLocation()
  const { env, app, setApp, range } = useQueryState()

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

  const list = applications.data?.applications ?? []
  const unassigned = applications.data?.unassigned ?? []
  const options = [
    { value: '', label: t('shell.app.none') },
    // An older API sends no status; the card must not take the rail down with it.
    ...list.map((a) => ({ value: a.name, label: a.name, ...(a.status ? { hint: t(`txs.level.${a.status.level}`) } : {}) })),
    ...(unassigned.length > 0 || app === UNASSIGNED_APP ? [{ value: UNASSIGNED_APP, label: t('shell.app.unassigned') }] : []),
  ]

  const current = list.find((a) => a.name === app)
  const level = current?.status?.level
  const health = level ? TX_LEVEL_HEALTH[level] : null
  const count = current ? (current.services ?? []).length : app === UNASSIGNED_APP ? unassigned.length : null
  const meta = !app
    ? applications.data && tn('apps.count', list.length)
    : // One fact fits the card's width: how it is doing, else how big it is.
      level
      ? t(`txs.level.${level}`)
      : count !== null && tn('shell.app.services', count)

  return (
    <div className="app-switch" title={app ? (app === UNASSIGNED_APP ? t('shell.app.unassigned') : app) : t('shell.app.none')}>
      <span
        className={`app-switch-mark${app ? '' : ' is-all'}`}
        style={health ? ({ '--dot': HEALTH_VAR[health] } as CSSProperties) : undefined}
        aria-hidden="true"
      >
        {app && app !== UNASSIGNED_APP ? appInitials(app) : '∗'}
      </span>
      <div className="app-switch-body">
        <span className="visually-hidden" id={labelID}>
          {t('shell.app')}
        </span>
        {/* The application is a place, not only a filter: picking one opens
            it, and picking none goes back to the list of them. */}
        <Select
          label={t('shell.app')}
          labelledBy={labelID}
          value={app}
          onChange={(next) => navigate(appTarget(next, search))}
          disabled={applications.data === null && !app}
          empty={t('shell.app.none')}
          options={options}
          className="app-switch-select"
        />
        {meta && <span className="app-switch-meta">{meta}</span>}
      </div>
    </div>
  )
}
