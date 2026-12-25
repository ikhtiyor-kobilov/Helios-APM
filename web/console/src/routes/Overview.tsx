import { useMemo } from 'react'
import { Link, useLocation } from 'react-router'

import { DataTable } from '../ui/DataTable'
import { NameSearch, matchesName, useNameQuery } from '../ui/NameSearch'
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
  StatusDot,
} from '../ui/primitives'
import { useQueryState, useWindowResolver } from '../state/query'
import { useResource } from '../hooks/useResource'
import { getServiceTrends } from '../lib/api'
import { alignTrends, totalsOf } from '../lib/trends'
import { Sparkline } from '../charts/Sparkline'
import { UNASSIGNED_APP } from '../lib/app'
import { useAppMembers, useRetiredSending } from '../hooks/useAppMembers'
import { RetiredNote } from './RetiredNote'
import { useI18n } from '../i18n/I18nProvider'
import { formatCount, formatDurationNs, formatPercent, formatRate, formatRelative } from '../lib/format'
import { HEALTH_RANK, HEALTH_VAR, healthOf } from '../lib/health'
import type { Health } from '../lib/health'
import type { ServiceSummary } from '../lib/api'
import { RequestInsight } from '../insight/RequestInsight'
import { RequestScorecard } from '../insight/RequestScorecard'
import { RequestCharts } from '../insight/RequestCharts'
import { ProblemList } from '../insight/ProblemList'
import { NowBand } from './Now'
import './routes.css'
import { WidenRange } from '../ui/WidenRange'

/*
 * The list every incident starts on: what is running, and which of it is
 * unhealthy. Rows are ordered worst-first by default rather than
 * alphabetically — an operator opening this page has a question, not a
 * directory lookup.
 *
 * Above the table: the system's requests graded and charted against a
 * baseline, the problems behind its failures, and NowBand — incidents,
 * firing alerts and burning error budgets — under them. The table stays:
 * "what is broken" and "what exists" are different questions, and this page
 * is where both are asked.
 */

/** The whole system's requests: the ones that entered it, each once. */
const SYSTEM = { entry: true }

interface Row extends ServiceSummary {
  health: Health
}

