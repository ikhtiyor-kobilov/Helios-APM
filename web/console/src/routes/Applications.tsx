import { Link, useLocation } from 'react-router'
import { NameSearch, matchesName, useNameQuery } from '../ui/NameSearch'
import { Pager, usePage } from '../ui/Pager'

import { getApplications, getErrorRules, getTransactionRules } from '../lib/api'
import type { Application } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAuth } from '../auth/AuthProvider'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner, StatusDot } from '../ui/primitives'
import { formatPercent, formatRate } from '../lib/format'
import { TX_LEVEL_HEALTH } from '../transactions/status'
import { ExcludedTransactions } from '../transactions/ExcludedTransactions'
import { ErrorRules } from '../transactions/ErrorRules'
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
 * elsewhere in the registry. Services filed nowhere are listed at the bottom
 * rather than hidden, so the page never claims to cover more than it does.
 *
 * Both lists are paged. Twelve cards is a screenful at 1440 px (three or four
 * rows), and the order is the server's — worst first — so page one is still
 * where the trouble is; the unassigned names are small chips, so many more of
 * them fit on a page.
 */

const APPS_PER_PAGE = 12
const UNASSIGNED_PER_PAGE = 60

export function Applications() {
  const t = useT()
  const { can } = useAuth()
  const { search } = useLocation()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()

  const loaded = useResource((signal) => getApplications(resolveWindow(), signal), [range.id, env], refresh.ms)
  const [query] = useNameQuery()
  const allApps = loaded.data?.applications ?? []
  const allUnassigned = loaded.data?.unassigned ?? []
  // An application matches by its own name or by any service in it: the
  // name an operator remembers during an incident is usually the service's.
  const apps = allApps.filter((app) => matchesName(query, app.name, ...app.services))
  const unassigned = allUnassigned.filter((service) => matchesName(query, service))
  const appPage = usePage(apps.length, APPS_PER_PAGE)
  const unassignedPage = usePage(unassigned.length, UNASSIGNED_PER_PAGE, 'page-unassigned')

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

  return (
    <>
      <PageHeader
        title={t('apps.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            <span>{t('apps.count', { count: allApps.length })}</span>
          </>
        }
        actions={
          <>
            {allApps.length > 0 && <NameSearch label={t('list.filter.search')} />}
            {can('services:write') && (
              <Link className="button" to="/admin/registry">
                {t('apps.assign')}
              </Link>
            )}
          </>
        }
      />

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
      ) : (
        <>
          <ul className="app-grid">
            {apps.slice(appPage.start, appPage.end).map((app) => (
              <li key={app.name}>
                <AppCard app={app} search={search} />
              </li>
            ))}
          </ul>
          <Pager page={appPage} label={t('apps.pages')} />
        </>
      )}

      {unassigned.length > 0 && (
        <Panel title={t('apps.unassigned')} subtitle={t('apps.unassigned.hint')}>
          <ul className="app-unassigned">
            {unassigned.slice(unassignedPage.start, unassignedPage.end).map((service) => (
              <li key={service}>
                <Link className="cell-link" to={{ pathname: `/services/${encodeURIComponent(service)}`, search }}>
                  {service}
                </Link>
              </li>
            ))}
          </ul>
          <Pager page={unassignedPage} label={t('apps.unassigned.pages')} />
        </Panel>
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

function AppCard({ app, search }: { app: Application; search: string }) {
  const t = useT()
  const level = app.status.level
  const counts = app.transactions
  const shown = app.services.slice(0, 8)
  const totalTx = counts.critical + counts.warning + counts.normal + counts.unknown

  return (
    <Link className={`app-card app-card-${level}`} to={{ pathname: `/applications/${encodeURIComponent(app.name)}`, search }}>
      <header className="app-card-head">
        <span className="app-card-mark" aria-hidden="true">
          {app.name.slice(0, 2).toUpperCase()}
        </span>
        <div className="app-card-titles">
          <h2 className="app-card-name">{app.name}</h2>
          <span className="app-card-sub">{t('apps.tierCount', { count: app.services.length })}</span>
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
          <dt>{t('apps.transactions')}</dt>
          <dd className="num">{totalTx}</dd>
        </div>
      </dl>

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
      <p className="app-card-tx">
        {counts.critical > 0 && <span className="tx-reason-critical">{t('apps.tx.critical', { count: counts.critical })}</span>}
        {counts.warning > 0 && <span className="tx-reason-warning">{t('apps.tx.warning', { count: counts.warning })}</span>}
        <span className="cell-sub">{t('apps.tx.normal', { count: counts.normal })}</span>
      </p>

      <ul className="app-card-services" title={app.services.join(' · ')}>
        {shown.map((service) => (
          <li key={service}>{service}</li>
        ))}
        {app.services.length > shown.length && <li className="more">+{app.services.length - shown.length}</li>}
      </ul>
    </Link>
  )
}
