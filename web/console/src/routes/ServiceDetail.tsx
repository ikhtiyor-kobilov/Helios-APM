import { useMemo } from 'react'
import { Link, useLocation, useParams } from 'react-router'

import { getAnnotations, getRED, getService } from '../lib/api'
import type { Dependency, OperationSummary, REDSeries, ServiceDetail as ServiceDetailData } from '../lib/api'
import { ApiError } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import type { ChartMarker } from '../charts/TimeSeriesChart'
import { RootCausePanel } from '../rca/RootCausePanel'
import { LatencyPanel } from '../analysis/LatencyPanel'
import { ErrorClasses } from '../analysis/ErrorClasses'
import { Instances } from '../analysis/Instances'
import { Releases } from '../analysis/Releases'
import { BusinessPanel } from '../analysis/BusinessImpact'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import {
  EmptyState,
  ErrorState,
  HealthBadge,
  PageHeader,
  Panel,
  Pill,
  Spinner,
  Stat,
} from '../ui/primitives'
import { formatCount, formatDurationNs, formatPercent, formatRate, formatRelative } from '../lib/format'
import { healthOf, HEALTH_THRESHOLDS } from '../lib/health'
import './routes.css'

/*
 * One service, in the order the questions are asked: is it healthy, what is it
 * doing, which of its endpoints is doing it, and who is on either side of it.
 *
 * The three charts share an x axis and each keep their own y axis. Throughput,
 * error rate and latency have nothing in common as numbers, and putting two of
 * them on one pair of axes would draw a relationship the data does not claim.
 */

const THROUGHPUT = 'var(--solar-500)'
const LATENCY = 'var(--plasma-500)'
const ERRORS = 'var(--error)'