export function Overview() {
  const { t, tx } = useI18n()
  const { services, range, env, refresh } = useQueryState()
  const resolveWindow = useWindowResolver()
  const { search } = useLocation()
  const [query] = useNameQuery()

  // The shell already holds every service, so an application's list is that
  // one narrowed to its members rather than a second request for the same rows.
  const { app, members } = useAppMembers()
  const retired = useRetiredSending()

  // Memoised: the insight panels refetch when their scope changes identity.
  const insightScope = useMemo(() => (members ? { services: members, entry: true } : SYSTEM), [members])

  // Until the list has been read the totals are unknown, and a zero here is a
  // statement: no calls, no errors, all quiet.
  const read = services.data !== null
  const rows = useMemo<Row[]>(() => {
    const all = services.data?.services ?? []
    // Until the members are known an application shows nothing rather than
    // the whole estate under its name.
    const shown = app ? (members ? all.filter((service) => members.includes(service.name)) : []) : all
    return shown.map((service) => ({ ...service, health: healthOf(service) }))
  }, [services.data, app, members])

  const totals = useMemo(() => {
    let calls = 0
    let errors = 0
    let worstP99 = 0
    let unhealthy = 0
    for (const row of rows) {
      calls += row.calls
      errors += row.errors
      worstP99 = Math.max(worstP99, row.latency.p99_ns)
      if (row.health === 'error' || row.health === 'critical') unhealthy += 1
    }
    return {
      calls,
      errors,
      errorRate: calls > 0 ? errors / calls : 0,
      worstP99,
      unhealthy,
    }
  }, [rows])

  const listed = useMemo(() => rows.filter((row) => matchesName(query, row.name)), [rows, query])

  // Each row's shape over the window, all rows in one request. Best effort:
  // without it the table is the table it always was, minus a column of lines.
  const trends = useResource(
    (signal) => getServiceTrends({ ...resolveWindow(), buckets: 30 }, signal),
    [range.id, env],
    refresh.ms,
  )
  const aligned = useMemo(() => alignTrends(trends.data?.trends ?? [], trends.data ?? undefined), [trends.data])
  const totalTrend = useMemo(() => totalsOf(aligned, rows.map((row) => row.name)), [aligned, rows])

  const columns: Column<Row>[] = [
    {
      key: 'name',
      grow: true,
      header: t('overview.column.service'),
      compare: (a, b) => a.name.localeCompare(b.name),
      render: (row) => (
        <span className="cell-service">
          <StatusDot health={row.health} />
          <span className="cell-name">{row.name}</span>
        </span>
      ),
    },
    {
      key: 'health',
      header: t('overview.column.health'),
      compare: (a, b) => HEALTH_RANK[a.health] - HEALTH_RANK[b.health],
      render: (row) => <HealthBadge health={row.health} />,
    },
    {
      key: 'trend',
      drop: 1,
      header: t('overview.column.trend'),
      render: (row) => {
        const calls = aligned.byService.get(row.name)?.calls
        return calls && calls.length > 1 ? (
          <Sparkline
            values={calls}
            label={t('overview.trend.label', { service: row.name })}
            color={HEALTH_VAR[row.health]}
            width={112}
            height={24}
          />
        ) : (
          <span className="cell-sub">—</span>
        )
      },
    },
    {
      key: 'calls',
      header: t('overview.column.calls'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.calls - b.calls,
      magnitude: (row) => row.calls,
      render: (row) => formatCount(row.calls),
    },
    {
      key: 'rate',
      drop: 3,
      header: t('overview.column.rate'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.calls_per_sec - b.calls_per_sec,
      render: (row) => formatRate(row.calls_per_sec),
    },
    {
      key: 'errors',
      header: t('overview.column.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.error_rate - b.error_rate,
      magnitude: (row) => row.error_rate,
      magnitudeColor: () => 'var(--error)',
      render: (row) => (
        <span className={row.errors > 0 ? 'cell-bad' : undefined}>
          {formatPercent(row.error_rate)}
          <span className="cell-sub"> {formatCount(row.errors)}</span>
        </span>
      ),
    },
    {
      key: 'p50',
      drop: 5,
      header: 'p50',
      numeric: true,
      align: 'right',
      compare: (a, b) => a.latency.p50_ns - b.latency.p50_ns,
      render: (row) => formatDurationNs(row.latency.p50_ns),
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
    {
      key: 'env',
      drop: 2,
      header: t('overview.column.env'),
      render: (row) => (
        <span className="cell-tags">
          {(row.environments ?? []).map((name) => (
            <Pill key={name}>{name}</Pill>
          ))}
        </span>
      ),
    },
    {
      key: 'seen',
      drop: 4,
      header: t('overview.column.seen'),
      align: 'right',
      compare: (a, b) => Date.parse(a.last_seen) - Date.parse(b.last_seen),
      render: (row) => <span className="cell-sub">{formatRelative(row.last_seen)}</span>,
    },
  ]

  return (
    <>
      <PageHeader
        title={t('overview.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {env && <Pill>{env}</Pill>}
            {services.refreshing && <span>{t('common.refreshing')}</span>}
          </>
        }
      />

      <RetiredNote
        retired={retired.retired}
        onRestored={() => {
          retired.reload()
          services.reload()
        }}
      />

      <div className="stat-row">
        <Stat
          label={t('overview.stat.services')}
          value={read ? formatCount(rows.length) : '—'}
          hint={read && t('overview.stat.unhealthy', { count: totals.unhealthy })}
          tone={totals.unhealthy > 0 ? 'error' : undefined}
        />
        <Stat
          label={t('overview.stat.calls')}
          value={read ? formatCount(totals.calls) : '—'}
          hint={t('overview.stat.inWindow')}
          trend={totalTrend.calls}
        />
        <Stat
          label={t('overview.stat.errorRate')}
          value={read ? formatPercent(totals.errorRate) : '—'}
          hint={read && t('overview.stat.failed', { count: formatCount(totals.errors) })}
          tone={read ? healthOf({ calls: totals.calls, error_rate: totals.errorRate }) : undefined}
          trend={totalTrend.errorRate}
        />
        <Stat
          label={t('overview.stat.worstP99')}
          value={read ? formatDurationNs(totals.worstP99) : '—'}
          hint={t('overview.stat.acrossAll')}
        />
      </div>

      {/* First the system's requests — how much, how fast, how many went
          wrong and how — because that is what somebody opening the console
          asks first; then since when, against a baseline. Every number and
          every bar opens the requests behind it. Left out while nothing has
          arrived: empty charts above an empty registry say nothing. */}
      {rows.length > 0 && (
        <RequestInsight
          scope={insightScope}
          title={app && app !== UNASSIGNED_APP ? app : t('overview.allServices')}
        >
          <div className="overview-insight">
            <Panel title={t('overview.requests')} subtitle={t('overview.requests.hint')}>
              <RequestScorecard />
            </Panel>
            <Panel title={t('insight.problems')} subtitle={t('insight.problems.hint')} flush>
              <ProblemList limit={8} />
            </Panel>
          </div>
          <RequestCharts />
        </RequestInsight>
      )}

      {/* Incidents, firing alerts and burning budgets: below the system's
          picture rather than above it, so the page opens on the state of
          everything and the list of what is being handled follows. */}
      <NowBand />

      <Panel
        title={t('overview.registry')}
        subtitle={t('overview.registry.hint')}
        actions={rows.length > 0 ? <NameSearch label={t('list.filter.search')} /> : undefined}
        flush
      >
        {services.loading ? (
          <Spinner label={t('overview.loading')} />
        ) : services.error ? (
          <ErrorState error={services.error} onRetry={services.reload} />
        ) : rows.length === 0 ? (
          <EmptyState
            title={t('overview.empty.title')}
            // The link is inside the sentence rather than bolted to the end of
            // it: the three languages do not put it in the same place.
            hint={tx('overview.empty.hint', {
              link: <Link to="/setup">{t('overview.empty.connect')}</Link>,
            })}
            action={<WidenRange />}
          />
        ) : (
          <DataTable
            caption={t('overview.caption')}
            columns={columns}
            rows={listed}
            rowKey={(row) => row.name}
            initialSort={{ key: 'health', direction: 'desc' }}
            empty={t('list.filter.none')}
            // A link, not a click handler: the service list is how an
            // operator reaches everything else, and opening three services
            // side by side needs ctrl-click to mean what it means everywhere.
            rowHref={(row) => `/services/${encodeURIComponent(row.name)}${search}`}
            linkLabel={(row) => row.name}
          />
        )}
      </Panel>
    </>
  )
}
