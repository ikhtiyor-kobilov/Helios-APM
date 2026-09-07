import { useMemo, useState } from 'react'
import type { FormEvent } from 'react'
import { Link } from 'react-router'

import { ApiError, declareIncident, getIncidents } from '../lib/api'
import type { Incident, IncidentSeverity, IncidentStatus } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { formatClock, formatRelative } from '../lib/format'
import { useT } from '../i18n/I18nProvider'
import { IncidentCenter } from '../incident/IncidentCenter'
import './incidents.css'

/*
 * What is broken now, and what was broken before.
 *
 * The default is the unresolved three. A list led by last quarter's resolved
 * incidents is a list nobody triages from, and triage is the only reason to
 * open this page during an outage.
 *
 * Most rows arrive here on their own: the evaluator opens an incident when an
 * alert starts firing. Declaring one by hand is for the outage nobody wrote a
 * rule for yet, which is most first outages.
 */

const STATUS_RANK: Record<IncidentStatus, number> = {
  open: 0,
  acknowledged: 1,
  mitigated: 2,
  resolved: 3,
}

const SEVERITY_RANK: Record<IncidentSeverity, number> = { critical: 0, warning: 1, info: 2 }

export function formatDuration(seconds: number): string {
  if (seconds < 60) return `${Math.max(0, Math.round(seconds))}s`
  if (seconds < 3600) return `${Math.round(seconds / 60)}m`
  if (seconds < 86_400) return `${Math.floor(seconds / 3600)}h${Math.round((seconds % 3600) / 60)}m`
  return `${Math.floor(seconds / 86_400)}d${Math.round((seconds % 86_400) / 3600)}h`
}

export function Incidents() {
  const t = useT()
  const { can } = useAuth()
  const [showResolved, setShowResolved] = useState(false)
  const [declaring, setDeclaring] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const incidents = useResource(
    (signal) => getIncidents(showResolved ? {} : { status: 'unresolved' }, signal),
    [showResolved],
    30_000,
  )

  const rows = useMemo(() => {
    const list = [...(incidents.data?.incidents ?? [])]
    list.sort(
      (a, b) =>
        STATUS_RANK[a.status] - STATUS_RANK[b.status] ||
        SEVERITY_RANK[a.severity] - SEVERITY_RANK[b.severity] ||
        Date.parse(b.started_at) - Date.parse(a.started_at),
    )
    return list
  }, [incidents.data])

  const unowned = rows.filter((one) => one.status !== 'resolved' && !one.assignee).length

  return (
    <div className="incidents">
      <PageHeader
        title="Incidents"
        meta={
          <div className="incidents-meta">
            <Pill title="Incidents that are not resolved">
              {rows.filter((one) => one.status !== 'resolved').length} open
            </Pill>
            {/* An incident nobody owns is the state that most needs to be
                visible: it is how an outage sits for an hour. */}
            <Pill title="Open and nobody is named">{unowned} unowned</Pill>
            {incidents.updatedAt && (
              <span className="incidents-updated">as of {formatClock(incidents.updatedAt)}</span>
            )}
          </div>
        }
        actions={
          <div className="incidents-actions">
            <label className="incidents-toggle">
              <input
                type="checkbox"
                checked={showResolved}
                onChange={(event) => setShowResolved(event.target.checked)}
              />
              Include resolved
            </label>
            {can('incidents:write') && (
              <button type="button" className="button" onClick={() => setDeclaring((open) => !open)}>
                {declaring ? 'Cancel' : 'Declare incident'}
              </button>
            )}
          </div>
        }
      />

      {error && (
        <p className="incidents-error" role="alert">
          {error}
        </p>
      )}

      {/* The declared incidents are the record; the Center above them is the
          window nobody has declared anything about yet. It sits first because
          during triage the question is "what is wrong", and the list can only
          answer "what did somebody already say was wrong". */}
      <IncidentCenter />

      {declaring && (
        <DeclareForm
          onDone={() => {
            setDeclaring(false)
            incidents.reload()
          }}
          onError={setError}
        />
      )}

      <Panel
        title="Incidents"
        subtitle="Opened by the evaluator when an alert fires, or declared by hand. Newest and least handled first."
      >
        {incidents.loading ? (
          <Spinner label="Reading incidents" />
        ) : incidents.error ? (
          <ErrorState error={incidents.error} onRetry={incidents.reload} />
        ) : rows.length === 0 ? (
          <EmptyState
            title={showResolved ? t('empty.incidents.none') : t('empty.incidents.title')}
            hint={t('empty.incidents.hint')}
          />
        ) : (
          <ul className="incident-list">
            {rows.map((one) => (
              <IncidentRow key={one.id} incident={one} />
            ))}
          </ul>
        )}
      </Panel>
    </div>
  )
}

