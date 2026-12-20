import { useCallback, useMemo } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router'
import { NameSearch, matchesName, useNameQuery } from '../ui/NameSearch'
import { Pager, usePage } from '../ui/Pager'

import { getApplications, getChanges, getErrorRules, getIncidents, getServiceTrends, getTransactionRules } from '../lib/api'
import { alignTrends, totalsOf } from '../lib/trends'
import { Sparkline } from '../charts/Sparkline'
import { WatchlistPanel } from '../watchlist/WatchlistPanel'
import type { Application } from '../lib/api'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { appExtras, isStale } from './appExtras'
import type { AppExtras } from './appExtras'
import { useResource } from '../hooks/useResource'
import { useAuth } from '../auth/AuthProvider'
import { useQueryState, useWindowResolver } from '../state/query'
import { useI18n, useT } from '../i18n/I18nProvider'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner, StatusDot } from '../ui/primitives'
import { formatPercent, formatRate, formatRelative } from '../lib/format'
import { TX_LEVEL_HEALTH } from '../transactions/status'
import { HEALTH_VAR } from '../lib/health'
import { appInitials } from '../shell/AppSwitch'
import { retiredNames } from './RetiredNote'
import { ExcludedTransactions } from '../transactions/ExcludedTransactions'
import { ErrorRules } from '../transactions/ErrorRules'
import { TierCount } from './TierCount'
import '../transactions/transactions.css'
import './routes.css'

/*
 * Applications: the estate as its owners describe it.
 *
 * A list of forty services answers "what is deployed"; it does not answer "is
 * the shop up". This page does, one card per application, judged by the worst
 * thing its customers are doing in it — its worst business transaction — and
 * by its own error rate beside that, so an application whose traffic is not
 * traced end to end is still judged.
 *
 * Applications come from service.namespace, and an operator can file a service
 * elsewhere in the registry. Services filed nowhere are not on this page: on a
 * real host they are mostly stray containers, and a wall of those under the
 * applications buried everything below it. The registry lists them, the header
 * button opens it on exactly those, and the picker in the top bar still selects
 * them as a group.
 *
 * Each card also carries what the other pages know about the application —
 * its open incidents, its last deploy and how fresh its
 * data is — and the same rows can be read as a sortable table (?view=table),
 * which is the better shape for forty applications than forty cards.
 *
 * The cards are paged. Twelve is a screenful at 1440 px (three or four rows),
 * and the order is the server's — worst first — so page one is still where the
 * trouble is.
 */

const APPS_PER_PAGE = 12

