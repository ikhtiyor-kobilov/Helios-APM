import { useMemo } from 'react'
import type { ReactNode } from 'react'
import { Link } from 'react-router'

import { getAnomalies, getChanges, getIssues, getPredictions } from '../lib/api'
import type { Anomaly, Issue, Prediction, ServiceSummary } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { EmptyState, ErrorState, Panel, Spinner } from '../ui/primitives'
import { healthOf } from '../lib/health'
import { formatCount, formatRelative, shortId } from '../lib/format'
import './incident.css'
import './center.css'

/*
 * The Incident Center: what is wrong now that nobody has opened an incident
 * for yet.
 *
 * The incident list above it is the record of what somebody declared. These
 * five panels are the same window read by the engine — critical services,
 * anomalies, saturation running into a ceiling, the errors that keep coming
 * back, and what was deployed — and they exist because the outage nobody has
 * declared yet is the one this page can actually shorten.
 *
 * Everything here links into a page that can answer the next question, and
 * nothing here is a judgement of its own: the severities, the scores and the
 * summaries are the API's own words.
 */

export function IncidentCenter() {
  const resolveWindow = useWindowResolver()
  const { range, env, refresh, services } = useQueryState()

  const anomalies = useResource(
    (signal) => getAnomalies({ ...resolveWindow() }, signal),
    [range.id, env],
    refresh.ms,
  )
  const predictions = useResource(
    (signal) => getPredictions({ ...resolveWindow() }, signal),
    [range.id, env],
    refresh.ms,
  )
  const issues = useResource(
    (signal) => getIssues({ ...resolveWindow(), limit: 8 }, signal),
    [range.id, env],
    refresh.ms,
  )
  const deployments = useResource(
    (signal) => getChanges({ ...resolveWindow(), limit: 8 }, signal),
    [range.id, env],
    refresh.ms,
  )

  // Criticality comes from the rollup the shell already loaded rather than
  // from a health score per service: this is a landing page, and eight extra
  // requests to rank what one answer already ranks would be eight requests.
  const critical = useMemo(
    () =>
      (services.data?.services ?? [])
        .filter((service) => {
          const health = healthOf(service)
          return health === 'critical' || health === 'error'
        })
        .sort((a, b) => b.error_rate - a.error_rate || b.calls - a.calls)
        .slice(0, 8),
    [services.data],
  )

  return (
    <div className="center-grid">
      <Panel title="Critical services" subtitle="Failing right now, worst error rate first.">
        <PanelState
          loading={services.loading}
          error={services.error}
          reload={services.reload}
          count={critical.length}
          empty="No service is above its error threshold in this window."
        >
          <ul className="center-list">
            {critical.map((service) => (
              <CriticalRow key={service.name} service={service} />
            ))}
          </ul>
        </PanelState>
      </Panel>

      <Panel
        title="Recent anomalies"
        subtitle="Detected, not declared. One detector on one series never promotes itself past medium."
      >
        <PanelState
          loading={anomalies.loading}
          error={anomalies.error}
          reload={anomalies.reload}
          count={(anomalies.data?.anomalies ?? []).length}
          empty="Nothing outside its baseline in this window."
        >
          <ul className="center-list">
            {(anomalies.data?.anomalies ?? []).slice(0, 8).map((anomaly) => (
              <AnomalyRow
                key={`${anomaly.subject}-${anomaly.metric}-${anomaly.timestamp}`}
                anomaly={anomaly}
              />
            ))}
          </ul>
        </PanelState>
      </Panel>

      <Panel
        title="Potential failures"
        // Named a projection on the panel itself, not only in the tooltip. A
        // trend line extrapolated forward is not a forecast, and a reader who
        // takes it for one will page somebody for a limit that is never
        // reached.
        subtitle="Statistical projection: straight lines running into a ceiling, with the fit that says so."
      >
        <PanelState
          loading={predictions.loading}
          error={predictions.error}
          reload={predictions.reload}
          count={(predictions.data?.predictions ?? []).length}
          empty="Nothing is trending into a limit."
        >
          <ul className="center-list">
            {(predictions.data?.predictions ?? []).slice(0, 8).map((prediction) => (
              <PredictionRow key={`${prediction.subject}-${prediction.metric}`} prediction={prediction} />
            ))}
          </ul>
        </PanelState>
      </Panel>

      <Panel
        title="Top root causes"
        subtitle="The errors this window keeps producing, grouped by fingerprint."
      >
        <PanelState
          loading={issues.loading}
          error={issues.error}
          reload={issues.reload}
          count={(issues.data?.issues ?? []).length}
          empty="No grouped errors in this window."
        >
          <ul className="center-list">
            {(issues.data?.issues ?? []).map((issue) => (
              <IssueRow key={issue.fingerprint} issue={issue} />
            ))}
          </ul>
        </PanelState>
      </Panel>

      <Panel
        title="Recent deployments"
        subtitle="What changed, so the next question is one click away."
      >
        <PanelState
          loading={deployments.loading}
          error={deployments.error}
          reload={deployments.reload}
          count={(deployments.data?.changes ?? []).length}
          empty="Nothing was deployed in this window."
        >
          <ul className="center-list">
            {(deployments.data?.changes ?? []).slice(0, 8).map((change) => (
              <li key={change.id} className="center-row">
                <span className="center-kind">{change.kind}</span>
                <Link className="center-name" to={`/services/${encodeURIComponent(change.service)}`}>
                  {change.service}
                </Link>
                <span className="center-detail">{change.title || change.version || ''}</span>
                <span className="center-time">{formatRelative(change.occurred_at)}</span>
              </li>
            ))}
          </ul>
        </PanelState>
      </Panel>
    </div>
  )
}