function IncidentRow({ incident }: { incident: Incident }) {
  const target = [incident.service, incident.environment].filter(Boolean).join(' · ')
  return (
    <li className={`incident-card incident-${incident.status} sev-${incident.severity}`}>
      <div className="incident-row">
        <div className="incident-identity">
          <span className={`incident-sev sev-${incident.severity}`}>{incident.severity}</span>
          <span className="incident-status">{incident.status}</span>
          <Link className="incident-title" to={`/incidents/${incident.id}`}>
            {incident.title}
          </Link>
        </div>
        <div className="incident-age" title={formatClock(incident.started_at)}>
          {incident.resolved_at
            ? `lasted ${formatDuration(incident.duration_seconds)}`
            : `${formatDuration(incident.duration_seconds)} so far`}
        </div>
      </div>
      {incident.summary && <p className="incident-summary">{incident.summary}</p>}
      <div className="incident-sub">
        {target && <span className="incident-target">{target}</span>}
        <span className={incident.assignee ? 'incident-owner' : 'incident-unowned'}>
          {incident.assignee ? `owned by ${incident.assignee}` : 'unowned'}
        </span>
        <span className="incident-started">started {formatRelative(incident.started_at)}</span>
      </div>
    </li>
  )
}

/* --- declaring ------------------------------------------------------------- */

function DeclareForm({
  onDone,
  onError,
}: {
  onDone: () => void
  onError: (message: string | null) => void
}) {
  const [title, setTitle] = useState('')
  const [severity, setSeverity] = useState<IncidentSeverity>('critical')
  const [service, setService] = useState('')
  const [summary, setSummary] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    setBusy(true)
    try {
      await declareIncident({
        title,
        severity,
        ...(service ? { service } : {}),
        ...(summary ? { summary } : {}),
      })
      onError(null)
      onDone()
    } catch (failure) {
      onError(
        failure instanceof ApiError ? failure.message : 'The incident could not be declared.',
      )
    } finally {
      setBusy(false)
    }
  }

  return (
    <Panel title="Declare an incident" subtitle="For the outage nobody has written a rule for yet.">
      <form className="incident-form" onSubmit={(event) => void submit(event)}>
        <label>
          Title
          <input
            value={title}
            onChange={(event) => setTitle(event.target.value)}
            placeholder="checkout is timing out"
            required
          />
        </label>
        <label>
          Severity
          <select
            value={severity}
            onChange={(event) => setSeverity(event.target.value as IncidentSeverity)}
          >
            <option value="critical">critical</option>
            <option value="warning">warning</option>
            <option value="info">info</option>
          </select>
        </label>
        <label>
          Service
          <input
            value={service}
            onChange={(event) => setService(event.target.value)}
            placeholder="checkout"
          />
        </label>
        <label className="incident-form-wide">
          Summary
          <input
            value={summary}
            onChange={(event) => setSummary(event.target.value)}
            placeholder="payments is refusing every card"
          />
        </label>
        <div className="incident-form-actions">
          <button type="submit" className="button button-primary" disabled={busy || !title}>
            {busy ? 'Declaring…' : 'Declare'}
          </button>
        </div>
      </form>
    </Panel>
  )
}