export function ServiceDetail() {
  const t = useT()
  const { name = '' } = useParams()
  const { search } = useLocation()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()

  const detail = useResource<ServiceDetailData>(
    (signal) => getService(name, resolveWindow(), signal),
    [name, range.id, env],
    refresh.ms,
  )

  const series = useResource<REDSeries>(
    (signal) => getRED({ ...resolveWindow(), service: name, step: range.step }, signal),
    [name, range.id, env],
    refresh.ms,
  )

  // The markers under the charts. Annotations are fetched separately from the
  // series because they are control-plane rows on a different clock: a chart
  // that reloaded its data every time somebody wrote a note would flicker for
  // everybody watching it.
  const annotations = useResource(
    (signal) => getAnnotations({ ...resolveWindow(), service: name }, signal),
    [name, range.id, env],
    refresh.ms,
  )

  const markers = useMemo<ChartMarker[]>(
    () =>
      (annotations.data?.annotations ?? []).map((annotation) => ({
        id: String(annotation.id),
        at: annotation.occurred_at,
        ...(annotation.ends_at ? { until: annotation.ends_at } : {}),
        // The author is part of the label: "rolled back" without a name is a
        // note nobody can follow up on.
        label: [annotation.kind, annotation.text, annotation.author && `— ${annotation.author}`]
          .filter(Boolean)
          .join(' '),
      })),
    [annotations.data],
  )

  // A bucket with no calls has no error rate and no latency to report. Zero
  // would be a measurement; null is the truth, and the chart leaves a gap.
  const chart = useMemo(() => {
    const points = series.data?.points ?? []
    const measured = <T,>(pick: (index: number) => T) =>
      points.map((point, index) => (point.calls > 0 ? pick(index) : null))

    return {
      timestamps: points.map((point) => point.timestamp),
      rate: points.map((point) => point.calls_per_sec),
      errorRate: measured((index) => points[index]!.error_rate),
      p50: measured((index) => points[index]!.latency.p50_ns),
      p95: measured((index) => points[index]!.latency.p95_ns),
      p99: measured((index) => points[index]!.latency.p99_ns),
    }
  }, [series.data])

  const operations = detail.data?.operations ?? []
  const upstreams = detail.data?.upstreams ?? []
  const downstreams = detail.data?.downstreams ?? []
  const health = detail.data ? healthOf(detail.data) : 'idle'

  if (detail.error) {
    const missing = detail.error instanceof ApiError && detail.error.status === 404
    return (
      <>
        <PageHeader title={name} />
        {missing ? (
          <Panel>
            <EmptyState
              title={t('service.empty.title', { name })}
              hint={t('service.empty.hint')}
            />
          </Panel>
        ) : (
          <Panel>
            <ErrorState error={detail.error} onRetry={detail.reload} />
          </Panel>
        )}
      </>
    )
  }

  return (
    <>
      <PageHeader
        title={name}
        meta={
          <>
            {detail.data && <HealthBadge health={health} />}
            <span>{range.label.toLowerCase()}</span>
            {(detail.data?.environments ?? []).map((environment) => (
              <Pill key={environment}>{environment}</Pill>
            ))}
            {(detail.data?.versions ?? []).map((version) => (
              <Pill key={version}>{version}</Pill>
            ))}
            {detail.data && (
              <span>{t('service.lastSpan', { when: formatRelative(detail.data.last_seen) })}</span>
            )}
          </>
        }
        actions={
          <>
            <Link className="button" to={{ pathname: '/map', search: withParam(search, 'service', name) }}>
              {t('service.onMap')}
            </Link>
            <Link className="button" to={{ pathname: '/traces', search: withParam(search, 'service', name) }}>
              {t('service.itsTraces')}
            </Link>
            <Link className="button" to={{ pathname: '/changes', search: withParam(search, 'service', name) }}>
              {t('service.whatChanged')}
            </Link>
          </>
        }
      />

      {detail.loading ? (
        <Panel>
          <Spinner label={t('service.loading', { name })} />
        </Panel>
      ) : (
        <>
          <div className="stat-row">
            <Stat
              label={t('service.stat.calls')}
              value={formatCount(detail.data?.calls ?? 0)}
              hint={t('service.stat.inWindow')}
            />
            <Stat
              label={t('service.stat.rate')}
              value={formatRate(detail.data?.calls_per_sec ?? 0)}
              hint={t('service.stat.serverSpans')}
            />
            <Stat
              label={t('service.stat.errorRate')}
              value={formatPercent(detail.data?.error_rate ?? 0)}
              hint={t('service.stat.failed', { count: formatCount(detail.data?.errors ?? 0) })}
              tone={health}
            />
            <Stat
              label="p95"
              value={formatDurationNs(detail.data?.latency.p95_ns ?? 0)}
              hint={`p99 ${formatDurationNs(detail.data?.latency.p99_ns ?? 0)}`}
            />
          </div>

          {/* Why comes before what: during an incident the rollup above says
              something is wrong, and this says what to look at next. */}
          <RootCausePanel service={name} />

          <div className="chart-grid-2">
            <Panel title={t('service.throughput')} subtitle={t('service.throughput.hint')}>
              <ChartBody resource={series}>
                <TimeSeriesChart
                  label={t('service.chart.rateLabel', { name })}
                  timestamps={chart.timestamps}
                  markers={markers}
                  format={formatRate}
                  series={[
                    {
                      id: 'rate',
                      label: t('service.chart.rate'),
                      values: chart.rate,
                      color: THROUGHPUT,
                      kind: 'area',
                    },
                  ]}
                />
              </ChartBody>
            </Panel>

            <Panel title={t('service.errors')} subtitle={t('service.errors.hint')}>
              <ChartBody resource={series}>
                <TimeSeriesChart
                  label={t('service.chart.errorLabel', { name })}
                  timestamps={chart.timestamps}
                  markers={markers}
                  format={formatPercent}
                  reference={{ value: HEALTH_THRESHOLDS.warn, label: t('service.degraded') }}
                  series={[
                    {
                      id: 'errors',
                      label: t('service.stat.errorRate'),
                      values: chart.errorRate,
                      color: ERRORS,
                      kind: 'area',
                    },
                  ]}
                />
              </ChartBody>
            </Panel>
          </div>

          <Panel title={t('service.latency')} subtitle={t('service.latency.hint')}>
            <ChartBody resource={series}>
              <TimeSeriesChart
                label={t('service.chart.latencyLabel', { name })}
                height={200}
                timestamps={chart.timestamps}
                markers={markers}
                format={formatDurationNs}
                band={{ label: 'p50–p99', lower: chart.p50, upper: chart.p99, color: LATENCY }}
                series={[
                  { id: 'p95', label: 'p95', values: chart.p95, color: LATENCY },
                  { id: 'p50', label: 'p50', values: chart.p50, color: LATENCY, weight: 'soft' },
                  { id: 'p99', label: 'p99', values: chart.p99, color: LATENCY, weight: 'soft' },
                ]}
              />
            </ChartBody>
          </Panel>

          {/* The distribution sits under the percentiles on purpose: p99 says
              that something is slow, and the heatmap under it is where the
              reader finds out which spans and what they have in common. */}
          <LatencyPanel service={name} />

          {/* Under the error rate, because the chart above says how much is
              failing and this says what the failure is — which is the next
              question every time, and the one that used to need the trace
              list and a guess at a filter. */}
          <ErrorClasses service={name} refreshMs={refresh.ms} />

          {/* Who that touched and what it was worth — only when the spans say
              who and how much. */}
          <BusinessPanel service={name} refreshMs={refresh.ms} />

          {/* And who was serving it. Every number above this is the pool's,
              which is exactly what hides one bad pod among nineteen good
              ones. */}
          <Instances service={name} refreshMs={refresh.ms} />

          {/* And which build. A deploy moves traffic between two versions over
              minutes, so every chart above is a blend of both; this separates
              them and says, per operation, whether the new one is worse. */}
          <Releases key={name} service={name} refreshMs={refresh.ms} />

          <Panel title={t('service.operations')} subtitle={t('service.operations.hint')} flush>
            {operations.length === 0 ? (
              <EmptyState title={t('service.operations.empty')} />
            ) : (
              <DataTable
                caption={t('service.operations.caption', { name })}
                columns={operationColumns(t)}
                rows={operations}
                rowKey={(row) => `${row.kind}:${row.name}`}
                initialSort={{ key: 'calls', direction: 'desc' }}
              />
            )}
          </Panel>

          <div className="chart-grid-2">
            <Panel title={t('service.callers')} subtitle={t('service.callers.hint')} flush>
              <DependencyTable
                rows={upstreams}
                search={search}
                empty={t('service.callers.empty')}
              />
            </Panel>
            <Panel
              title={t('service.dependencies')}
              subtitle={t('service.dependencies.hint')}
              flush
            >
              <DependencyTable
                rows={downstreams}
                search={search}
                empty={t('service.dependencies.empty')}
              />
            </Panel>
          </div>
        </>
      )}
    </>
  )
}