/** The four states every panel here has, so no panel invents a fifth. */
function PanelState({
  loading,
  error,
  reload,
  count,
  empty,
  children,
}: {
  loading: boolean
  error: Error | null
  reload: () => void
  count: number
  empty: string
  children: ReactNode
}) {
  if (loading) return <Spinner label="Reading the window" />
  if (error) return <ErrorState error={error} onRetry={reload} />
  if (count === 0) return <EmptyState title={empty} />
  return <>{children}</>
}

function CriticalRow({ service }: { service: ServiceSummary }) {
  const health = healthOf(service)
  return (
    <li className="center-row">
      <span className={`severity-badge sev-${health === 'critical' ? 'critical' : 'high'}`}>
        {health}
      </span>
      <Link className="center-name" to={`/services/${encodeURIComponent(service.name)}`}>
        {service.name}
      </Link>
      <span className="center-detail">
        {(service.error_rate * 100).toFixed(1)}% of {formatCount(service.calls)} calls failed
      </span>
    </li>
  )
}

function AnomalyRow({ anomaly }: { anomaly: Anomaly }) {
  const confirmations = anomaly.confirmations ?? []
  return (
    <li className="center-row">
      <span className={`severity-badge sev-${anomaly.severity}`}>{anomaly.severity}</span>
      {anomaly.service ? (
        <Link className="center-name" to={`/services/${encodeURIComponent(anomaly.service)}`}>
          {anomaly.subject}
        </Link>
      ) : (
        <span className="center-name">{anomaly.subject}</span>
      )}
      <span className="center-detail">{anomaly.summary}</span>
      {/* The confirmations are the reason it is not still "low": an
          independent family of signal agreed, and saying how many is what
          stops the grade from reading as arbitrary. */}
      {confirmations.length > 0 && (
        <span className="center-confirm" title={confirmations.join(', ')}>
          +{confirmations.length} confirming
        </span>
      )}
      <span className="center-time">{formatRelative(anomaly.timestamp)}</span>
    </li>
  )
}

function PredictionRow({ prediction }: { prediction: Prediction }) {
  return (
    <li className="center-row">
      <span className={`severity-badge sev-${prediction.severity}`}>{prediction.severity}</span>
      <span className="center-name">{prediction.subject}</span>
      <span className="center-detail">{prediction.summary}</span>
      <span className="center-time" title="How well a straight line fits the series">
        r² {prediction.r_squared.toFixed(2)}
      </span>
    </li>
  )
}

function IssueRow({ issue }: { issue: Issue }) {
  const trace = (issue.affected_traces ?? [])[0]
  return (
    <li className="center-row">
      <span className="center-count num">{formatCount(issue.occurrence_count)}</span>
      <Link className="center-name" to={`/services/${encodeURIComponent(issue.service)}`}>
        {issue.service}
      </Link>
      <span className="center-detail" title={issue.location}>
        {issue.exception ? `${issue.exception}: ` : ''}
        {issue.message}
      </span>
      {trace && (
        <Link className="center-time" to={`/traces/${trace}`}>
          {shortId(trace)}
        </Link>
      )}
    </li>
  )
}
