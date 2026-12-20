import { useCallback, useMemo, useState } from 'react'
import { GeneralBadge } from '../ui/GeneralBadge'
import type { FormEvent } from 'react'
import { Link } from 'react-router'

import {
  ApiError,
  acknowledgeAlert,
  createSilence,
  deleteSilence,
  getAlertCause,
  getAlerts,
  getSilences,
} from '../lib/api'
import type { Alert, RCAResult, Severity, Silence } from '../lib/api'
import { MaintenanceForm } from './MaintenanceForm'
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { useOptionalQueryState } from '../state/query'
import { useI18n, useT } from '../i18n/I18nProvider'
import { NameSearch, useFilteredPage } from '../ui/NameSearch'
import { useSort } from '../ui/useSort'
import { Pager } from '../ui/Pager'
import { useSay } from '../i18n/phrase'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { Select } from '../ui/Select'
import { useConfirm } from '../ui/Confirm'
import { formatClock, formatDuration, formatRelative, formatDecimal, formatSpan } from '../lib/format'
// The silence list is the same shape as every administration table, so it
// borrows those rules rather than growing a second table style.
import './admin/admin.css'
import './alerts.css'
import { severityLabel } from '../lib/severity'
import { ruleTitle } from '../lib/ruleTitle'

/*
 * What is firing, and what to do about it.
 *
 * The order of this page is the order of the questions an operator asks at
 * 03:00: what is broken, why, and how do I make it stop. So each alert carries
 * its acknowledgement and its silence inline — walking to another screen to
 * silence something is how a group chat fills with the same message.
 *
 * The cause shown here is the RCA snapshot frozen when the alert fired, not a
 * fresh analysis: by the time somebody opens this the telemetry has moved on,
 * and the question is what fired it.
 */

/** Phases worth ranking. `resolved` sinks to the bottom; it is history. */
const PHASE_RANK: Record<Alert['phase'], number> = {
  firing: 0,
  pending: 1,
  ok: 2,
  resolved: 3,
}

const SEVERITY_RANK: Record<Severity, number> = { critical: 0, warning: 1, info: 2 }

/** The quick silences. Anything longer is a decision, and a decision belongs in
 *  the silence form with a reason somebody will read next week. */
const QUICK_MINUTES = [60, 240, 1440]

const ALERTS_PER_PAGE = 25

