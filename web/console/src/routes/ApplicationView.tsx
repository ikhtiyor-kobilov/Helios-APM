import { useCallback, useMemo } from 'react'
import { Link, useLocation, useNavigate, useParams, useSearchParams } from 'react-router'

import { getApplication, getErrors } from '../lib/api'
import { ProblemCards, WorstProblem } from '../problem/ProblemCards'
import { rankProblems } from '../problem/rank'
import { QuickOpen, applicationLinks } from '../windows/QuickOpen'
import { UnroutedNote } from '../transactions/UnroutedNote'
import type { BusinessTransaction, ServiceSummary } from '../lib/api'
import { ApiError } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAuth } from '../auth/AuthProvider'
import { useQueryState, useWindowResolver } from '../state/query'
import { useI18n, useT } from '../i18n/I18nProvider'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner, StatusDot } from '../ui/primitives'
import { formatDurationNs, formatPercent, formatRate } from '../lib/format'
import { healthOf } from '../lib/health'
import { FlowMap } from '../flowmap/FlowMap'
import { useTierNodes } from '../map/useTierNodes'
import { RequestInsight } from '../insight/RequestInsight'
import { RequestScorecard } from '../insight/RequestScorecard'
import { RequestCharts } from '../insight/RequestCharts'
import { ProblemList } from '../insight/ProblemList'
import { TransactionTable } from '../transactions/TransactionTable'
import { TX_LEVEL_HEALTH, txKey } from '../transactions/status'
import { AppPathSync } from './AppGate'
import { appDecor } from '../map/appDecor'
import { appTarget, withoutApp } from '../lib/app'
import { Sections } from '../ui/Sections'
import '../transactions/transactions.css'
import './routes.css'

/*
 * One application: its map, its requests, its business transactions.
 *
 * Each question is its own tab, in the order they are asked. Where is it
 * (the dashboard: its flow map, with the scorecard of its requests beside it),
 * since when (load, response time and errors against a baseline), for whom
 * (its business transactions, worst first), what exactly (the problems behind
 * its failures) and on what (its tiers). Picking a tier
 * on the map turns the scorecard, the charts and the problems to that tier;
 * clearing it turns them back to the requests entering the application.
 */

