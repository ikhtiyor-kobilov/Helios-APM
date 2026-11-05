import { useCallback, useMemo } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router'

import { getIncidents, getSLOs, getTopology } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAppMembers } from '../hooks/useAppMembers'
import { useAuth } from '../auth/AuthProvider'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { useI18n } from '../i18n/I18nProvider'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner, StatusDot } from '../ui/primitives'
import { NameSearch, matchesName, useNameQuery } from '../ui/NameSearch'
import { formatBudget, formatCount, formatDurationNs, formatPercent, formatRate } from '../lib/format'
import { healthOf } from '../lib/health'
import { useTierNodes } from '../map/useTierNodes'
import { Instances } from '../analysis/Instances'
import { tierRows } from './tierRows'
import type { TierRow } from './tierRows'
import '../transactions/transactions.css'
import './routes.css'

/*
 * Tiers & nodes: the services an application is made of, and the processes
 * behind each one.
 *
 * A tier is a service's pool; a node is one process in it, and only where the
 * telemetry named one (service.instance.id, host.name, container.id) — the API
 * never invents an identity for a span that did not carry one. Picking a tier
 * opens its nodes beneath the table, with the denominator said: the tier's
 * numbers are the pool's, the node rows are each process's own.
 */

export function Tiers() {
  const { t, tn } = useI18n()
  const { can } = useAuth()
  const { search } = useLocation()
  const resolveWindow = useAppWindowResolver()
  const { services, range, env, app, refresh } = useQueryState()
  const { members } = useAppMembers()
  const [query] = useNameQuery()
  const [params, setParams] = useSearchParams()
  const picked = params.get('tier') ?? ''
  const pick = useCallback(
    (name: string) =>
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (name && name !== picked) next.set('tier', name)
          else next.delete('tier')
          return next
        },
        { replace: true },
      ),
    [setParams, picked],
  )

  const nodes = useTierNodes(refresh.ms)
  // Side reads: each fails on its own (a permission, an older server) and
  // leaves its column empty rather than the page.
  const topology = useResource((signal) => getTopology(resolveWindow(), signal).catch(() => null), [range.id, env, app], refresh.ms)
  // The permissions are dependencies: the principal arrives after the first
  // render, and a read skipped then must happen once it is known.
  const readSLOs = can('slo:read')
  const readIncidents = can('incidents:read')
  const slos = useResource(
    (signal) => (readSLOs ? getSLOs(signal, app || undefined).catch(() => null) : Promise.resolve(null)),
    [app, readSLOs],
    refresh.ms,
  )
  const incidents = useResource(
    (signal) => (readIncidents ? getIncidents({ limit: 200 }, signal).catch(() => null) : Promise.resolve(null)),
    [readIncidents],
    refresh.ms,
  )

  const rows = useMemo(() => {
    const all = services.data?.services ?? []
    // Under an application, nothing until its members are known.
    const own = app ? (members ? all.filter((s) => members.includes(s.name)) : []) : all
    return tierRows(
      own.filter((s) => matchesName(query, s.name)),
      topology.data?.edges ?? null,
      slos.data ? (slos.data.slos ?? []) : null,
      incidents.data ? (incidents.data.incidents ?? []) : null,
    )
  }, [services.data, app, members, query, topology.data, slos.data, incidents.data])

  const columns: Column<TierRow>[] = [
    {
      key: 'name',
      header: t('tiers.column.tier'),
      compare: (a, b) => a.name.localeCompare(b.name),
      render: (row) => (
        <span className="tx-row-name">
          <StatusDot health={healthOf(row)} />
          <span className="tx-row-text">
            <Link className="cell-name" to={{ pathname: `/services/${encodeURIComponent(row.name)}`, search }} onClick={(e) => e.stopPropagation()}>
              {row.name}
            </Link>
            <span className="cell-sub">{[...(row.environments ?? []), ...(row.versions ?? [])].join(' · ') || '—'}</span>
          </span>
        </span>
      ),
    },
    {
      key: 'nodes',
      header: t('tiers.column.nodes'),
      numeric: true,
      align: 'right',
      compare: (a, b) => (nodes.get(a.name)?.total ?? 0) - (nodes.get(b.name)?.total ?? 0),
      render: (row) => {
        const n = nodes.get(row.name)
        if (!n) return <span className="cell-sub">—</span>
        const bad = n.error + n.critical
        return (
          <span title={t('tiers.nodes.title', { ok: n.ok, warn: n.warn, bad, idle: n.idle })}>
            {formatCount(n.total)}
            {bad > 0 && <span className="cell-bad"> · {t('tiers.nodes.bad', { count: bad })}</span>}
          </span>
        )
      },
    },
    {
      key: 'rate',
      header: t('txs.column.rate'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.calls - b.calls,
      render: (row) => formatRate(row.calls_per_sec),
    },
    {
      key: 'errors',
      header: t('txs.column.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.error_rate - b.error_rate,
      render: (row) => <span className={row.errors > 0 ? 'cell-bad' : undefined}>{formatPercent(row.error_rate)}</span>,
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
      key: 'budget',
      header: t('tiers.column.budget'),
      numeric: true,
      align: 'right',
      compare: (a, b) => (a.budget ?? 2) - (b.budget ?? 2),
      render: (row) =>
        row.budget === null ? (
          <span className="cell-sub">—</span>
        ) : (
          <span className={row.budget <= 0 ? 'cell-bad' : undefined}>{formatBudget(row.budget)}</span>
        ),
    },
    {
      key: 'incidents',
      header: t('tiers.column.incidents'),
      numeric: true,
      align: 'right',
      compare: (a, b) => (a.incidents ?? 0) - (b.incidents ?? 0),
      render: (row) =>
        row.incidents === null ? (
          <span className="cell-sub">—</span>
        ) : (
          <span className={row.incidents > 0 ? 'cell-bad' : undefined}>{formatCount(row.incidents)}</span>
        ),
    },
    {
      key: 'deps',
      header: t('tiers.column.dependencies'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.dependencies - b.dependencies,
      render: (row) => (topology.data ? formatCount(row.dependencies) : <span className="cell-sub">—</span>),
    },
  ]

  const tier = rows.find((row) => row.name === picked)
  const loading = services.loading && !services.data

  return (
    <>
      <PageHeader
        title={t('tiers.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {env && <Pill>{env}</Pill>}
            {!loading && <span>{tn('apps.tierCount', rows.length)}</span>}
          </>
        }
        actions={<NameSearch />}
      />

      <Panel title={t('tiers.tiers')} subtitle={t('tiers.tiers.hint')} flush>
        {loading || (app && !members) ? (
          <Spinner label={t('tiers.loading')} />
        ) : services.error ? (
          <ErrorState error={services.error} onRetry={services.reload} />
        ) : rows.length === 0 ? (
          <EmptyState title={t('tiers.none')} />
        ) : (
          <DataTable
            caption={t('tiers.tiers')}
            columns={columns}
            rows={rows}
            rowKey={(row) => row.name}
            onRowClick={(row) => pick(row.name)}
            isRowActive={(row) => row.name === picked}
            initialSort={{ key: 'rate', direction: 'desc' }}
            pageSize={50}
          />
        )}
      </Panel>

      {tier ? (
        <>
          <p className="section-hint">{t('tiers.denominator', { name: tier.name })}</p>
          <Instances service={tier.name} refreshMs={refresh.ms} />
        </>
      ) : (
        rows.length > 0 && <p className="section-hint">{t('tiers.pick')}</p>
      )}
    </>
  )
}