export function Applications() {
  const { t, tn } = useI18n()
  const { can } = useAuth()
  const { search } = useLocation()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh, services } = useQueryState()
  const [params, setParams] = useSearchParams()
  const view = params.get('view') === 'table' ? 'table' : 'cards'
  const setView = useCallback(
    (next: 'cards' | 'table') =>
      setParams(
        (previous) => {
          const out = new URLSearchParams(previous)
          if (next === 'table') out.set('view', 'table')
          else out.delete('view')
          return out
        },
        { replace: true },
      ),
    [setParams],
  )

  const loaded = useResource((signal) => getApplications(resolveWindow(), signal), [range.id, env], refresh.ms)
  // Each application's traffic over the window: its tiers' trends added up.
  const trends = useResource(
    (signal) => getServiceTrends({ ...resolveWindow(), buckets: 30 }, signal).catch(() => null),
    [range.id, env],
    refresh.ms,
  )

  // Side reads, each with its own permission and each allowed to fail: the
  // card then says "—" for that number rather than losing the page.
  const readIncidents = can('incidents:read')
  const incidents = useResource(
    (signal) => (readIncidents ? getIncidents({ limit: 200 }, signal).catch(() => null) : Promise.resolve(null)),
    [readIncidents],
    refresh.ms,
  )
  // The last deploy may be older than the window; a week is how far back the
  // card looks for one.
  const deploys = useResource(
    (signal) => {
      const to = new Date()
      const from = new Date(to.getTime() - 7 * 24 * 3600 * 1000)
      return getChanges({ from: from.toISOString(), to: to.toISOString(), ...(env ? { env } : {}), kind: 'deploy,rollback', limit: 500 }, signal).catch(() => null)
    },
    [env],
    refresh.ms,
  )
  const [query] = useNameQuery()
  const allApps = loaded.data?.applications ?? []
  const allUnassigned = loaded.data?.unassigned ?? []
  // An application matches by its own name or by any service in it: the
  // name an operator remembers during an incident is usually the service's.
  const apps = allApps.filter((app) => matchesName(query, app.name, ...app.services))
  const appPage = usePage(apps.length, APPS_PER_PAGE)

  // Transaction detection rules moved here with the transactions: what is
  // left out of every application's list is decided once, for all of them.
  const mayReadRules = can('services:read')
  const rules = useResource(
    (signal) => (mayReadRules ? getTransactionRules(signal) : Promise.resolve({ rules: [] })),
    [mayReadRules],
  )
  // Error detection lives beside it: both decide how the estate is judged.
  const errorRules = useResource(
    (signal) => (mayReadRules ? getErrorRules(signal) : Promise.resolve({ rules: [] })),
    [mayReadRules],
  )
  const serviceNames = [...new Set([...allApps.flatMap((app) => app.services), ...allUnassigned])].sort()
  const traffic = useMemo(() => {
    const aligned = alignTrends(trends.data?.trends ?? [], trends.data ?? undefined)
    const out = new Map<string, number[]>()
    if (aligned.timestamps.length < 2) return out
    for (const app of allApps) out.set(app.name, totalsOf(aligned, app.services).calls)
    return out
  }, [trends.data, allApps])
  // Which services took requests in the window, from the same read: a card
  // then counts tiers as the application page does.
  const active = useMemo(
    () =>
      trends.data
        ? new Set(trends.data.trends.filter((trend) => (trend.points ?? []).some((point) => point.calls > 0)).map((trend) => trend.service))
        : undefined,
    [trends.data],
  )
  const extras = useMemo(
    () =>
      appExtras(allApps, {
        services: services.data?.services ?? null,
        incidents: incidents.data ? (incidents.data.incidents ?? []) : null,
        changes: deploys.data ? (deploys.data.changes ?? []) : null,
      }),
    [allApps, services.data, incidents.data, deploys.data],
  )

  return (
    <>
      <PageHeader
        title={t('apps.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {loaded.data && <span>{tn('apps.count', allApps.length)}</span>}
          </>
        }
        actions={
          <>
            {allApps.length > 0 && <NameSearch label={t('list.filter.search')} />}
            {allApps.length > 0 && (
              <div className="segmented" role="group" aria-label={t('apps.view')}>
                <button type="button" className="button" aria-pressed={view === 'cards'} onClick={() => setView('cards')}>
                  {t('apps.view.cards')}
                </button>
                <button type="button" className="button" aria-pressed={view === 'table'} onClick={() => setView('table')}>
                  {t('apps.view.table')}
                </button>
              </div>
            )}
            {can('services:write') && (
              <Link className="button" to={allUnassigned.length > 0 ? '/admin/registry?unfiled=1' : '/admin/registry'}>
                {t('apps.assign')}
              </Link>
            )}
          </>
        }
      />

      <WatchlistPanel services={services.data?.services ?? null} trends={trends.data} />

      {loaded.loading && !loaded.data ? (
        <Panel>
          <Spinner label={t('apps.loading')} />
        </Panel>
      ) : loaded.error ? (
        <Panel>
          <ErrorState error={loaded.error} onRetry={loaded.reload} />
        </Panel>
      ) : allApps.length === 0 ? (
        <Panel>
          <EmptyState title={t('apps.none')} hint={t('apps.none.hint')} />
        </Panel>
      ) : apps.length === 0 ? (
        <Panel>
          <EmptyState title={t('list.filter.none')} />
        </Panel>
      ) : view === 'table' ? (
        <Panel flush>
          <AppTable apps={apps} extras={extras} traffic={traffic} search={search} />
        </Panel>
      ) : (
        <>
          <ul className="app-grid">
            {apps.slice(appPage.start, appPage.end).map((app) => (
              <li key={app.name}>
                <AppCard
                  app={app}
                  extras={extras.get(app.name)}
                  traffic={traffic.get(app.name)}
                  active={active}
                  search={search}
                />
              </li>
            ))}
          </ul>
          <Pager page={appPage} label={t('apps.pages')} />
        </>
      )}

      {mayReadRules && rules.data && (
        <ExcludedTransactions
          rules={rules.data.rules ?? []}
          services={serviceNames}
          mayEdit={can('services:write')}
          onChange={() => {
            rules.reload()
            loaded.reload()
          }}
        />
      )}

      {mayReadRules && errorRules.data && (
        <ErrorRules
          rules={errorRules.data.rules ?? []}
          services={serviceNames}
          mayEdit={can('services:write')}
          onChange={errorRules.reload}
        />
      )}
    </>
  )
}

