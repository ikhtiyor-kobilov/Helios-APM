import { useMemo } from 'react'
import { Link, useLocation } from 'react-router'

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
  StatusDot,
} from '../ui/primitives'
import { useQueryState } from '../state/query'
import { formatCount, formatDurationNs, formatPercent, formatRate, formatRelative } from '../lib/format'
import { HEALTH_RANK, healthOf } from '../lib/health'
import type { Health } from '../lib/health'
import type { ServiceSummary } from '../lib/api'
import './routes.css'

/*
 * The list every incident starts on: what is running, and which of it is
 * unhealthy. Rows are ordered worst-first by default rather than
 * alphabetically — an operator opening this page has a question, not a
 * directory lookup.
 */

interface Row extends ServiceSummary {
  health: Health
}

export function Overview() {
  const { services, range, env } = useQueryState()
  const { search } = useLocation()

  const rows = useMemo<Row[]>(
    () => (services.data?.services ?? []).map((service) => ({ ...service, health: healthOf(service) })),
    [services.data],
  )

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

  const columns: Column<Row>[] = [
    {
      key: 'name',
      header: 'Service',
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
      header: 'Health',
      compare: (a, b) => HEALTH_RANK[a.health] - HEALTH_RANK[b.health],
      render: (row) => <HealthBadge health={row.health} />,
    },
    {
      key: 'calls',
      header: 'Calls',
      numeric: true,
      align: 'right',
      compare: (a, b) => a.calls - b.calls,
      render: (row) => formatCount(row.calls),
    },
    {
      key: 'rate',
      header: 'Rate',
      numeric: true,
      align: 'right',
      compare: (a, b) => a.calls_per_sec - b.calls_per_sec,
      render: (row) => formatRate(row.calls_per_sec),
    },
    {
      key: 'errors',
      header: 'Errors',
      numeric: true,
      align: 'right',
      compare: (a, b) => a.error_rate - b.error_rate,
      render: (row) => (
        <span className={row.errors > 0 ? 'cell-bad' : undefined}>
          {formatPercent(row.error_rate)}
          <span className="cell-sub"> {formatCount(row.errors)}</span>
        </span>
      ),
    },
    {
      key: 'p50',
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
      header: 'Environment',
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
      header: 'Last seen',
      align: 'right',
      compare: (a, b) => Date.parse(a.last_seen) - Date.parse(b.last_seen),
      render: (row) => <span className="cell-sub">{formatRelative(row.last_seen)}</span>,
    },
  ]

  return (
    <>
      <PageHeader
        title="Services"
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {env && <Pill>{env}</Pill>}
            {services.refreshing && <span>refreshing…</span>}
          </>
        }
      />

      <div className="stat-row">
        <Stat label="Services" value={formatCount(rows.length)} hint={`${totals.unhealthy} unhealthy`} />
        <Stat label="Calls" value={formatCount(totals.calls)} hint="in this window" />
        <Stat
          label="Error rate"
          value={formatPercent(totals.errorRate)}
          hint={`${formatCount(totals.errors)} failed calls`}
          tone={healthOf({ calls: totals.calls, error_rate: totals.errorRate })}
        />
        <Stat label="Worst p99" value={formatDurationNs(totals.worstP99)} hint="across all services" />
      </div>

      <Panel
        title="Service registry"
        subtitle="Click a service for its charts, operations and neighbours."
        flush
      >
        {services.loading ? (
          <Spinner label="Loading services" />
        ) : services.error ? (
          <ErrorState error={services.error} onRetry={services.reload} />
        ) : rows.length === 0 ? (
          <EmptyState
            title="No spans arrived in this window"
            hint={
              <>
                Widen the window or clear the environment filter. If nothing has
                ever arrived, <Link to="/setup">connect a service</Link> — it
                issues a key and says whether the first span landed.
              </>
            }
          />
        ) : (
          <DataTable
            caption="Services with their rate, error and duration rollup"
            columns={columns}
            rows={rows}
            rowKey={(row) => row.name}
            initialSort={{ key: 'health', direction: 'desc' }}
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
