import { useMemo, useState } from 'react'
import type { FormEvent } from 'react'

import { ApiError, declareIncident, getIncidents } from '../lib/api'
import type { Incident, IncidentSeverity, IncidentStatus } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { SelectField } from '../ui/Field'
import { formatClock, formatDuration, formatRelative } from '../lib/format'
import { NameSearch, matchesName, useNameQuery } from '../ui/NameSearch'
import { useT } from '../i18n/I18nProvider'
import { useSay } from '../i18n/phrase'
import { IncidentCenter } from '../incident/IncidentCenter'
import './incidents.css'
import { severityLabel } from '../lib/severity'
import { ruleTitle } from '../lib/ruleTitle'
import { incidentStatusLabel } from '../incident/eventText'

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

/* Not translated, and that is deliberate: these are the words the API stores
   and the words every alert, webhook and export repeats. A declared incident
   whose severity reads differently here than in the payload it produced is a
   second vocabulary for one field. */
const SEVERITIES: IncidentSeverity[] = ['critical', 'warning', 'info']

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
  const [query] = useNameQuery()
  const shown = rows.filter((one) => matchesName(query, one.title, one.service, one.assignee))

  return (
    <div className="incidents">
      <PageHeader
        title={t('incidents.title')}
        meta={
          <div className="incidents-meta">
            {incidents.data && (
              <>
                <Pill title={t('incidents.open.hint')}>
                  {t('incidents.open', {
                    count: rows.filter((one) => one.status !== 'resolved').length,
                  })}
                </Pill>
                {/* An incident nobody owns is the state that most needs to be
                    visible: it is how an outage sits for an hour. */}
                <Pill title={t('incidents.unowned.hint')}>
                  {t('incidents.unowned', { count: unowned })}
                </Pill>
              </>
            )}
            {incidents.updatedAt && (
              <span className="incidents-updated">
                {t('incidents.asOf', { time: formatClock(incidents.updatedAt) })}
              </span>
            )}
          </div>
        }
        actions={
          <div className="incidents-actions">
            {rows.length > 0 && <NameSearch />}
            <label className="incidents-toggle">
              <input
                type="checkbox"
                checked={showResolved}
                onChange={(event) => setShowResolved(event.target.checked)}
              />
              {t('incidents.includeResolved')}
            </label>
            {can('incidents:write') && (
              <button type="button" className="button" onClick={() => setDeclaring((open) => !open)}>
                {declaring ? t('incidents.cancel') : t('incidents.declare')}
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

      <Panel title={t('incidents.title')} subtitle={t('incidents.subtitle')} flush>
        {incidents.loading ? (
          <Spinner label={t('incidents.loading')} />
        ) : incidents.error ? (
          <ErrorState error={incidents.error} onRetry={incidents.reload} />
        ) : rows.length === 0 ? (
          <EmptyState
            title={showResolved ? t('empty.incidents.none') : t('empty.incidents.title')}
            hint={t('empty.incidents.hint')}
          />
        ) : shown.length === 0 ? (
          <EmptyState title={t('list.filter.none')} />
        ) : (
          <IncidentTable rows={shown} />
        )}
      </Panel>
    </div>
  )
}

/*
 * The incidents as a table: what, how bad, where it is, whose, since when,
 * for how long. Each is a column because each is something a reader sorts by — the
 * oldest unowned critical is the one to pick up — and a stack of cards made
 * every one of those questions a read of every card.
 */
function IncidentTable({ rows }: { rows: Incident[] }) {
  const t = useT()
  const say = useSay()
  const columns: Column<Incident>[] = [
    {
      key: 'title',
      grow: true,
      header: t('incidents.col.incident'),
      compare: (a, b) => a.title.localeCompare(b.title),
      render: (incident) => (
        <span className="incident-cell">
          <span className="incident-title">{ruleTitle(t, incident.title)}</span>
          <span className="incident-target">
            {[incident.service, incident.environment].filter(Boolean).join(' · ')}
            {incident.summary && (
              <span className="incident-summary-inline"> — {say(incident.summary_phrase, incident.summary)}</span>
            )}
          </span>
        </span>
      ),
    },
    {
      key: 'severity',
      header: t('incidents.col.severity'),
      compare: (a, b) => SEVERITY_RANK[a.severity] - SEVERITY_RANK[b.severity],
      render: (incident) => (
        // The API's own word, as everywhere else it appears (see SEVERITIES).
        <span className={`incident-sev sev-${incident.severity}`}>{severityLabel(t, incident.severity)}</span>
      ),
    },
    {
      key: 'status',
      header: t('incidents.col.status'),
      compare: (a, b) => STATUS_RANK[a.status] - STATUS_RANK[b.status],
      render: (incident) => (
        <span className={`incident-state state-${incident.status}`}>{incidentStatusLabel(t, incident.status)}</span>
      ),
    },
    {
      key: 'owner',
      drop: 1,
      header: t('incidents.col.owner'),
      compare: (a, b) => (a.assignee ?? '').localeCompare(b.assignee ?? ''),
      render: (incident) =>
        incident.assignee ? (
          <span>{incident.assignee}</span>
        ) : (
          <span className="incident-unowned">{t('incidents.noOwner')}</span>
        ),
    },
    {
      key: 'started',
      header: t('incidents.col.started'),
      align: 'right',
      compare: (a, b) => Date.parse(a.started_at) - Date.parse(b.started_at),
      render: (incident) => (
        <span className="cell-sub" title={formatClock(incident.started_at)}>
          {formatRelative(incident.started_at)}
        </span>
      ),
    },
    {
      key: 'duration',
      drop: 2,
      header: t('incidents.col.duration'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.duration_seconds - b.duration_seconds,
      magnitude: (incident) => incident.duration_seconds,
      magnitudeColor: (incident) => (incident.resolved_at ? 'var(--idle)' : `var(--${incident.severity === 'critical' ? 'crit' : incident.severity === 'warning' ? 'warn' : 'secondary-500'})`),
      render: (incident) =>
        incident.resolved_at ? (
          <span className="cell-sub">{formatDuration(incident.duration_seconds)}</span>
        ) : (
          formatDuration(incident.duration_seconds)
        ),
    },
  ]
  return (
    <DataTable
      caption={t('incidents.title')}
      columns={columns}
      rows={rows}
      rowKey={(incident) => String(incident.id)}
      rowHref={(incident) => `/incidents/${incident.id}`}
      linkLabel={(incident) => ruleTitle(t, incident.title)}
      // The ranks put the most urgent first, so ascending is worst-first.
      initialSort={{ key: 'status', direction: 'asc' }}
    />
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
  const t = useT()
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
        failure instanceof ApiError ? failure.message : t('incidents.form.failed'),
      )
    } finally {
      setBusy(false)
    }
  }

  return (
    <Panel title={t('incidents.form.title')} subtitle={t('incidents.form.subtitle')}>
      <form data-guard className="incident-form" onSubmit={(event) => void submit(event)}>
        <label>
          {t('incidents.form.titleField')}
          <input
            value={title}
            onChange={(event) => setTitle(event.target.value)}
            placeholder={t('incidents.form.titlePlaceholder')}
            required
          />
        </label>
        <SelectField
          layout="stacked"
          label={t('incidents.form.severity')}
          value={severity}
          onChange={(value) => setSeverity(value as IncidentSeverity)}
          options={SEVERITIES.map((value) => ({ value, label: severityLabel(t, value) }))}
        />
        <label>
          {t('common.service')}
          <input
            value={service}
            onChange={(event) => setService(event.target.value)}
            placeholder="checkout"
          />
        </label>
        <label className="incident-form-wide">
          {t('incidents.form.summary')}
          <input
            value={summary}
            onChange={(event) => setSummary(event.target.value)}
            placeholder={t('incidents.form.summaryPlaceholder')}
          />
        </label>
        <div className="incident-form-actions">
          <button type="submit" className="button button-primary" disabled={busy || !title}>
            {busy ? t('incidents.form.submitting') : t('incidents.form.submit')}
          </button>
        </div>
      </form>
    </Panel>
  )
}
