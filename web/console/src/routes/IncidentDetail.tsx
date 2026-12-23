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
import { useT } from '../i18n/I18nProvider'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { formatClock, formatRelative, formatDecimal } from '../lib/format'
import { formatDuration } from '../lib/format'
import { InvestigationView } from '../incident/InvestigationView'
import { RecoveryPanel } from '../incident/RecoveryPanel'
import './incidents.css'
import { CodeBlock } from '../ui/CodeBlock'
import { severityLabel } from '../lib/severity'
import { ruleTitle } from '../lib/ruleTitle'
import { eventText, incidentStatusLabel } from '../incident/eventText'
import { useSay } from '../i18n/phrase'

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
const NEXT_STATUS: Record<IncidentStatus, { to: IncidentStatus; labelKey: string } | null> = {
  open: { to: 'acknowledged', labelKey: 'incident.next.acknowledge' },
  acknowledged: { to: 'mitigated', labelKey: 'incident.next.mitigated' },
  mitigated: { to: 'resolved', labelKey: 'incident.next.resolve' },
  resolved: { to: 'open', labelKey: 'incident.next.reopen' },
}

const EVENT_KEY: Record<IncidentEvent['kind'], string> = {
  detected: 'incident.event.detected',
  status: 'incident.event.status',
  assigned: 'incident.event.assigned',
  comment: 'incident.event.comment',
  alert: 'incident.event.alert',
  note: 'incident.event.note',
}

/** What opened the incident: its earliest detection or alert row, which
 *  carries the measurement that crossed the line. */
function triggerOf(events: IncidentEvent[], text: (event: IncidentEvent) => string): string | undefined {
  const opening = events
    .filter((event) => event.kind === 'detected' || event.kind === 'alert')
    .sort((a, b) => Date.parse(a.occurred_at) - Date.parse(b.occurred_at))[0]
  return opening ? text(opening) || undefined : undefined
}

