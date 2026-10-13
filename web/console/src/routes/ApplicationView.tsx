import { useMemo } from 'react'
import { Link, useLocation, useParams } from 'react-router'

import { getApplication } from '../lib/api'
import type { ApplicationDetail, ServiceSummary, TransactionEdge } from '../lib/api'
import { ApiError } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAuth } from '../auth/AuthProvider'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner, Stat, StatusDot } from '../ui/primitives'
import { formatCount, formatDurationNs, formatPercent, formatRate } from '../lib/format'
import { healthOf } from '../lib/health'
import { REDCharts } from '../charts/REDCharts'
import { TransactionFlow } from '../transactions/TransactionFlow'
import { TransactionTable } from '../transactions/TransactionTable'
import { TX_LEVEL_HEALTH } from '../transactions/status'
import '../transactions/transactions.css'
import './routes.css'

/*
 * One application: what its customers are doing in it, what it is made of,
 * and how its parts talk to each other and to their neighbours.
 *
 * The order is the order of the questions. Is it working (the verdict and the
 * numbers), for whom is it not (its transactions, worst first), where (its
 * map), and which tier (its services).
 */

export function ApplicationView() {
  const t = useT()
  const { can } = useAuth()
  const { name = '' } = useParams()
  const { search } = useLocation()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()

  const loaded = useResource((signal) => getApplication(name, resolveWindow(), signal), [name, range.id, env], refresh.ms)
  const app = loaded.data

  const flow = useMemo(() => (app ? applicationFlow(app) : null), [app])

  if (loaded.error) {
    const missing = loaded.error instanceof ApiError && loaded.error.status === 404
    return (
      <>
        <PageHeader title={name} />
        <Panel>
          {missing ? (
            <EmptyState
              title={t('apps.missing', { name })}
              hint={<Link to={{ pathname: '/applications', search }}>{t('apps.back')}</Link>}
            />
          ) : (
            <ErrorState error={loaded.error} onRetry={loaded.reload} />
          )}
        </Panel>
      </>
    )
  }

  if (!app) {
    return (
      <>
        <PageHeader title={name} />
        <Panel>
          <Spinner label={t('apps.loading')} />
        </Panel>
      </>
    )
  }

  const level = app.status.level
  const attention = app.transactions.critical + app.transactions.warning

  return (
    <>
      <PageHeader
        title={app.name}
        meta={
          <>
            <span className={`tx-verdict tx-verdict-${level}`}>
              <StatusDot health={TX_LEVEL_HEALTH[level]} />
              {t(`txs.level.${level}`)}
            </span>
            <span>{range.label.toLowerCase()}</span>
            <span>{t('apps.tierCount', { count: app.services.length })}</span>
          </>
        }
        actions={
          <>
            <Link className="button" to={{ pathname: '/applications', search }}>
              {t('apps.all')}
            </Link>
            {can('services:write') && (
              <Link className="button" to="/admin/registry">
                {t('apps.assign')}
              </Link>
            )}
          </>
        }
      />

      <div className="stat-row">
        <Stat label={t('txs.stat.load')} value={formatRate(app.calls_per_sec)} hint={t('txs.stat.calls', { count: formatCount(app.calls) })} />
        <Stat
          label={t('txs.stat.errors')}
          value={formatPercent(app.error_rate)}
          hint={t('txs.stat.failed', { count: formatCount(app.errors) })}
          tone={healthOf(app)}
        />
        <Stat
          label={t('txs.stat.attention')}
          value={formatCount(attention)}
          hint={t('txs.stat.attention.hint', { critical: app.transactions.critical, warning: app.transactions.warning })}
          tone={app.transactions.critical > 0 ? 'critical' : app.transactions.warning > 0 ? 'warn' : 'ok'}
        />
        <Stat label={t('apps.tiers')} value={formatCount(app.services.length)} hint={t('apps.tiers.hint')} />
      </div>

      {/* The same sum as the numbers above, over the window: its tiers'
          load, errors and response time, with deploys marked. */}
      <REDCharts services={app.services} subject={app.name} />

      <Panel title={t('apps.transactions')} subtitle={t('apps.transactions.hint')} flush>
        {app.business_transactions.length === 0 ? (
          <EmptyState title={t('apps.transactions.none')} hint={t('apps.transactions.none.hint')} />
        ) : (
          <TransactionTable rows={app.business_transactions} search={search} />
        )}
      </Panel>

      <Panel title={t('apps.flow')} subtitle={t('apps.flow.hint')}>
        {!flow || flow.edges.length === 0 ? (
          <EmptyState title={t('apps.flow.none')} />
        ) : (
          <TransactionFlow
            mode="application"
            entry={flow.entry}
            entryErrorRate={flow.entryErrorRate}
            edges={flow.edges}
            external={flow.external}
          />
        )}
      </Panel>

      <Panel title={t('apps.tiers')} subtitle={t('apps.tiers.hint')} flush>
        <TierTable rows={app.tiers} search={search} />
      </Panel>
    </>
  )
}

/** The application's part of the service map, in the flow map's terms.
 *
 *  Its edges carry calls per second where a transaction's carry calls per
 *  transaction, and p50 where a transaction's carry a sampled average: the
 *  rollup keeps percentiles, not means. The column the map starts from is the
 *  busiest member nothing else in the application calls — where its traffic
 *  comes in. */
export function applicationFlow(app: ApplicationDetail): {
  entry: string
  entryErrorRate: number
  edges: TransactionEdge[]
  external: Set<string>
} {
  const members = new Set(app.services)
  const infrastructure = new Set(app.nodes.filter((node) => node.kind === 'infrastructure').map((node) => node.name))

  const edges: TransactionEdge[] = app.edges.map((edge) => ({
    from: edge.client,
    to: edge.server,
    backend: infrastructure.has(edge.server),
    calls: edge.calls,
    per_transaction: edge.calls_per_sec,
    errors: edge.errors,
    avg_ns: edge.latency.p50_ns,
  }))

  const calledFromInside = new Set(app.edges.filter((edge) => members.has(edge.client)).map((edge) => edge.server))
  const byLoad = [...app.tiers].sort((a, b) => b.calls - a.calls)
  const entryTier = byLoad.find((tier) => !calledFromInside.has(tier.name)) ?? byLoad[0]
  const entry = entryTier?.name ?? app.services[0] ?? ''

  const external = new Set<string>()
  for (const node of app.nodes) {
    if (!members.has(node.name) && node.kind !== 'infrastructure') external.add(node.name)
  }
  return { entry, entryErrorRate: entryTier?.error_rate ?? 0, edges, external }
}

function TierTable({ rows, search }: { rows: ServiceSummary[]; search: string }) {
  const t = useT()
  if (rows.length === 0) return <EmptyState title={t('apps.tiers.none')} />

  const columns: Column<ServiceSummary>[] = [
    {
      key: 'name',
      header: t('common.service'),
      compare: (a, b) => a.name.localeCompare(b.name),
      render: (row) => (
        <span className="tx-row-name">
          <StatusDot health={healthOf(row)} />
          <span className="cell-name">{row.name}</span>
        </span>
      ),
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
  ]

  return (
    <DataTable
      caption={t('apps.tiers')}
      columns={columns}
      rows={rows}
      rowKey={(row) => row.name}
      rowHref={(row) => `/services/${encodeURIComponent(row.name)}${search}`}
      linkLabel={(row) => row.name}
      initialSort={{ key: 'rate', direction: 'desc' }}
    />
  )
}
