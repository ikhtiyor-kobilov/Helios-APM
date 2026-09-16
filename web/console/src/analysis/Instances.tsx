import { getInstances } from '../lib/api'
import type { ServiceInstance } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { Delta } from '../ui/Delta'
import { EmptyState, Panel, Spinner } from '../ui/primitives'
import { formatCount, formatDurationNs, formatPercent, formatRelative } from '../lib/format'
import { HEALTH_VAR, healthOf } from '../lib/health'

/*
 * The processes behind a service.
 *
 * Every other number on this page is the pool's. A pool average is exactly
 * what hides the failure that wastes the most time in practice: nineteen
 * instances answer, the twentieth times out, the service sits at 95%, no
 * endpoint is to blame, and the afternoon goes into traces.
 *
 * Ranked by failures, then by traffic, because a list of forty pods is opened
 * to find the one that is wrong. The version is on the row for the same
 * reason: a half-applied deploy is two versions in one list, and the failing
 * half is usually all of one of them.
 */

interface Props {
  service: string
  refreshMs: number
}

export function Instances({ service, refreshMs }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()

  const loaded = useResource(
    (signal) => getInstances(service, { ...resolveWindow() }, signal),
    [resolveWindow, service],
    refreshMs,
  )

  const instances = loaded.data?.instances ?? []

  return (
    <Panel title={t('instances.title')} subtitle={t('instances.hint')} flush>
      {loaded.loading && instances.length === 0 ? (
        <Spinner label={t('instances.loading')} />
      ) : instances.length === 0 ? (
        <EmptyState title={t('instances.none')} hint={t('instances.none.hint')} />
      ) : (
        <table className="instances-table">
          <caption className="sr-only">{t('instances.caption', { service })}</caption>
          <thead>
            <tr>
              <th scope="col">{t('instances.column.instance')}</th>
              <th scope="col" className="num">
                {t('instances.column.calls')}
              </th>
              <th scope="col" className="num">
                {t('instances.column.failing')}
              </th>
              <th scope="col" className="num">
                {t('instances.column.p95')}
              </th>
              <th scope="col" className="num">
                {t('instances.column.lastSeen')}
              </th>
            </tr>
          </thead>
          <tbody>
            {instances.map((instance) => (
              <InstanceRow key={instance.id} instance={instance} />
            ))}
          </tbody>
        </table>
      )}
    </Panel>
  )
}

function InstanceRow({ instance }: { instance: ServiceInstance }) {
  const t = useT()
  const health = healthOf(instance)

  return (
    <tr>
      <th scope="row">
        <span className="instances-name">
          <i className="instances-dot" style={{ background: HEALTH_VAR[health] }} aria-hidden="true" />
          <span title={instance.id}>{instance.id}</span>
          {instance.version && <span className="instances-version">{instance.version}</span>}
        </span>
      </th>
      <td className="num">{formatCount(instance.calls)}</td>
      <td className={instance.errors > 0 ? 'num cell-bad' : 'num'}>
        {formatPercent(instance.error_rate)}
        <Delta
          now={instance.error_rate}
          before={instance.previous?.error_rate}
          unit="points"
          polarity="up-is-bad"
          metric={t('instances.column.failing')}
        />
      </td>
      <td className="num">
        {formatDurationNs(instance.latency.p95_ns)}
        <Delta
          now={instance.latency.p95_ns}
          before={instance.previous?.latency.p95_ns}
          unit="ratio"
          polarity="up-is-bad"
          metric={t('instances.column.p95')}
        />
      </td>
      <td className="num">{formatRelative(instance.last_seen)}</td>
    </tr>
  )
}