export function Alerts() {
  const { t, tn } = useI18n()
  const { can } = useAuth()
  const [includeResolved, setIncludeResolved] = useState(false)
  const [error, setError] = useState<string | null>(null)

  // Optional: the page is also drawn outside the shell, where nothing is selected.
  const app = useOptionalQueryState()?.app ?? ''
  const alerts = useResource(
    (signal) => getAlerts(includeResolved, signal, app),
    [includeResolved, app],
    30_000,
  )
  const silences = useResource((signal) => getSilences(signal), [], 60_000)
  const [planning, setPlanning] = useState(false)

  const rows = useMemo(() => {
    const list = [...(alerts.data?.alerts ?? [])]
    list.sort(
      (a, b) =>
        PHASE_RANK[a.phase] - PHASE_RANK[b.phase] ||
        SEVERITY_RANK[a.severity] - SEVERITY_RANK[b.severity] ||
        Date.parse(a.since) - Date.parse(b.since),
    )
    return list
  }, [alerts.data])

  const { filtered, shown, page } = useFilteredPage(
    rows,
    (alert) => [alert.service, alert.operation, alert.rule, ruleTitle(t, alert.rule), alert.summary, alert.severity],
    ALERTS_PER_PAGE,
  )

  const firing = rows.filter((alert) => alert.phase === 'firing')
  const unacknowledged = firing.filter((alert) => !alert.acknowledged_at).length

  const reload = useCallback(() => {
    alerts.reload()
    silences.reload()
  }, [alerts, silences])

  return (
    <div className="alerts">
      <PageHeader
        title={t('alerts.title')}
        meta={
          <div className="alerts-meta">
            {/* Counted once the list has arrived: a "0 firing" drawn while it
                loads is a claim about the estate nobody has measured. */}
            {alerts.data && (
              <Pill title={t('alerts.firing.hint')}>
                {t('alerts.firing', { count: firing.length })}
              </Pill>
            )}
            {alerts.data && (
              <Pill title={t('alerts.unack.hint')}>
                {t('alerts.unack', { count: unacknowledged })}
              </Pill>
            )}
            {silences.data && (
              <Pill title={t('alerts.silences.hint')}>
                {tn('alerts.silences.count', (silences.data.silences ?? []).length)}
              </Pill>
            )}
            {alerts.updatedAt && (
              <span className="alerts-updated">
                {t('alerts.asOf', { time: formatClock(alerts.updatedAt) })}
              </span>
            )}
          </div>
        }
        actions={
          <>
            {rows.length > 0 && <NameSearch />}
            <label className="alerts-toggle">
              <input
                type="checkbox"
                checked={includeResolved}
                onChange={(event) => setIncludeResolved(event.target.checked)}
              />
              {t('incidents.includeResolved')}
            </label>
          </>
        }
      />

      {error && (
        <p className="alerts-error" role="alert">
          {error}
        </p>
      )}

      <Panel
        title={t('alerts.title')}
        subtitle={t('alerts.list.subtitle')}
      >
        {alerts.loading ? (
          <Spinner label={t('alerts.loading')} />
        ) : alerts.error ? (
          <ErrorState error={alerts.error} onRetry={alerts.reload} />
        ) : rows.length === 0 ? (
          <EmptyState
            title={t('alerts.empty.title')}
            hint={t('alerts.empty.hint')}
          />
        ) : filtered.length === 0 ? (
          <EmptyState title={t('list.filter.none')} />
        ) : (
          <>
            <ul className="alert-list">
              {shown.map((alert) => (
                <AlertCard
                  key={alert.fingerprint}
                  alert={alert}
                  canAck={can('alerts:ack')}
                  canSilence={can('alerts:write')}
                  onChanged={reload}
                  onError={setError}
                />
              ))}
            </ul>
            <Pager page={page} />
          </>
        )}
      </Panel>

      <Panel
        title={t('alerts.silences')}
        subtitle={t('alerts.silences.subtitle')}
        actions={
          can('alerts:write') && !planning ? (
            <button type="button" className="button" onClick={() => setPlanning(true)}>
              {t('maintenance.plan')}
            </button>
          ) : undefined
        }
      >
        {planning && (
          <MaintenanceForm
            onCancel={() => setPlanning(false)}
            onDone={() => {
              setPlanning(false)
              silences.reload()
            }}
          />
        )}
        {silences.loading ? (
          <Spinner label={t('alerts.silences.loading')} />
        ) : silences.error ? (
          <ErrorState error={silences.error} onRetry={silences.reload} />
        ) : (silences.data?.silences ?? []).length === 0 ? (
          <EmptyState title={t('alerts.silences.empty')} />
        ) : (
          <SilenceTable
            silences={silences.data?.silences ?? []}
            canLift={can('alerts:write')}
            onChanged={reload}
            onError={setError}
          />
        )}
      </Panel>
    </div>
  )
}

/* --- one alert ------------------------------------------------------------ */

