import { Link } from 'react-router'

import { getLogCoverage, getLogs } from '../lib/api'
import type { LogCoverage, LogsResponse } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { EmptyState, ErrorState, Panel, Spinner } from '../ui/primitives'
import { formatClock } from '../lib/format'
import '../routes/logs.css'
import { useT } from '../i18n/I18nProvider'

/*
 * What the processes said inside this trace.
 *
 * This is the correlation the log pillar exists for, and it is on the trace
 * page rather than the other way round: somebody arrives here from a slow or
 * failed request and the next question is always "what did it say".
 *
 * The window is deliberately not the console's: a trace has its own start and
 * end, and asking for the last fifteen minutes of logs beside a trace from an
 * hour ago would show nothing and look broken. The API bounds the query by the
 * trace id, and the range here is only wide enough to contain it.
 */

/** How far either side of a trace to look. A log line is written inside the
 *  span that emitted it, but clocks disagree and a collector batches, so a
 *  strict window would drop exactly the lines somebody came here to read. */
const SLACK_MS = 5 * 60 * 1000

export function TraceLogs({
  traceId,
  spanId,
  start,
  end,
  services = [],
}: {
  traceId: string
  spanId?: string | null
  start?: string
  end?: string
  /** The trace's services: with no line found, each is asked why. */
  services?: readonly string[]
}) {
  const t = useT()
  const from = new Date((start ? Date.parse(start) : Date.now()) - SLACK_MS).toISOString()
  const to = new Date((end ? Date.parse(end) : Date.now()) + SLACK_MS).toISOString()

  const logs = useResource<LogsResponse>(
    (signal) => getLogs({ from, to, trace_id: traceId, limit: 200 }, signal),
    [traceId, from, to],
  )

  const lines = logs.data?.lines ?? []
  // No line: say for each service which of the three reasons it is, because
  // each has its own fix, instead of listing them all as possibilities.
  const quiet = !logs.loading && !logs.error && lines.length === 0 && services.length > 0
  const coverage = useResource(
    (signal) => (quiet ? getLogCoverage({ from, to, service: services }, signal).catch(() => null) : Promise.resolve(null)),
    [quiet, from, to, services.join('|')],
  )
  // Newest first is right for a stream and wrong for a trace: here the reader
  // is following one request forward through time.
  const ordered = [...lines].reverse()

  return (
    <Panel
      title={t('traceLogs.title')}
      subtitle={t('traceLogs.subtitle')}
      actions={
        <Link className="log-pattern-link" to={`/logs?trace_id=${encodeURIComponent(traceId)}`}>
          {t('traceLogs.openStream')}
        </Link>
      }
    >
      {logs.error ? (
        <ErrorState error={logs.error} onRetry={logs.reload} />
      ) : logs.loading ? (
        <Spinner label={t('logs.loading')} />
      ) : ordered.length === 0 ? (
        <EmptyState
          title={t('traceLogs.empty.title')}
          hint={<CoverageReasons coverage={coverage.data?.coverage} services={services} fallback={t('traceLogs.empty.hint')} />}
        />
      ) : (
        <ol className="log-list">
          {ordered.map((line, index) => (
            <li
              key={`${line.timestamp}-${index}`}
              className={`log-row log-level-${line.level}${
                spanId && line.span_id === spanId ? ' log-row-selected' : ''
              }`}
            >
              <div className="log-line log-line-static">
                <time className="log-time">{formatClock(line.timestamp)}</time>
                <span className="log-badge">{line.level}</span>
                <span className="log-service">{line.service}</span>
                <span className="log-body">{line.body}</span>
              </div>
            </li>
          ))}
        </ol>
      )}
    </Panel>
  )
}

function CoverageReasons({
  coverage,
  services,
  fallback,
}: {
  coverage: Record<string, LogCoverage> | undefined
  services: readonly string[]
  fallback: string
}) {
  const t = useT()
  const known = services.filter((service) => coverage?.[service])
  if (!coverage || known.length === 0) return <>{fallback}</>
  const fixes = [...new Set(known.map((service) => coverage[service]).filter((reason) => reason !== 'no_error'))]
  return (
    <span className="trace-logs-why">
      {known.map((service) => (
        <span key={service} className="trace-logs-reason">
          {t(`traceLogs.why.${coverage[service]}`, { service })}
        </span>
      ))}
      {fixes.map((reason) => (
        <span key={reason} className="trace-logs-fix">
          {t(`failure.logs.fix.${reason}`)}
        </span>
      ))}
    </span>
  )
}
