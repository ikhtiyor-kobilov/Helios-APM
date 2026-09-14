import { Link } from 'react-router'

import { getService } from '../lib/api'
import type { ServiceDetail } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { formatCount, formatDurationNs, formatPercent } from '../lib/format'
import { HEALTH_RANK, healthOf } from '../lib/health'
import { useT } from '../i18n/I18nProvider'

/*
 * The endpoints behind a node's rollup, worst first.
 *
 * A service at 4% errors is not a service that is 4% broken — it is usually
 * one endpoint that is entirely broken while the rest are fine. Naming that
 * endpoint on the map is what saves the trip to the service page and back.
 */

/** Three. The panel is a step on the way to somewhere, and a full endpoint
 *  list belongs on the page this links to. */
const SHOWN = 3

interface Props {
  service: string
  search: string
  refreshMs: number
}

export function MapOperations({ service, search, refreshMs }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()

  const detail = useResource<ServiceDetail>(
    (signal) => getService(service, resolveWindow(), signal),
    [service, resolveWindow],
    refreshMs,
  )

  const worst = [...(detail.data?.operations ?? [])]
    // Health first, then traffic: the broken endpoint nobody calls is still
    // the one to name, but between two equally healthy ones the busier is the
    // more useful.
    .sort((a, b) => HEALTH_RANK[healthOf(b)] - HEALTH_RANK[healthOf(a)] || b.calls - a.calls)
    .slice(0, SHOWN)

  return (
    <section className="map-edges">
      <h3 className="map-edges-title">{t('map.detail.operations')}</h3>
      {worst.length === 0 ? (
        <p className="map-edges-empty">{t('map.detail.operations.none')}</p>
      ) : (
        <ul className="map-edges-list">
          {worst.map((op) => (
            <li key={`${op.kind}:${op.name}`}>
              <Link
                className="map-edge"
                to={{ pathname: `/services/${encodeURIComponent(service)}`, search }}
              >
                <span className="map-edge-name" title={op.name}>
                  {op.name}
                </span>
                <span className="map-edge-meta num">
                  {formatCount(op.calls)}
                  <span className={op.errors > 0 ? 'cell-bad' : 'cell-sub'}>
                    {' '}
                    {formatPercent(op.error_rate)}
                  </span>
                  <span className="cell-sub"> {formatDurationNs(op.latency.p99_ns)}</span>
                </span>
              </Link>
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