function AlertCard({
  alert,
  canAck,
  canSilence,
  onChanged,
  onError,
}: {
  alert: Alert
  canAck: boolean
  canSilence: boolean
  onChanged: () => void
  onError: (message: string | null) => void
}) {
  const t = useT()
  const say = useSay()
  const [showCause, setShowCause] = useState(false)
  const [silencing, setSilencing] = useState(false)
  const [busy, setBusy] = useState(false)

  async function acknowledge() {
    setBusy(true)
    try {
      await acknowledgeAlert(alert.fingerprint)
      onError(null)
      onChanged()
    } catch (failure) {
      onError(failure instanceof ApiError ? failure.message : t('alerts.ackFailed'))
    } finally {
      setBusy(false)
    }
  }

  const target = [alert.service, alert.environment, alert.operation].filter(Boolean).join(' · ')

  return (
    <li className={`alert-card alert-${alert.phase} sev-${alert.severity}`}>
      <div className="alert-row">
        <div className="alert-identity">
          <span className={`alert-sev sev-${alert.severity}`}>{severityLabel(t, alert.severity)}</span>
          <span className="alert-phase">{alert.phase}</span>
          <Link
            className="alert-service"
            to={alert.scope === 'database' ? '/databases' : `/services/${encodeURIComponent(alert.service)}`}
          >
            {target}
          </Link>
          <GeneralBadge service={alert.service} />
        </div>
        <div className="alert-age" title={formatClock(alert.since)}>
          {alert.phase === 'firing' && alert.firing_since
            ? t('alerts.firingFor', { duration: formatDuration((Date.now() - Date.parse(alert.firing_since)) / 1000) })
            : formatRelative(alert.since)}
        </div>
      </div>

      {/* The summary carries the breaching value already, rendered by the
          evaluator in the metric's own unit. A bare `value` beside it would be
          nanoseconds masquerading as milliseconds. */}
      <p className="alert-summary">{say(alert.summary_phrase, alert.summary)}</p>
      <div className="alert-sub">
        <span className="alert-rule">{ruleTitle(t, alert.rule)}</span>
        {alert.acknowledged_by && (
          <span className="alert-ack" title={alert.acknowledged_at}>
            {t('alerts.acknowledgedBy', { who: alert.acknowledged_by })}
          </span>
        )}
        {alert.silenced && (
          // Firing and nobody told: the one state where the page has to explain
          // itself, or the next question is "why did nobody get a message".
          <span className="alert-silenced">
            {t('alerts.silencedBy', { who: alert.silenced })}
            {alert.silenced_reason ? ` — ${alert.silenced_reason}` : ''}
          </span>
        )}
      </div>

      <div className="alert-actions">
        {canAck && !alert.acknowledged_at && alert.phase === 'firing' && (
          <button type="button" className="button button-primary" disabled={busy} onClick={() => void acknowledge()}>
            {busy ? t('alerts.acknowledging') : t('alerts.acknowledge')}
          </button>
        )}
        <button type="button" className="button" onClick={() => setShowCause((open) => !open)}>
          {showCause ? t('alerts.hideWhy') : t('alerts.why')}
        </button>
        {canSilence && (
          <button type="button" className="button" onClick={() => setSilencing((open) => !open)}>
            {silencing ? t('incidents.cancel') : t('alerts.silence')}
          </button>
        )}
      </div>

      {silencing && (
        <SilenceForm
          alert={alert}
          onDone={() => {
            setSilencing(false)
            onChanged()
          }}
          onError={onError}
        />
      )}

      {showCause && <CausePanel fingerprint={alert.fingerprint} />}
    </li>
  )
}

/** The RCA snapshot. It is fetched only when asked for: an alerts page that
 *  loaded a cause per row would run a dozen analyses nobody reads. */
function CausePanel({ fingerprint }: { fingerprint: string }) {
  const t = useT()
  const say = useSay()
  const cause = useResource<RCAResult>((signal) => getAlertCause(fingerprint, signal), [fingerprint])

  if (cause.loading) return <Spinner label={t('alerts.cause.loading')} />
  if (cause.error) {
    return (
      <p className="alert-cause-empty">
        {t('alerts.cause.failed', { message: cause.error.message })}
      </p>
    )
  }
  const result = cause.data
  if (!result) return null
  // An alert that fired with nothing to analyse is stored as an empty snapshot,
  // and the endpoint answers `{}`. Saying so beats an empty box.
  if (!result.narrative && (result.causes ?? []).length === 0) {
    return <p className="alert-cause-empty">{t('alerts.cause.empty')}</p>
  }

  return (
    <div className="alert-cause">
      <p className="alert-narrative">{say(result.narrative_phrase, result.narrative)}</p>
      {(result.causes ?? []).length > 0 && (
        <ol className="alert-causes">
          {(result.causes ?? []).slice(0, 3).map((item, index) => (
            <li key={`${item.kind}-${item.service ?? ''}-${item.operation ?? ''}-${index}`}>
              <span className="num alert-score">{formatDecimal(item.score, 2)}</span>
              {say(item.summary_phrase, item.summary)}
            </li>
          ))}
        </ol>
      )}
      {(result.notes ?? []).map((note, index) => (
        <p key={note} className="alert-note">
          {say(result.note_phrases?.[index], note)}
        </p>
      ))}
    </div>
  )
}

