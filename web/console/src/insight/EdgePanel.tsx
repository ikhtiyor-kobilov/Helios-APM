import { useMemo } from 'react'

import { getEdgeRED } from '../lib/api'
import type { REDSeries, TopologyEdge, TransactionHealth } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { fillBuckets } from '../charts/buckets'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { EmptyState, ErrorState, Spinner } from '../ui/primitives'
import { formatCount, formatDurationNs, formatPercent, formatRate, formatPerMinute, perMinuteUnit } from '../lib/format'
import { TxHealthBar } from '../transactions/TxHealthBar'
import { TX_STATE_VAR } from '../map/txHealth'
import { WidenRange } from '../ui/WidenRange'

/*
 * One line of the map, picked: the calls one node made to another.
 *
 * The numbers are the edge's own, from the caller's side — what the caller
 * waited for, including the network and the callee's queue — which is why
 * they can differ from the callee's own numbers, and why a slow line into a
 * fast service is the first clue that the problem is between them.
 */

export function EdgePanel({ edge }: { edge: TopologyEdge }) {
  const t = useT()
  const stats: [string, string, boolean][] = [
    [t('map.edge.load'), `${formatPerMinute(edge.calls_per_sec * 60)}${perMinuteUnit()}`, false],
    [t('map.edge.errors'), formatPercent(edge.error_rate), edge.error_rate > 0],
    [t('map.edge.timeouts'), formatPercent(edge.timeout_rate), edge.timeout_rate > 0],
    ['p50', formatDurationNs(edge.latency.p50_ns), false],
    ['p95', formatDurationNs(edge.latency.p95_ns), false],
    ['p99', formatDurationNs(edge.latency.p99_ns), false],
  ]

  return (
    <div className="edge-panel">
      <dl className="edge-stats">
        {stats.map(([label, value, bad]) => (
          <div key={label}>
            <dt>{label}</dt>
            <dd className={bad ? 'num cell-bad' : 'num'}>{value}</dd>
          </div>
        ))}
      </dl>
      {edge.previous && (
        <p className="cell-sub edge-before">
          {t('map.edge.before', {
            load: `${formatPerMinute(edge.previous.calls_per_sec * 60)}${perMinuteUnit()}`,
            errors: formatPercent(edge.previous.error_rate),
            p95: formatDurationNs(edge.previous.latency.p95_ns),
          })}
        </p>
      )}
      <EdgeCharts client={edge.client} server={edge.server} connectionType={edge.connection_type} />
    </div>
  )
}

/** Load, error rate and response time of the calls into `server` — from one
 *  `client`, or with none from every caller the reader may see, which is the
 *  only series a database has. */
export function EdgeCharts({ client, server, connectionType }: { client?: string; server: string; connectionType?: string }) {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()

  const series = useResource<REDSeries>(
    (signal) =>
      getEdgeRED(
        {
          ...resolveWindow(),
          ...(client ? { client } : {}),
          server,
          ...(connectionType ? { connection_type: connectionType } : {}),
          step: range.step,
        },
        signal,
      ),
    [client, server, connectionType, range.id, env],
    refresh.ms,
  )

  const chart = useMemo(() => {
    const points = series.data ? fillBuckets(series.data) : []
    const measured = <T,>(pick: (index: number) => T) => points.map((p, i) => (p.calls > 0 ? pick(i) : null))
    return {
      timestamps: points.map((p) => p.timestamp),
      rate: points.map((p) => p.calls_per_sec),
      errorRate: measured((i) => points[i]!.error_rate),
      p50: measured((i) => points[i]!.latency.p50_ns),
      p95: measured((i) => points[i]!.latency.p95_ns),
    }
  }, [series.data])

  const names = { client: client ?? t('map.edge.everyCaller'), server }
  if (series.loading && !series.data) return <Spinner label={t('series.loading')} />
  if (series.error) return <ErrorState error={series.error} onRetry={series.reload} />
  if (chart.timestamps.length === 0) return <EmptyState title={t('series.empty.title')} hint={t('series.empty.hint')} action={<WidenRange />} />
  return (
    <div className="edge-charts">
      {series.data?.grades && <EdgeGrades grades={series.data.grades} />}
      <TimeSeriesChart
        label={t('map.edge.chart.load', names)}
        height={110}
        timestamps={chart.timestamps}
        format={formatRate}
        series={[{ id: 'rate', label: t('service.chart.rate'), values: chart.rate, color: 'var(--secondary-500)', kind: 'area' }]}
      />
      <TimeSeriesChart
        label={t('map.edge.chart.errors', names)}
        height={110}
        timestamps={chart.timestamps}
        format={formatPercent}
        series={[{ id: 'errors', label: t('service.stat.errorRate'), values: chart.errorRate, color: 'var(--error)', kind: 'area' }]}
      />
      <TimeSeriesChart
        label={t('map.edge.chart.latency', names)}
        height={110}
        timestamps={chart.timestamps}
        format={formatDurationNs}
        series={[
          { id: 'p95', label: 'p95', values: chart.p95, color: 'var(--accent-500)' },
          { id: 'p50', label: 'p50', values: chart.p50, color: 'var(--accent-500)', weight: 'soft' },
        ]}
      />
    </div>
  )
}

const GRADED = ['slow', 'very_slow', 'stalled', 'failed'] as const

/** The line's calls sorted the way a transaction's are — 3×, 5× and 10× this
 *  line's own median over the week before — so "is the slowness on this hop"
 *  is a count, not a reading of two percentiles. With no history there is
 *  nothing to grade against, and every call reading "normal" would be a lie. */
function EdgeGrades({ grades }: { grades: TransactionHealth }) {
  const t = useT()
  if (!grades.baseline_ns) return <p className="cell-sub edge-grades">{t('map.tx.health.none')}</p>
  const calls = grades.normal + grades.slow + grades.very_slow + grades.stalled + grades.failed
  return (
    <div className="edge-grades">
      <TxHealthBar tx={{ calls, health: grades }} />
      <p className="edge-grades-counts">
        {GRADED.filter((state) => grades[state] > 0).map((state) => (
          <span key={state} style={{ color: TX_STATE_VAR[state] }}>
            {formatCount(grades[state])} {t(`tx.state.${state}`)}
          </span>
        ))}
        <span className="cell-sub">{t('map.tx.health.baseline', { duration: formatDurationNs(grades.baseline_ns) })}</span>
      </p>
    </div>
  )
}
