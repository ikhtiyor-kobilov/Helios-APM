import { useCallback, useState } from 'react'
import type { FormEvent } from 'react'
import { Link, useParams } from 'react-router'

import {
  ApiError,
  commentOnIncident,
  getIncident,
  getIncidentTimeline,
  getPostmortem,
  updateIncident,
} from '../lib/api'
import type { Incident, IncidentEvent, IncidentStatus } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { formatClock, formatRelative } from '../lib/format'
import { formatDuration } from './Incidents'
import { InvestigationView } from '../incident/InvestigationView'
import './incidents.css'

/*
 * One incident: the facts, the frozen analysis, the chronology, and the
 * postmortem that will outlive all three.
 *
 * The page is written for two moments that are nothing alike. During the
 * outage it has to take an acknowledgement and a comment in one click each.
 * Afterwards it has to be readable by somebody who was asleep, which is why
 * the timeline is the largest thing on it.
 */

/** The move offered next, given where the incident is. One button, not four
 *  radio buttons: at 03:00 the question is "what now", not "which of these". */
const NEXT_STATUS: Record<IncidentStatus, { to: IncidentStatus; label: string } | null> = {
  open: { to: 'acknowledged', label: 'Acknowledge' },
  acknowledged: { to: 'mitigated', label: 'Mark mitigated' },
  mitigated: { to: 'resolved', label: 'Resolve' },
  resolved: { to: 'open', label: 'Reopen' },
}

const EVENT_LABEL: Record<IncidentEvent['kind'], string> = {
  detected: 'detected',
  status: 'status',
  assigned: 'assignment',
  comment: 'comment',
  alert: 'alert',
  note: 'note',
}

export function IncidentDetail() {
  const { id } = useParams()
  const incidentID = Number(id)
  const { can, principal } = useAuth()
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  const incident = useResource<Incident>(
    (signal) => getIncident(incidentID, signal),
    [incidentID],
    30_000,
  )
  const timeline = useResource(
    (signal) => getIncidentTimeline(incidentID, signal),
    [incidentID],
    30_000,
  )

  const reload = useCallback(() => {
    incident.reload()
    timeline.reload()
  }, [incident, timeline])

  const writable = can('incidents:write')

  async function patch(body: Parameters<typeof updateIncident>[1]) {
    setBusy(true)
    try {
      await updateIncident(incidentID, body)
      setError(null)
      reload()
    } catch (failure) {
      setError(failure instanceof ApiError ? failure.message : 'The incident could not be updated.')
    } finally {
      setBusy(false)
    }
  }

  if (incident.loading && !incident.data) return <Spinner label="Reading the incident" />
  if (incident.error) return <ErrorState error={incident.error} onRetry={incident.reload} />
  const one = incident.data
  if (!one) return <EmptyState title="No such incident" />

  const next = NEXT_STATUS[one.status]
  const target = [one.service, one.environment].filter(Boolean).join(' · ')

  return (
    <div className="incident-detail">
      <PageHeader
        title={one.title}
        meta={
          <div className="incidents-meta">
            <Pill title="Where it is in its life">{one.status}</Pill>
            <Pill title="How loudly it was announced">{one.severity}</Pill>
            <Pill title={formatClock(one.started_at)}>
              {one.resolved_at
                ? `lasted ${formatDuration(one.duration_seconds)}`
                : `${formatDuration(one.duration_seconds)} so far`}
            </Pill>
            {target && <span className="incident-target">{target}</span>}
          </div>
        }
        actions={
          writable && next ? (
            <div className="incidents-actions">
              <button
                type="button"
                className="button button-primary"
                disabled={busy}
                onClick={() => void patch({ status: next.to })}
              >
                {next.label}
              </button>
              {!one.assignee && principal && (
                <button
                  type="button"
                  className="button"
                  disabled={busy}
                  onClick={() =>
                    void patch({
                      assignee: principal.user.display_name || principal.user.email,
                    })
                  }
                >
                  Take it
                </button>
              )}
            </div>
          ) : null
        }
      />

      {error && (
        <p className="incidents-error" role="alert">
          {error}
        </p>
      )}

      <div className="incident-columns">
        <div className="incident-main">
          <Panel
            title="Timeline"
            subtitle="Everything that happened, in the order it happened. This is what the postmortem prints."
          >
            {timeline.loading && !timeline.data ? (
              <Spinner label="Reading the timeline" />
            ) : timeline.error ? (
              <ErrorState error={timeline.error} onRetry={timeline.reload} />
            ) : (
              <ol className="incident-timeline">
                {(timeline.data?.events ?? []).map((event) => (
                  <li key={event.id} className={`timeline-event timeline-${event.kind}`}>
                    <span className="timeline-time" title={formatClock(event.occurred_at)}>
                      {formatRelative(event.occurred_at)}
                    </span>
                    <span className="timeline-kind">{EVENT_LABEL[event.kind]}</span>
                    <span className="timeline-actor">{event.actor}</span>
                    <span className="timeline-text">{event.text}</span>
                  </li>
                ))}
              </ol>
            )}

            {writable && (
              <CommentBox
                incidentID={incidentID}
                onPosted={() => {
                  setError(null)
                  timeline.reload()
                }}
                onError={setError}
              />
            )}
          </Panel>

          {/* The deterministic investigation sits above the frozen snapshot:
              the snapshot is what was known when the alert fired, and this is
              what the window actually holds. Reading them the other way round
              is how a stale narrative outlives the analysis that replaced it. */}
          <InvestigationView
            incidentID={incidentID}
            startedAt={one.started_at}
            environment={one.environment}
          />

          {one.rca_snapshot && (
            <Panel
              title="What the analysis said at detection"
              subtitle="Frozen when the incident opened. The telemetry it was computed from has aged out."
            >
              {one.rca_snapshot.narrative && (
                <p className="incident-narrative">{one.rca_snapshot.narrative}</p>
              )}
              <ol className="incident-causes">
                {(one.rca_snapshot.causes ?? []).slice(0, 5).map((cause, index) => (
                  <li key={`${cause.kind}-${cause.service ?? ''}-${index}`}>
                    <span className="num incident-score">{cause.score.toFixed(2)}</span>
                    {cause.summary}
                  </li>
                ))}
              </ol>
            </Panel>
          )}
        </div>

        <div className="incident-side">
          <Panel title="Postmortem" subtitle="Written by whoever was there. Empty is not an answer.">
            <WriteUp incident={one} writable={writable} busy={busy} onSave={patch} />
            <PostmortemExport incidentID={incidentID} />
          </Panel>

          {one.fingerprint && (
            <Panel title="The alert behind it">
              <p className="incident-note">
                Opened by rule #{one.alert_rule_id ?? 0}.{' '}
                <Link to="/alerts">See what is firing</Link>.
              </p>
            </Panel>
          )}
        </div>
      </div>
    </div>
  )
}