export function ApplicationView() {
  const { t } = useI18n()
  const { can, canSee } = useAuth()
  const { name = '' } = useParams()
  const { search } = useLocation()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()

  const [params, setParams] = useSearchParams()
  const setParam = useCallback(
    (key: string, value: string) =>
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (value) next.set(key, value)
          else next.delete(key)
          return next
        },
        { replace: true },
      ),
    [setParams],
  )

  // The path is drawn on the dashboard's map, so tracing one opens it there.
  const traceOnMap = useCallback(
    (tx: BusinessTransaction | null) =>
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (tx) {
            next.set('tx', txKey(tx))
            next.delete('tab')
          } else next.delete('tx')
          return next
        },
        { replace: true },
      ),
    [setParams],
  )

  const loaded = useResource((signal) => getApplication(name, resolveWindow(), signal), [name, range.id, env], refresh.ms)
  const tiers = useTierNodes(refresh.ms)
  // Not asked for at all without the section: the page has no refusal to show.
  const errors = useResource(
    (signal) => (canSee('errors') ? getErrors({ ...resolveWindow(), app: name, limit: 200 }, signal) : Promise.resolve(null)),
    [name, range.id, env, canSee],
    refresh.ms,
  )
  const problems = useMemo(() => rankProblems(errors.data?.errors ?? [], Date.now()), [errors.data])
  const app = loaded.data
  const navigate = useNavigate()
  const decor = useMemo(() => appDecor(app?.nodes ?? [], t), [app, t])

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
  const focus = params.get('service')
  // A business transaction held up on the map: its services lit, the rest
  // dimmed — the path a customer's request takes through the application.
  const traced = params.get('tx')
  const tracedTx = traced ? app.business_transactions.find((tx) => txKey(tx) === traced) : undefined
  const focusNode = focus ? app.nodes.find((node) => node.name === focus) : undefined
  // The tier picked on the map, or the application's own entry requests.
  const scope = focusNode && focusNode.kind === 'service' ? { services: [focusNode.name] } : { services: app.services, entry: true }

  return (
    <>
      <AppPathSync />
      <PageHeader
        title={app.name}
        meta={
          <>
            <span className={`tx-verdict tx-verdict-${level}`}>
              <StatusDot health={TX_LEVEL_HEALTH[level]} />
              {t(`txs.level.${level}`)}
            </span>
            <span>{range.label}</span>
            <TierCount members={app.services} tiers={app.tiers.map((tier) => tier.name)} />
          </>
        }
        actions={
          <>
            <Link className="button" to={{ pathname: '/applications', search: withoutApp(withoutParam(search, 'service')) }}>
              {t('apps.all')}
            </Link>
            <Link className="button" to={{ pathname: '/map', search: withParam(search, 'app', app.name) }}>
              {t('apps.openMap')}
            </Link>
            {can('services:write') && (
              <Link className="button" to="/admin/registry">
                {t('apps.assign')}
              </Link>
            )}
          </>
        }
      />

      <WorstProblem problems={problems} />
      <QuickOpen links={applicationLinks(app.name, app.tiers.length, app.business_transactions.length)} />

      {/* a classic APM's shape: a dashboard that fits the window, and every
          other question one tab away rather than one screen further down. */}
      <RequestInsight scope={scope} title={focusNode?.name ?? app.name}>
        <Sections
          label={app.name}
          sections={[
            {
              id: 'dashboard',
              label: t('map.tab.dashboard'),
              content: (
                <div className="app-overview">
                  <Panel
                    title={t('apps.flow')}
                    subtitle={focusNode ? t('apps.flow.focused', { name: focusNode.name }) : t('apps.flow.hint')}
                    actions={
                      focusNode && (
                        <button type="button" className="button" onClick={() => setParam('service', '')}>
                          {t('apps.flow.clear')}
                        </button>
                      )
                    }
                    flush
                    className="app-map-panel"
                  >
                    {!canSee('map') ? (
                      <EmptyState title={t('sectionGate.title')} hint={t('sectionGate.hint')} />
                    ) : app.nodes.length === 0 ? (
                      <EmptyState title={t('apps.flow.none')} />
                    ) : (
                      <FlowMap
                        topology={{ nodes: app.nodes, edges: app.edges }}
                        selected={focus}
                        onSelect={(picked) => {
                          // Another application's service opens that application.
                          const owner = app.nodes.find((node) => node.name === picked && node.boundary)?.application
                          if (owner) navigate(appTarget(owner, search))
                          else setParam('service', picked ?? '')
                        }}
                        nodeLabels={decor.labels}
                        muted={decor.muted}
                        highlight={tracedTx?.services ?? null}
                        tiers={tiers}
                        height={460}
                      />
                    )}
                  </Panel>

                  <Panel title={focusNode ? focusNode.name : t('apps.performance')} subtitle={t('apps.performance.hint')} className="app-score-panel">
                    <RequestScorecard compact />
                  </Panel>
                </div>
              ),
            },
            { id: 'trends', label: t('section.trends'), content: <RequestCharts /> },
            {
              id: 'transactions',
              label: t('apps.transactions'),
              count: app.business_transactions.length,
              content: (
                <Panel
                  title={t('apps.transactions')}
                  subtitle={t('apps.transactions.hint')}
                  actions={
                    <Link className="button" to={{ pathname: '/transactions', search: withParam(search, 'app', app.name) }}>
                      {t('apps.transactions.all')}
                    </Link>
                  }
                  flush
                >
                  <UnroutedNote rows={app.business_transactions} />
                  {app.business_transactions.length === 0 ? (
                    <EmptyState title={t('apps.transactions.none')} hint={t('apps.transactions.none.hint')} />
                  ) : (
                    <TransactionTable
                      rows={app.business_transactions}
                      search={search}
                      traced={traced}
                      onTrace={traceOnMap}
                    />
                  )}
                </Panel>
              ),
            },
            {
              id: 'problems',
              label: t('problems.title'),
              count: problems.length,
              content: (
                <>
                  {canSee('errors') && (
                    <Panel title={t('problems.title')} subtitle={t('problems.hint')}>
                      {errors.error ? <ErrorState error={errors.error} onRetry={errors.reload} /> : <ProblemCards problems={problems} />}
                    </Panel>
                  )}
                  <Panel title={t('insight.problems')} subtitle={t('insight.problems.hint')} flush>
                    <ProblemList limit={10} />
                  </Panel>
                </>
              ),
            },
            {
              id: 'tiers',
              label: t('apps.tiers'),
              count: app.tiers.length,
              content: (
                <Panel
                  title={t('apps.tiers')}
                  subtitle={t('apps.tiers.hint')}
                  actions={
                    <Link className="button" to={{ pathname: '/tiers', search: withParam(search, 'app', app.name) }}>
                      {t('apps.tiers.nodes')}
                    </Link>
                  }
                  flush
                >
                  <TierTable rows={app.tiers} search={search} />
                </Panel>
              ),
            },
          ]}
        />
      </RequestInsight>
    </>
  )
}

function withParam(search: string, key: string, value: string): string {
  const next = new URLSearchParams(search)
  next.set(key, value)
  return `?${next.toString()}`
}

function withoutParam(search: string, key: string): string {
  const next = new URLSearchParams(search)
  next.delete(key)
  const out = next.toString()
  return out ? `?${out}` : ''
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

/** How many tiers the application has, and how many of them took requests in
 *  the window: the Tiers tab lists only those, and "4 tiers" above a tab of
 *  two read as a contradiction. The quiet ones are named on hover. */
function TierCount({ members, tiers }: { members: readonly string[]; tiers: readonly string[] }) {
  const { t, tn } = useI18n()
  const active = new Set(tiers)
  const quiet = members.filter((member) => !active.has(member))
  if (quiet.length === 0) return <span>{tn('apps.tierCount', members.length)}</span>
  return (
    <span title={t('apps.tierCount.quiet.hint', { names: quiet.join(', ') })}>
      {t('apps.tierCount.quiet', { count: members.length, active: members.length - quiet.length })}
    </span>
  )
}
