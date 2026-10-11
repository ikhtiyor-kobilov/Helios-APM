import { Link, useLocation } from 'react-router'

import { getApplications } from '../lib/api'
import type { Application } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useAuth } from '../auth/AuthProvider'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner, StatusDot } from '../ui/primitives'
import { formatPercent, formatRate } from '../lib/format'
import { TX_LEVEL_HEALTH } from '../transactions/status'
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
 */

export function Applications() {
  const t = useT()
  const { can } = useAuth()
  const { search } = useLocation()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()

  const loaded = useResource((signal) => getApplications(resolveWindow(), signal), [range.id, env], refresh.ms)
  const apps = loaded.data?.applications ?? []
  const unassigned = loaded.data?.unassigned ?? []

  return (
    <>
      <PageHeader
        title={t('apps.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            <span>{t('apps.count', { count: apps.length })}</span>
          </>
        }
        actions={
          can('services:write') && (
            <Link className="button" to="/admin/registry">
              {t('apps.assign')}
            </Link>
          )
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
      ) : apps.length === 0 ? (
        <Panel>
          <EmptyState title={t('apps.none')} hint={t('apps.none.hint')} />
        </Panel>
      ) : (
        <ul className="app-grid">
          {apps.map((app) => (
            <li key={app.name}>
              <AppCard app={app} search={search} />
            </li>
          ))}
        </ul>
      )}

      {unassigned.length > 0 && (
        <Panel title={t('apps.unassigned')} subtitle={t('apps.unassigned.hint')}>
          <ul className="app-unassigned">
            {unassigned.map((service) => (
              <li key={service}>
                <Link className="cell-link" to={{ pathname: `/services/${encodeURIComponent(service)}`, search }}>
                  {service}
                </Link>
              </li>
            ))}
          </ul>
        </Panel>
      )}
    </>
  )
}

function AppCard({ app, search }: { app: Application; search: string }) {
  const t = useT()
  const level = app.status.level
  const counts = app.transactions
  const shown = app.services.slice(0, 6)

  return (
    <Link className={`app-card app-card-${level}`} to={{ pathname: `/applications/${encodeURIComponent(app.name)}`, search }}>
      <header className="app-card-head">
        <StatusDot health={TX_LEVEL_HEALTH[level]} />
        <h2 className="app-card-name">{app.name}</h2>
        <span className={`tx-verdict tx-verdict-${level}`}>{t(`txs.level.${level}`)}</span>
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
          <dt>{t('apps.tiers')}</dt>
          <dd className="num">{app.services.length}</dd>
        </div>
      </dl>

      <p className="app-card-tx">
        <span>{t('apps.transactions')}</span>
        {counts.critical > 0 && <span className="tx-reason-critical">{t('apps.tx.critical', { count: counts.critical })}</span>}
        {counts.warning > 0 && <span className="tx-reason-warning">{t('apps.tx.warning', { count: counts.warning })}</span>}
        <span className="cell-sub">{t('apps.tx.normal', { count: counts.normal })}</span>
      </p>

      <p className="app-card-services" title={app.services.join(' · ')}>
        {shown.join(' · ')}
        {app.services.length > shown.length && ` +${app.services.length - shown.length}`}
      </p>
    </Link>
  )
}
