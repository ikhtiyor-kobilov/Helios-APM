import { useId, useState } from 'react'

import { useQueryState } from '../state/query'
import { REFRESH_OPTIONS, isAbsolute } from '../lib/timeRange'
import { useI18n } from '../i18n/I18nProvider'
import { Select } from '../ui/Select'
import { Sheet } from '../ui/Sheet'
import { TimeRangePicker } from './TimeRangePicker'
import { ShareMoment } from './ShareMoment'
import { TimeScrubber, scrubSpan } from './TimeScrubber'

/*
 * What is on the screen: the window, the environment and the refresh — what
 * every number on the page depends on. The application is the rail's title
 * now (shell/AppSwitch), beside the links it scopes. Everything
 * about the console rather than the page lives in the header (shell/Header).
 */

/** The window, the environment and the refresh, as one capsule. Drawn once in
 *  the header and once in the phone's sheet; each copy names its own labels. */
function ContextControls() {
  const { t } = useI18n()
  /* Each control prints its name beside itself, so the control points at that
     text instead of carrying a second copy in an aria-label: a screen reader
     given both reads "Environment" and then "Environment combobox". */
  const labelID = useId()
  const { env, refresh, setEnv, setRefreshId, environments, services, range } = useQueryState()

  // A fixed window in the past does not move, so polling it is a request a
  // minute for an answer that cannot change; the interval is shown as off.
  const fixed = isAbsolute(range)

  return (
    <>
      {/* The window first: it is the one control every number on the page
          depends on, and the one changed most during an incident. */}
      <TimeRangePicker />
      <span className="capsule-sep" aria-hidden="true" />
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
      <span className="capsule-sep" aria-hidden="true" />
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
    </>
  )
}

/** What the capsule says folded into one line on a phone: "prod · Last hour · 30s". */
export function contextSummary(env: string, rangeLabel: string, refreshLabel: string, allEnvironments: string): string {
  return [env || allEnvironments, rangeLabel, refreshLabel].join(' · ')
}

export function TopBar() {
  const { t } = useI18n()
  const { env, refresh, range } = useQueryState()
  const [rewind, setRewind] = useState(false)
  const [sheet, setSheet] = useState(false)
  const canRewind = scrubSpan(range.seconds) !== null
  const refreshLabel = isAbsolute(range) || refresh.id === 'off' ? t('shell.refresh.off') : refresh.label

  return (
    <div className="topbar">
      <div className="topbar-controls">
        {/* Three controls read as one sentence — this window, in this
            environment, refreshed this often — so they share one frame. */}
        <div className="context-capsule">
          <ContextControls />
        </div>
        {/* A phone has no room for the capsule: one line says what it holds,
            and the controls open in a sheet. */}
        <button
          type="button"
          className="context-summary"
          aria-haspopup="dialog"
          aria-label={t('shell.context.open')}
          onClick={() => setSheet(true)}
        >
          <svg viewBox="0 0 16 16" aria-hidden="true">
            <circle cx="8" cy="8" r="6.2" />
            <path d="M8 4.6V8l2.4 1.6" />
          </svg>
          <span>{contextSummary(env, range.label, refreshLabel, t('shell.environment.all'))}</span>
        </button>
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

        {/* Beside the window it pins: the link is the window, made fixed. */}
        <ShareMoment />
      </div>
      {rewind && canRewind && <TimeScrubber />}
      {sheet && (
        <Sheet title={t('shell.context')} onClose={() => setSheet(false)}>
          <div className="context-sheet">
            <ContextControls />
          </div>
        </Sheet>
      )}
    </div>
  )
}