/* --- comments -------------------------------------------------------------- */

function CommentBox({
  incidentID,
  onPosted,
  onError,
}: {
  incidentID: number
  onPosted: () => void
  onError: (message: string | null) => void
}) {
  const [text, setText] = useState('')
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent) {
    event.preventDefault()
    if (!text.trim()) return
    setBusy(true)
    try {
      await commentOnIncident(incidentID, text)
      setText('')
      onPosted()
    } catch (failure) {
      onError(failure instanceof ApiError ? failure.message : 'The comment could not be posted.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <form className="incident-comment" onSubmit={(event) => void submit(event)}>
      <input
        aria-label="Comment"
        value={text}
        onChange={(event) => setText(event.target.value)}
        placeholder="what you tried, and what happened"
      />
      <button type="submit" className="button button-primary" disabled={busy || !text.trim()}>
        {busy ? 'Posting…' : 'Comment'}
      </button>
    </form>
  )
}

/* --- the three things only a human knows ----------------------------------- */

function WriteUp({
  incident,
  writable,
  busy,
  onSave,
}: {
  incident: Incident
  writable: boolean
  busy: boolean
  onSave: (body: { impact?: string; root_cause?: string; lessons?: string }) => Promise<void>
}) {
  const [impact, setImpact] = useState(incident.impact ?? '')
  const [rootCause, setRootCause] = useState(incident.root_cause ?? '')
  const [lessons, setLessons] = useState(incident.lessons ?? '')

  if (!writable) {
    return (
      <dl className="incident-writeup-read">
        <dt>Impact</dt>
        <dd>{incident.impact || 'Not written yet.'}</dd>
        <dt>Root cause</dt>
        <dd>{incident.root_cause || 'Not written yet.'}</dd>
        <dt>Lessons</dt>
        <dd>{incident.lessons || 'Not written yet.'}</dd>
      </dl>
    )
  }

  return (
    <form
      className="incident-writeup"
      onSubmit={(event) => {
        event.preventDefault()
        void onSave({ impact, root_cause: rootCause, lessons })
      }}
    >
      <label>
        Impact
        <textarea value={impact} onChange={(event) => setImpact(event.target.value)} rows={2} />
      </label>
      <label>
        Root cause
        <textarea
          value={rootCause}
          onChange={(event) => setRootCause(event.target.value)}
          rows={3}
        />
      </label>
      <label>
        Lessons and follow-ups
        <textarea value={lessons} onChange={(event) => setLessons(event.target.value)} rows={3} />
      </label>
      <button type="submit" className="button" disabled={busy}>
        Save
      </button>
    </form>
  )
}

/** The rendered document, fetched only when asked for: it is the whole
 *  timeline again, and nobody reads it during the outage. */
function PostmortemExport({ incidentID }: { incidentID: number }) {
  const [markdown, setMarkdown] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)

  async function load() {
    setBusy(true)
    try {
      const result = await getPostmortem(incidentID)
      setMarkdown(result.markdown)
    } catch {
      setMarkdown(null)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="incident-export">
      <div className="incidents-actions">
        <button type="button" className="button" disabled={busy} onClick={() => void load()}>
          {busy ? 'Rendering…' : 'Preview postmortem'}
        </button>
        {/* A plain link, not a fetch: the download is the same endpoint without
            ?format=json, and the browser saves it without the console holding a
            megabyte of Markdown in memory. */}
        <a className="button" href={`/api/v1/incidents/${incidentID}/postmortem`}>
          Download
        </a>
      </div>
      {markdown && <pre className="incident-markdown">{markdown}</pre>}
    </div>
  )
}