export function IncidentDetail() {
  const t = useT()
  const say = useSay()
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
      setError(failure instanceof ApiError ? failure.message : t('incident.updateFailed'))
    } finally {
      setBusy(false)
    }
  }

  if (incident.loading && !incident.data) return <Spinner label={t('incident.loading')} />
  if (incident.error) return <ErrorState error={incident.error} onRetry={incident.reload} />
  const one = incident.data
  if (!one) return <EmptyState title={t('incident.missing')} />

  const next = NEXT_STATUS[one.status]
  // An open incident's window runs to now, rounded to the minute so the
  // request is not a new one on every render.
  const endOfNow = new Date(Math.ceil(Date.now() / 60000) * 60000).toISOString()
  const fixedAt = one.status === 'resolved' ? one.resolved_at : one.status === 'mitigated' ? one.mitigated_at : undefined
  const target = [one.service, one.environment].filter(Boolean).join(' · ')

  return (
    <div className="incident-detail">
      <PageHeader
        title={ruleTitle(t, one.title)}
        meta={
          <div className="incidents-meta">
            <Pill title={t('incident.status.hint')}>{incidentStatusLabel(t, one.status)}</Pill>
            <Pill title={t('incident.severity.hint')}>{severityLabel(t, one.severity)}</Pill>
            <Pill title={formatClock(one.started_at)}>
              {one.resolved_at
                ? t('incidents.lasted', { duration: formatDuration(one.duration_seconds) })
                : t('incidents.soFar', { duration: formatDuration(one.duration_seconds) })}
            </Pill>
            {/* The affected service is the first piece of evidence: one click to
                its dashboard, which carries the traces, logs and metrics. */}
            {target && (
              <span className="incident-target">
                {one.service ? (
                  <Link to={`/services/${encodeURIComponent(one.service)}`}>{target}</Link>
                ) : (
                  target
                )}
              </span>
            )}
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
                {t(next.labelKey)}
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
                  {t('incident.takeIt')}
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
          {fixedAt && <RecoveryPanel incidentID={incidentID} fixedAt={fixedAt} />}
          <Panel
            title={t('incident.timeline')}
            subtitle={t('incident.timeline.subtitle')}
          >
            {timeline.loading && !timeline.data ? (
              <Spinner label={t('incident.timeline.loading')} />
            ) : timeline.error ? (
              <ErrorState error={timeline.error} onRetry={timeline.reload} />
            ) : (
              <ol className="incident-timeline">
                {(timeline.data?.events ?? []).map((event) => (
                  <li key={event.id} className={`timeline-event timeline-${event.kind}`}>
                    <span className="timeline-time" title={formatClock(event.occurred_at)}>
                      {formatRelative(event.occurred_at)}
                    </span>
                    <span className="timeline-kind">{t(EVENT_KEY[event.kind])}</span>
                    <span className="timeline-actor">{event.actor}</span>
                    <span className="timeline-text">{eventText(t, say, event)}</span>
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
            endedAt={one.resolved_at ?? endOfNow}
            service={one.service || undefined}
            environment={one.environment}
            trigger={triggerOf(timeline.data?.events ?? [], (event) => eventText(t, say, event))}
          />

          {one.rca_snapshot && (
            <Panel
              title={t('incident.snapshot')}
              subtitle={t('incident.snapshot.subtitle')}
            >
              {one.rca_snapshot.narrative && (
                <p className="incident-narrative">{say(one.rca_snapshot.narrative_phrase, one.rca_snapshot.narrative)}</p>
              )}
              <ol className="incident-causes">
                {(one.rca_snapshot.causes ?? []).slice(0, 5).map((cause, index) => (
                  <li key={`${cause.kind}-${cause.service ?? ''}-${index}`}>
                    <span className="num incident-score">{formatDecimal(cause.score, 2)}</span>
                    {say(cause.summary_phrase, cause.summary)}
                  </li>
                ))}
              </ol>
            </Panel>
          )}
        </div>

        <div className="incident-side">
          <Panel title={t('incident.postmortem')} subtitle={t('incident.postmortem.subtitle')}>
            <WriteUp incident={one} writable={writable} busy={busy} onSave={patch} />
            <PostmortemExport incidentID={incidentID} />
          </Panel>

          {one.fingerprint && (
            <Panel title={t('incident.alertBehind')}>
              <p className="incident-note">
                {t('incident.openedByRule', { id: one.alert_rule_id ?? 0 })}{' '}
                <Link to="/alerts">{t('incident.seeFiring')}</Link>.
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
  const t = useT()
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
      onError(failure instanceof ApiError ? failure.message : t('incident.commentFailed'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <form data-guard className="incident-comment" onSubmit={(event) => void submit(event)}>
      {/* A visible name: the placeholder that was the only one left as soon
          as a word was typed. */}
      <label className="field field-stacked incident-comment-field">
        <span className="field-label">{t('incident.comment.label')}</span>
        <input value={text} onChange={(event) => setText(event.target.value)} placeholder={t('incident.comment.placeholder')} />
      </label>
      <button type="submit" className="button button-primary" disabled={busy || !text.trim()}>
        {busy ? t('incident.posting') : t('incident.comment')}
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
  const t = useT()
  const [impact, setImpact] = useState(incident.impact ?? '')
  const [rootCause, setRootCause] = useState(incident.root_cause ?? '')
  const [lessons, setLessons] = useState(incident.lessons ?? '')

  if (!writable) {
    return (
      <dl className="incident-writeup-read">
        <dt>{t('incident.impact')}</dt>
        <dd>{incident.impact || t('incident.notWritten')}</dd>
        <dt>{t('incident.rootCause')}</dt>
        <dd>{incident.root_cause || t('incident.notWritten')}</dd>
        <dt>{t('incident.lessons')}</dt>
        <dd>{incident.lessons || t('incident.notWritten')}</dd>
      </dl>
    )
  }

  return (
    <form data-guard
      className="incident-writeup"
      onSubmit={(event) => {
        event.preventDefault()
        void onSave({ impact, root_cause: rootCause, lessons })
      }}
    >
      <label>
        {t('incident.impact')}
        <textarea value={impact} onChange={(event) => setImpact(event.target.value)} rows={2} />
      </label>
      <label>
        {t('incident.rootCause')}
        <textarea
          value={rootCause}
          onChange={(event) => setRootCause(event.target.value)}
          rows={3}
        />
      </label>
      <label>
        {t('incident.lessonsField')}
        <textarea value={lessons} onChange={(event) => setLessons(event.target.value)} rows={3} />
      </label>
      <button type="submit" className="button" disabled={busy}>
        {t('incident.save')}
      </button>
    </form>
  )
}

/** The rendered document, fetched only when asked for: it is the whole
 *  timeline again, and nobody reads it during the outage. */
function PostmortemExport({ incidentID }: { incidentID: number }) {
  const t = useT()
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
          {busy ? t('incident.rendering') : t('incident.preview')}
        </button>
        {/* A plain link, not a fetch: the download is the same endpoint without
            ?format=json, and the browser saves it without the console holding a
            megabyte of Markdown in memory. */}
        <a className="button" href={`/api/v1/incidents/${incidentID}/postmortem`}>
          {t('incident.download')}
        </a>
      </div>
      {markdown && <CodeBlock text={markdown} lang="markdown" className="incident-markdown" />}
    </div>
  )
}