function AppCard({
  app,
  extras,
  traffic,
  active,
  search,
}: {
  app: Application
  extras: AppExtras | undefined
  traffic: number[] | undefined
  active: ReadonlySet<string> | undefined
  search: string
}) {
  const { t } = useI18n()
  const level = app.status.level
  const counts = app.transactions
  const shown = app.services.slice(0, 8)
  const totalTx = counts.critical + counts.warning + counts.normal + counts.unknown

  return (
    <Link className={`app-card app-card-${level}`} to={{ pathname: `/applications/${encodeURIComponent(app.name)}`, search }}>
      <header className="app-card-head">
        <span className="app-card-mark" aria-hidden="true">
          {appInitials(app.name)}
        </span>
        <div className="app-card-titles">
          <h2 className="app-card-name">{app.name}</h2>
          <TierCount className="app-card-sub" members={app.services} active={active} />
        </div>
        <span className={`tx-verdict tx-verdict-${level}`}>
          <StatusDot health={TX_LEVEL_HEALTH[level]} />
          {t(`txs.level.${level}`)}
        </span>
      </header>

      <dl className="app-card-numbers">
        <div>
          <dt>{t('txs.stat.load')}</dt>
          <dd className="num">{formatRate(app.calls_per_sec)}</dd>
        </div>
        <div>
          <dt>{t('txs.stat.errors')}</dt>
          <dd className={app.errors > 0 ? 'num cell-bad' : 'num'}>{formatPercent(app.error_rate)}</dd>
        </div>
        <div>
          <dt>{t('apps.transactions.short')}</dt>
          <dd className="num">{totalTx}</dd>
        </div>
      </dl>

      {/* The application's calls over the window, under its numbers: a flat
          line and a cliff can have the same average. */}
      {traffic && (
        <div className="app-card-trend">
          <Sparkline
            values={traffic}
            label={t('apps.trend.label', { app: app.name })}
            color={HEALTH_VAR[TX_LEVEL_HEALTH[level]]}
            width={320}
            height={36}
          />
        </div>
      )}

      {/* The business transactions' verdicts as one bar: how much of what
          customers do here is in trouble, before reading a single number. */}
      <div className="app-card-txbar" aria-hidden="true">
        {totalTx > 0 ? (
          <>
            <i style={{ flexGrow: counts.critical, background: 'var(--crit)' }} />
            <i style={{ flexGrow: counts.warning, background: 'var(--warn)' }} />
            <i style={{ flexGrow: counts.normal, background: 'var(--ok)' }} />
            <i style={{ flexGrow: counts.unknown, background: 'var(--idle)' }} />
          </>
        ) : (
          <i style={{ flexGrow: 1, background: 'var(--bg-hover)' }} />
        )}
      </div>
      {/* Each count the bar draws is named under it, and none of them when
          there is nothing to count: "0 normal" under an empty bar read as a
          verdict on transactions that were never seen. */}
      <p className="app-card-tx">
        {totalTx === 0 ? (
          <span className="cell-sub">{t('apps.tx.none')}</span>
        ) : (
          <>
            {counts.critical > 0 && <span className="tx-reason-critical">{t('apps.tx.critical', { count: counts.critical })}</span>}
            {counts.warning > 0 && <span className="tx-reason-warning">{t('apps.tx.warning', { count: counts.warning })}</span>}
            {counts.normal > 0 && <span className="cell-sub">{t('apps.tx.normal', { count: counts.normal })}</span>}
            {counts.unknown > 0 && <span className="cell-sub">{t('apps.tx.unknown', { count: counts.unknown })}</span>}
          </>
        )}
      </p>

      {/* No button here: the card is one link. The application's page has the restore. */}
      {app.retired_sending?.length ? (
        <p className="app-card-tx">
          <span className="tx-reason-warning">{t('retired.card', { services: retiredNames(app.retired_sending) })}</span>
        </p>
      ) : null}

      {extras && <AppFacts extras={extras} />}

      <ul className="app-card-services" title={app.services.join(' · ')}>
        {shown.map((service) => (
          <li key={service}>{service}</li>
        ))}
        {app.services.length > shown.length && <li className="more">+{app.services.length - shown.length}</li>}
      </ul>
    </Link>
  )
}

/** The card's line of what other pages know: budget, incidents, deploy,
 *  freshness. A number that could not be read is left out rather than shown
 *  as a zero. */