/** Shows the chart, or why it is not there. Repeated three times otherwise. */
function ChartBody({
  resource,
  children,
}: {
  resource: { loading: boolean; error: Error | null; reload: () => void; data: REDSeries | null }
  children: React.ReactNode
}) {
  const t = useT()
  if (resource.loading) return <Spinner label={t('series.loading')} />
  if (resource.error) return <ErrorState error={resource.error} onRetry={resource.reload} />
  if ((resource.data?.points.length ?? 0) === 0) {
    return <EmptyState title={t('series.empty.title')} hint={t('series.empty.hint')} />
  }
  return <>{children}</>
}

/* A function of `t` rather than a module constant: the headers are strings
   the reader has chosen a language for, and a constant is built once at import
   time when no locale has been resolved yet. */
const operationColumns = (t: (key: string) => string): Column<OperationSummary>[] => [
  {
    key: 'name',
    header: t('column.operation'),
    compare: (a, b) => a.name.localeCompare(b.name),
    render: (row) => (
      <span className="cell-service">
        <span className="cell-name">{row.name}</span>
        <span className="cell-sub">{row.kind}</span>
      </span>
    ),
  },
  {
    key: 'calls',
    header: t('service.stat.calls'),
    numeric: true,
    align: 'right',
    compare: (a, b) => a.calls - b.calls,
    render: (row) => formatCount(row.calls),
  },
  {
    key: 'errors',
    header: t('service.errors'),
    numeric: true,
    align: 'right',
    compare: (a, b) => a.error_rate - b.error_rate,
    render: (row) => (
      <span className={row.errors > 0 ? 'cell-bad' : undefined}>{formatPercent(row.error_rate)}</span>
    ),
  },
  {
    key: 'p95',
    header: 'p95',
    numeric: true,
    align: 'right',
    compare: (a, b) => a.latency.p95_ns - b.latency.p95_ns,
    render: (row) => formatDurationNs(row.latency.p95_ns),
  },
  {
    key: 'p99',
    header: 'p99',
    numeric: true,
    align: 'right',
    compare: (a, b) => a.latency.p99_ns - b.latency.p99_ns,
    render: (row) => formatDurationNs(row.latency.p99_ns),
  },
]

function DependencyTable({
  rows,
  search,
  empty,
}: {
  rows: Dependency[]
  search: string
  empty: string
}) {
  const t = useT()
  if (rows.length === 0) return <EmptyState title={empty} />

  const columns: Column<Dependency>[] = [
    {
      key: 'service',
      header: t('common.service'),
      compare: (a, b) => a.service.localeCompare(b.service),
      render: (row) => (
        <span className="cell-service">
          <Link className="cell-link" to={{ pathname: `/services/${encodeURIComponent(row.service)}`, search }}>
            {row.service}
          </Link>
          <span className="cell-sub">{row.connection_type}</span>
        </span>
      ),
    },
    {
      key: 'calls',
      header: t('service.stat.calls'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.calls - b.calls,
      render: (row) => formatCount(row.calls),
    },
    {
      key: 'errors',
      header: t('service.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.error_rate - b.error_rate,
      render: (row) => (
        <span className={row.errors > 0 ? 'cell-bad' : undefined}>{formatPercent(row.error_rate)}</span>
      ),
    },
    {
      key: 'p95',
      header: 'p95',
      numeric: true,
      align: 'right',
      compare: (a, b) => a.latency.p95_ns - b.latency.p95_ns,
      render: (row) => formatDurationNs(row.latency.p95_ns),
    },
  ]

  return (
    <DataTable
      caption={t('service.neighbours.caption')}
      columns={columns}
      rows={rows}
      rowKey={(row) => `${row.service}:${row.connection_type}`}
      initialSort={{ key: 'calls', direction: 'desc' }}
    />
  )
}

/** Keeps the window and environment while setting one more parameter. */
function withParam(search: string, key: string, value: string): string {
  const params = new URLSearchParams(search)
  params.set(key, value)
  return `?${params.toString()}`
}