function SilenceForm({
  alert,
  onDone,
  onError,
}: {
  alert: Alert
  onDone: () => void
  onError: (message: string | null) => void
}) {
  const t = useT()
  const [reason, setReason] = useState('')
  const [minutes, setMinutes] = useState(QUICK_MINUTES[0])
  const [scope, setScope] = useState<'rule' | 'service'>('rule')
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      await createSilence({
        reason,
        minutes,
        // Silencing the rule leaves every other rule on the service audible;
        // silencing the service is the deploy-window case and says so.
        ...(scope === 'rule' ? { rule_id: alert.rule_id } : { service: alert.service }),
      })
      onError(null)
      onDone()
    } catch (failure) {
      onError(failure instanceof ApiError ? failure.message : t('alerts.silence.failed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form data-guard className="alert-silence-form" onSubmit={(event) => void submit(event)}>
      <input
        required
        placeholder={t('alerts.silence.reason.placeholder')}
        aria-label={t('alerts.silence.reason')}
        value={reason}
        onChange={(event) => setReason(event.target.value)}
      />
      <Select
        label={t('alerts.silence.scope')}
        value={scope}
        onChange={(value) => setScope(value as 'rule' | 'service')}
        options={[
          { value: 'rule', label: t('alerts.silence.thisRule') },
          { value: 'service', label: t('alerts.silence.allOf', { service: alert.service }) },
        ]}
      />
      <Select
        label={t('alerts.silence.duration')}
        value={String(minutes)}
        onChange={(value) => setMinutes(Number(value))}
        options={QUICK_MINUTES.map((value) => ({
          value: String(value),
          label: formatSpan(value * 60),
        }))}
      />
      <button className="button button-primary" type="submit" disabled={busy}>
        {busy ? t('alerts.silencing') : t('alerts.silence')}
      </button>
    </form>
  )
}

/* --- silences ------------------------------------------------------------- */

function SilenceTable({
  silences,
  canLift,
  onChanged,
  onError,
}: {
  silences: Silence[]
  canLift: boolean
  onChanged: () => void
  onError: (message: string | null) => void
}) {
  const t = useT()
  const confirm = useConfirm()
  const { sorted, header } = useSort(silences, {
    reason: { compare: (a, b) => a.reason.localeCompare(b.reason) },
    author: { compare: (a, b) => a.author.localeCompare(b.author) },
    until: { compare: (a, b) => Date.parse(a.ends_at) - Date.parse(b.ends_at) },
  })

  async function lift(silence: Silence) {
    // Asked first: lifting lets every alert the silence held reach the
    // channels at once, and putting it back means writing it again.
    const yes = await confirm({
      title: t('alerts.lift.title', { reason: silence.reason }),
      body: t('alerts.lift.body'),
      confirmLabel: t('alerts.lift'),
    })
    if (!yes) return
    try {
      await deleteSilence(silence.id)
      onError(null)
      onChanged()
    } catch (failure) {
      onError(failure instanceof ApiError ? failure.message : t('alerts.silence.liftFailed'))
    }
  }

  return (
    <div className="table-scroll">
      <table className="admin-table">
        <thead>
          <tr>
            {header('reason', t('alerts.column.reason'))}
            <th scope="col">{t('alerts.column.matches')}</th>
            {header('author', t('alerts.column.author'))}
            {header('until', t('alerts.column.until'))}
            <th scope="col">
              <span className="visually-hidden">{t('alerts.column.actions')}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {sorted.map((silence) => (
            <tr key={silence.id}>
              <td>
                {silence.maintenance && <span className="alert-maintenance">{t('maintenance.badge')}</span>}
                {silence.reason}
              </td>
              <td>{describeMatcher(t, silence)}</td>
              <td>{silence.author}</td>
              <td title={formatClock(silence.ends_at)}>
                {Date.parse(silence.starts_at) > Date.now() && (
                  <span className="alert-weekly">{t('maintenance.starts', { when: formatClock(silence.starts_at) })} · </span>
                )}
                {formatRelative(silence.ends_at)}
                {silence.recurrence === 'weekly' && (
                  <span className="alert-weekly">
                    {' · '}
                    {t('alerts.weekly')}
                    {silence.daily_start && silence.daily_end ? ` ${silence.daily_start}–${silence.daily_end}` : ''}
                    {silence.time_zone ? ` (${silence.time_zone})` : ''}
                  </span>
                )}
              </td>
              <td className="admin-actions">
                {canLift && (
                  <button type="button" className="button" onClick={() => void lift(silence)}>
                    {t('alerts.lift')}
                  </button>
                )}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

/** A silence with no matcher silences everything, which is worth saying in
 *  words rather than showing as an empty cell. */
function describeMatcher(
  t: (key: string, params?: Record<string, string | number>) => string,
  silence: Silence,
): string {
  const parts = [
    silence.service && t('alerts.matcher.service', { value: silence.service }),
    silence.environment && t('alerts.matcher.environment', { value: silence.environment }),
    silence.operation && t('alerts.matcher.operation', { value: silence.operation }),
    silence.rule_id && t('alerts.matcher.rule', { value: silence.rule_id }),
    silence.severity && t('alerts.matcher.severity', { value: silence.severity }),
  ].filter(Boolean) as string[]
  return parts.length > 0 ? parts.join(', ') : t('alerts.matcher.everything')
}