function AppFacts({ extras }: { extras: AppExtras }) {
  const { t, tn } = useI18n()
  const deploy = extras.lastDeploy
  return (
    <p className="app-card-facts">
      {extras.incidents !== null && (
        <span className={extras.incidents > 0 ? 'cell-bad' : undefined}>{tn('apps.fact.incidents', extras.incidents)}</span>
      )}
      {deploy && (
        <span className={deploy.verdict?.verdict === 'regressed' ? 'cell-bad' : undefined}>
          {t('apps.fact.deploy', { when: formatRelative(deploy.occurred_at), service: deploy.service })}
          {deploy.verdict?.verdict === 'regressed' && ` · ${t('apps.fact.regressed')}`}
        </span>
      )}
      {extras.lastSeen &&
        (isStale(extras.lastSeen) ? (
          <span className="cell-bad">{t('apps.fact.stale', { when: formatRelative(extras.lastSeen) })}</span>
        ) : (
          <span className="cell-sub">{t('apps.fact.seen', { when: formatRelative(extras.lastSeen) })}</span>
        ))}
    </p>
  )
}

function AppTable({
  apps,
  extras,
  traffic,
  search,
}: {
  apps: Application[]
  extras: Map<string, AppExtras>
  traffic: Map<string, number[]>
  search: string
}) {
  const t = useT()
  const x = (app: Application) => extras.get(app.name)
  const columns: Column<Application>[] = [
    {
      key: 'name',
      grow: true,
      header: t('apps.column.name'),
      compare: (a, b) => a.name.localeCompare(b.name),
      render: (app) => (
        <span className="tx-row-name">
          <StatusDot health={TX_LEVEL_HEALTH[app.status.level]} title={t(`txs.level.${app.status.level}`)} />
          <span className="cell-name">{app.name}</span>
        </span>
      ),
    },
    {
      key: 'trend',
      drop: 1,
      header: t('overview.column.trend'),
      render: (app) => {
        const calls = traffic.get(app.name)
        return calls ? (
          <Sparkline values={calls} label={t('apps.trend.label', { app: app.name })} color={HEALTH_VAR[TX_LEVEL_HEALTH[app.status.level]]} width={112} height={24} />
        ) : (
          <span className="cell-sub">—</span>
        )
      },
    },
    { key: 'tiers', header: t('txs.column.tiers'), numeric: true, align: 'right', compare: (a, b) => a.services.length - b.services.length, render: (app) => app.services.length },
    {
      key: 'rate',
      header: t('txs.column.rate'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.calls - b.calls,
      magnitude: (app) => app.calls,
      render: (app) => formatRate(app.calls_per_sec),
    },
    {
      key: 'errors',
      header: t('txs.column.errors'),
      numeric: true,
      align: 'right',
      compare: (a, b) => a.error_rate - b.error_rate,
      magnitude: (app) => app.error_rate,
      magnitudeColor: () => 'var(--error)',
      render: (app) => <span className={app.errors > 0 ? 'cell-bad' : undefined}>{formatPercent(app.error_rate)}</span>,
    },
    {
      key: 'incidents',
      header: t('tiers.column.incidents'),
      numeric: true,
      align: 'right',
      compare: (a, b) => (x(a)?.incidents ?? 0) - (x(b)?.incidents ?? 0),
      render: (app) => {
        const n = x(app)?.incidents ?? null
        return n === null ? <span className="cell-sub">—</span> : <span className={n > 0 ? 'cell-bad' : undefined}>{n}</span>
      },
    },
    {
      key: 'deploy',
      drop: 2,
      header: t('apps.column.deploy'),
      numeric: true,
      align: 'right',
      compare: (a, b) => Date.parse(x(a)?.lastDeploy?.occurred_at ?? '0') - Date.parse(x(b)?.lastDeploy?.occurred_at ?? '0'),
      render: (app) => {
        const deploy = x(app)?.lastDeploy
        if (!deploy) return <span className="cell-sub">—</span>
        return (
          <span className={deploy.verdict?.verdict === 'regressed' ? 'cell-bad' : undefined} title={`${deploy.service} ${deploy.version ?? ''}`.trim()}>
            {formatRelative(deploy.occurred_at)}
          </span>
        )
      },
    },
    {
      key: 'seen',
      drop: 3,
      header: t('apps.column.seen'),
      numeric: true,
      align: 'right',
      compare: (a, b) => Date.parse(x(a)?.lastSeen ?? '0') - Date.parse(x(b)?.lastSeen ?? '0'),
      render: (app) => {
        const seen = x(app)?.lastSeen
        if (!seen) return <span className="cell-sub">—</span>
        return isStale(seen) ? <span className="cell-bad">{formatRelative(seen)}</span> : formatRelative(seen)
      },
    },
  ]
  return (
    <DataTable
      caption={t('apps.title')}
      columns={columns}
      rows={apps}
      rowKey={(app) => app.name}
      rowHref={(app) => `/applications/${encodeURIComponent(app.name)}${search}`}
      linkLabel={(app) => app.name}
      initialSort={{ key: 'errors', direction: 'desc' }}
      pageSize={50}
    />
  )
}
