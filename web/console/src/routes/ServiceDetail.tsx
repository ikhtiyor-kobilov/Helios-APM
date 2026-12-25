import { StarButton } from '../watchlist/StarButton'
import { QuickOpen, serviceLinks } from '../windows/QuickOpen'
import { useCanSee } from '../auth/AuthProvider'
import { Link, useLocation, useParams } from 'react-router'
import { useApplicationOf } from '../hooks/useAppMembers'
import { serviceMapTarget } from '../lib/app'

import { getRED, getService } from '../lib/api'
import type { Dependency, OperationSummary, REDPoint, ServiceDetail as ServiceDetailData } from '../lib/api'
import { ApiError } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { REDCharts } from '../charts/REDCharts'
import { RootCausePanel } from '../rca/RootCausePanel'
import { LatencyPanel } from '../analysis/LatencyPanel'
import { ErrorClasses } from '../analysis/ErrorClasses'
import { Instances } from '../analysis/Instances'
import { Profiles } from '../analysis/Profiles'
import { Releases } from '../analysis/Releases'
import { BusinessPanel } from '../analysis/BusinessImpact'
import { Sections } from '../ui/Sections'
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
import { healthOf } from '../lib/health'
import './routes.css'
import { WidenRange } from '../ui/WidenRange'

/*
 * One service: its numbers on every tab, and one tab per question after them —
 * how is it doing, why, how slow, what fails, for whom, on which instance and
 * build, through which endpoints, and who is on either side of it.
 */

/** The tabs that are a section's data. */
const TAB_SECTION: Record<string, string> = { why: 'rca', latency: 'traces', errors: 'errors' }

export function ServiceDetail() {
  const t = useT()
  const { name = '' } = useParams()
  const { search } = useLocation()
  // The map is its application's, which need not be the one selected.
  const owner = useApplicationOf(name)
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()

  const detail = useResource<ServiceDetailData>(
    (signal) => getService(name, resolveWindow(), signal),
    [name, range.id, env],
    refresh.ms,
  )

  // The tiles' trends: the same series the dashboard tab draws, cut coarse —
  // thirty buckets are a shape, and a shape is all a tile has room for.
  const trend = useResource(
    (signal) => {
      const window = resolveWindow()
      const span = Date.parse(window.to) - Date.parse(window.from)
      const step = `${Math.max(60, Math.ceil(span / 30 / 60_000) * 60)}s`
      return getRED({ ...window, service: name, step }, signal).catch(() => null)
    },
    [name, range.id, env],
    refresh.ms,
  )
  const points = trend.data?.points ?? []
  const trendOf = (pick: (point: REDPoint) => number) => (points.length > 1 ? points.map(pick) : undefined)

  const canSee = useCanSee()
  const shownTabs = <T extends { id: string }>(tabs: T[]) => tabs.filter((tab) => canSee(TAB_SECTION[tab.id]))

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
              hint={t('service.empty.hint')} action={<WidenRange />}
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
        title={
          <span className="title-with-star">
            {name}
            <StarButton name={name} />
          </span>
        }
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
            <Link
              className="button"
              to={serviceMapTarget(name, owner, search)}
            >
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

      <QuickOpen links={serviceLinks(name)} />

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
              // The rate's shape: a count falls in the minute still being counted.
              trend={trendOf((point) => point.calls_per_sec)}
            />
            <Stat
              label={t('service.stat.rate')}
              value={formatRate(detail.data?.calls_per_sec ?? 0)}
              hint={t('service.stat.serverSpans')}
              trend={trendOf((point) => point.calls_per_sec)}
            />
            <Stat
              label={t('service.stat.errorRate')}
              value={formatPercent(detail.data?.error_rate ?? 0)}
              hint={t('service.stat.failed', { count: formatCount(detail.data?.errors ?? 0) })}
              tone={health}
              trend={trendOf((point) => point.error_rate)}
            />
            <Stat
              label="p95"
              value={formatDurationNs(detail.data?.latency.p95_ns ?? 0)}
              hint={`p99 ${formatDurationNs(detail.data?.latency.p99_ns ?? 0)}`}
              trend={trendOf((point) => point.latency.p95_ns)}
            />
          </div>

          {/* Only the summary above stays on every tab; each question below
              it is a tab of its own, so none of them waits under the fold. */}
          <Sections
            label={name}
            sections={shownTabs([
              {
                id: 'dashboard',
                label: t('map.tab.dashboard'),
                content: <REDCharts service={name} subject={name} />,
              },
              // Why, one tab from what: the rollup above says something is
              // wrong, and this says what to look at next.
              { id: 'why', label: t('rca.title'), content: <RootCausePanel service={name} /> },
              // p99 says that something is slow; the heatmap is where the
              // reader finds out which spans and what they have in common.
              { id: 'latency', label: t('latency.title'), content: <LatencyPanel service={name} /> },
              // What the failure is — the question after "how much is failing".
              { id: 'errors', label: t('nav.errors'), content: <ErrorClasses service={name} refreshMs={refresh.ms} /> },
              // Who that touched and what it was worth.
              { id: 'business', label: t('business.title'), content: <BusinessPanel service={name} refreshMs={refresh.ms} /> },
              // Every number elsewhere is the pool's, which hides one bad pod
              // among nineteen good ones.
              { id: 'instances', label: t('instances.title'), content: <Instances service={name} refreshMs={refresh.ms} calls={detail.data?.calls} /> },
              // Where the CPU and the memory go, from the pprof files it sends.
              { id: 'profiles', label: t('profiles.title'), content: <Profiles service={name} refreshMs={refresh.ms} /> },
              // A deploy blends two versions for minutes; this separates them.
              { id: 'releases', label: t('releases.title'), content: <Releases key={name} service={name} refreshMs={refresh.ms} /> },
              {
                id: 'operations',
                label: t('service.operations'),
                count: operations.length,
                content: (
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
                ),
              },
              {
                id: 'dependencies',
                label: t('section.dependencies'),
                count: upstreams.length + downstreams.length,
                content: (
                  <div className="chart-grid-2">
                    <Panel title={t('service.callers')} subtitle={t('service.callers.hint')} flush>
                      <DependencyTable rows={upstreams} search={search} empty={t('service.callers.empty')} />
                    </Panel>
                    <Panel title={t('service.dependencies')} subtitle={t('service.dependencies.hint')} flush>
                      <DependencyTable rows={downstreams} search={search} empty={t('service.dependencies.empty')} />
                    </Panel>
                  </div>
                ),
              },
            ])}
          />
        </>
      )}
    </>
  )
}

/** Shows the chart, or why it is not there. Repeated three times otherwise. */
/* A function of `t` rather than a module constant: the headers are strings
   the reader has chosen a language for, and a constant is built once at import
   time when no locale has been resolved yet. */
const operationColumns = (t: (key: string) => string): Column<OperationSummary>[] => [
  {
    key: 'name',
    grow: true,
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
    magnitude: (row) => row.calls,
    render: (row) => formatCount(row.calls),
  },
  {
    key: 'errors',
    header: t('service.errors'),
    numeric: true,
    align: 'right',
    compare: (a, b) => a.error_rate - b.error_rate,
    magnitude: (row) => row.error_rate,
    magnitudeColor: () => 'var(--error)',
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
    drop: 1,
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
      grow: true,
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
      magnitude: (row) => row.calls,
      render: (row) => formatCount(row.calls),
    },
    {
      key: 'errors',
      header: t('service.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.error_rate - b.error_rate,
      magnitude: (row) => row.error_rate,
      magnitudeColor: () => 'var(--error)',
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
