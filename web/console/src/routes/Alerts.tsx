import { useCallback, useMemo, useState } from 'react'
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
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { formatClock, formatRelative } from '../lib/format'
// The silence list is the same shape as every administration table, so it
// borrows those rules rather than growing a second table style.
import './admin/admin.css'
import './alerts.css'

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

export function Alerts() {
  const { can } = useAuth()
  const [includeResolved, setIncludeResolved] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const alerts = useResource(
    (signal) => getAlerts(includeResolved, signal),
    [includeResolved],
    30_000,
  )
  const silences = useResource((signal) => getSilences(signal), [], 60_000)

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

  const firing = rows.filter((alert) => alert.phase === 'firing')
  const unacknowledged = firing.filter((alert) => !alert.acknowledged_at).length

  const reload = useCallback(() => {
    alerts.reload()
    silences.reload()
  }, [alerts, silences])

  return (
    <div className="alerts">
      <PageHeader
        title="Alerts"
        meta={
          <div className="alerts-meta">
            <Pill title="Alerts in the firing phase">{firing.length} firing</Pill>
            <Pill title="Firing and nobody has said they are looking">
              {unacknowledged} unacknowledged
            </Pill>
            <Pill title="Silences in force">{(silences.data?.silences ?? []).length} silences</Pill>
            {alerts.updatedAt && <span className="alerts-updated">as of {formatClock(alerts.updatedAt)}</span>}
          </div>
        }
        actions={
          <label className="alerts-toggle">
            <input
              type="checkbox"
              checked={includeResolved}
              onChange={(event) => setIncludeResolved(event.target.checked)}
            />
            Include resolved
          </label>
        }
      />

      {error && (
        <p className="alerts-error" role="alert">
          {error}
        </p>
      )}

      <Panel
        title="Alerts"
        subtitle="Firing first, then pending. An acknowledged alert stops escalating but keeps firing."
      >
        {alerts.loading ? (
          <Spinner label="Reading alerts" />
        ) : alerts.error ? (
          <ErrorState error={alerts.error} onRetry={alerts.reload} />
        ) : rows.length === 0 ? (
          <EmptyState
            title="Nothing is firing"
            hint="Rules are evaluated every 30 seconds. Add one under Administration → Alert rules."
          />
        ) : (
          <ul className="alert-list">
            {rows.map((alert) => (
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
        )}
      </Panel>

      <Panel
        title="Silences"
        subtitle="Who silenced what, and why. A silence with no reason is how an outage goes unnoticed."
      >
        {silences.loading ? (
          <Spinner label="Reading silences" />
        ) : silences.error ? (
          <ErrorState error={silences.error} onRetry={silences.reload} />
        ) : (silences.data?.silences ?? []).length === 0 ? (
          <EmptyState title="Nothing is silenced" />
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
      onError(failure instanceof ApiError ? failure.message : 'The alert could not be acknowledged.')
    } finally {
      setBusy(false)
    }
  }

  const target = [alert.service, alert.environment, alert.operation].filter(Boolean).join(' · ')

  return (
    <li className={`alert-card alert-${alert.phase} sev-${alert.severity}`}>
      <div className="alert-row">
        <div className="alert-identity">
          <span className={`alert-sev sev-${alert.severity}`}>{alert.severity}</span>
          <span className="alert-phase">{alert.phase}</span>
          <Link className="alert-service" to={`/services/${encodeURIComponent(alert.service)}`}>
            {target}
          </Link>
        </div>
        <div className="alert-age" title={formatClock(alert.since)}>
          {alert.phase === 'firing' && alert.firing_since
            ? `firing for ${formatRelative(alert.firing_since)}`
            : formatRelative(alert.since)}
        </div>
      </div>

      <p className="alert-summary">{alert.summary}</p>
      <div className="alert-sub">
        <span className="alert-rule">{alert.rule}</span>
        <span className="num">{formatValue(alert.value)}</span>
        {alert.acknowledged_by && (
          <span className="alert-ack" title={alert.acknowledged_at}>
            acknowledged by {alert.acknowledged_by}
          </span>
        )}
        {alert.silenced && (
          // Firing and nobody told: the one state where the page has to explain
          // itself, or the next question is "why did nobody get a message".
          <span className="alert-silenced">
            silenced by {alert.silenced}
            {alert.silenced_reason ? ` — ${alert.silenced_reason}` : ''}
          </span>
        )}
      </div>

      <div className="alert-actions">
        {canAck && !alert.acknowledged_at && alert.phase === 'firing' && (
          <button type="button" className="button button-primary" disabled={busy} onClick={() => void acknowledge()}>
            {busy ? 'Acknowledging…' : 'Acknowledge'}
          </button>
        )}
        <button type="button" className="button" onClick={() => setShowCause((open) => !open)}>
          {showCause ? 'Hide why' : 'Why'}
        </button>
        {canSilence && (
          <button type="button" className="button" onClick={() => setSilencing((open) => !open)}>
            {silencing ? 'Cancel' : 'Silence'}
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
  const cause = useResource<RCAResult>((signal) => getAlertCause(fingerprint, signal), [fingerprint])

  if (cause.loading) return <Spinner label="Reading the cause" />
  if (cause.error) {
    return (
      <p className="alert-cause-empty">
        No cause was recorded for this alert: {cause.error.message}
      </p>
    )
  }
  const result = cause.data
  if (!result) return null
  // An alert that fired with nothing to analyse is stored as an empty snapshot,
  // and the endpoint answers `{}`. Saying so beats an empty box.
  if (!result.narrative && (result.causes ?? []).length === 0) {
    return <p className="alert-cause-empty">No cause was recorded when this alert fired.</p>
  }

  return (
    <div className="alert-cause">
      <p className="alert-narrative">{result.narrative}</p>
      {(result.causes ?? []).length > 0 && (
        <ol className="alert-causes">
          {(result.causes ?? []).slice(0, 3).map((item, index) => (
            <li key={`${item.kind}-${item.service ?? ''}-${item.operation ?? ''}-${index}`}>
              <span className="num alert-score">{item.score.toFixed(2)}</span>
              {item.summary}
            </li>
          ))}
        </ol>
      )}
      {(result.notes ?? []).map((note) => (
        <p key={note} className="alert-note">
          {note}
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
      onError(failure instanceof ApiError ? failure.message : 'The silence could not be created.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="alert-silence-form" onSubmit={(event) => void submit(event)}>
      <input
        required
        placeholder="reason"
        aria-label="Silence reason"
        value={reason}
        onChange={(event) => setReason(event.target.value)}
      />
      <select
        aria-label="Silence scope"
        value={scope}
        onChange={(event) => setScope(event.target.value as 'rule' | 'service')}
      >
        <option value="rule">this rule</option>
        <option value="service">all of {alert.service}</option>
      </select>
      <select
        aria-label="Silence duration"
        value={minutes}
        onChange={(event) => setMinutes(Number(event.target.value))}
      >
        {QUICK_MINUTES.map((value) => (
          <option key={value} value={value}>
            {value >= 1440 ? `${value / 1440}d` : `${value / 60}h`}
          </option>
        ))}
      </select>
      <button className="button button-primary" type="submit" disabled={busy}>
        {busy ? 'Silencing…' : 'Silence'}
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
  async function lift(silence: Silence) {
    try {
      await deleteSilence(silence.id)
      onError(null)
      onChanged()
    } catch (failure) {
      onError(failure instanceof ApiError ? failure.message : 'The silence could not be lifted.')
    }
  }

  return (
    <table className="admin-table">
      <thead>
        <tr>
          <th scope="col">Reason</th>
          <th scope="col">Matches</th>
          <th scope="col">Author</th>
          <th scope="col">Until</th>
          <th scope="col">
            <span className="visually-hidden">Actions</span>
          </th>
        </tr>
      </thead>
      <tbody>
        {silences.map((silence) => (
          <tr key={silence.id}>
            <td>{silence.reason}</td>
            <td>{describeMatcher(silence)}</td>
            <td>{silence.author}</td>
            <td title={formatClock(silence.ends_at)}>
              {formatRelative(silence.ends_at)}
              {silence.recurrence === 'weekly' && <span className="alert-weekly"> · weekly</span>}
            </td>
            <td className="admin-actions">
              {canLift && (
                <button type="button" className="button" onClick={() => void lift(silence)}>
                  Lift
                </button>
              )}
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

/** A silence with no matcher silences everything, which is worth saying in
 *  words rather than showing as an empty cell. */
function describeMatcher(silence: Silence): string {
  const parts = [
    silence.service && `service ${silence.service}`,
    silence.environment && `env ${silence.environment}`,
    silence.operation && `operation ${silence.operation}`,
    silence.rule_id && `rule #${silence.rule_id}`,
    silence.severity && `severity ${silence.severity}`,
  ].filter(Boolean) as string[]
  return parts.length > 0 ? parts.join(', ') : 'everything'
}

function formatValue(value: number): string {
  if (!Number.isFinite(value)) return '—'
  return Math.abs(value) >= 100 ? value.toFixed(0) : value.toFixed(2)
}
