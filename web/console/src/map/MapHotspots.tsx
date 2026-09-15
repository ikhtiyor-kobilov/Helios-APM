import { Link } from 'react-router'

import { getService } from '../lib/api'
import type { Dependency, OperationSummary, ServiceDetail } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { formatCount, formatDurationNs, formatPercent } from '../lib/format'
import { HEALTH_VAR, healthOf } from '../lib/health'
import { TechBadge } from './TechBadge'
import { identify } from './technology'

/*
 * Where the requests actually go wrong.
 *
 * Two questions, and they are not the same one. "Which of this service's own
 * endpoints is slow or failing" is about code somebody here wrote. "Which of
 * the things it calls is slow or failing" is about a database, a broker or
 * another team — and the answer decides which of two completely different
 * afternoons the reader is about to have. A single list mixing the two is the
 * shape most consoles ship and it is why people still open three tabs.
 *
 * Both lists are ranked by *total time*, not by the tail. A 4-second endpoint
 * called twice an hour is a curiosity; a 90ms one called forty times a second
 * is where the service's day goes. Errors override the ranking, because a
 * request that failed did not take any time worth optimising.
 */

/** Four. Beyond that this stops being a panel and becomes a page, and the page
 *  it would become already exists. */
const SHOWN = 4

interface Props {
  service: string
  search: string
  refreshMs: number
}

export function MapHotspots({ service, search, refreshMs }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()

  const detail = useResource<ServiceDetail>(
    (signal) => getService(service, resolveWindow(), signal),
    [service, resolveWindow],
    refreshMs,
  )

  const operations = rankOperations(detail.data?.operations ?? [])
  const dependencies = rankDependencies(detail.data?.downstreams ?? [])

  return (
    <div className="map-hotspots">
      <section aria-labelledby="map-hotspots-endpoints">
        <h3 id="map-hotspots-endpoints" className="map-section-title">
          {t('map.hotspots.endpoints')}
        </h3>
        <p className="map-section-hint">{t('map.hotspots.endpoints.hint')}</p>

        {operations.length === 0 ? (
          <p className="map-edges-empty">{t('map.hotspots.endpoints.none')}</p>
        ) : (
          <ul className="map-hotspot-list">
            {operations.map((op) => (
              <li key={`${op.kind}:${op.name}`}>
                <Link
                  className="map-hotspot"
                  to={{ pathname: '/traces', search: withService(search, service) }}
                  style={{ borderLeftColor: HEALTH_VAR[healthOf(op)] }}
                >
                  <span className="map-hotspot-name" title={op.name}>
                    {op.name}
                  </span>
                  <Numbers red={op} />
                </Link>
              </li>
            ))}
          </ul>
        )}
      </section>

      <section aria-labelledby="map-hotspots-deps">
        <h3 id="map-hotspots-deps" className="map-section-title">
          {t('map.hotspots.dependencies')}
        </h3>
        <p className="map-section-hint">{t('map.hotspots.dependencies.hint')}</p>

        {dependencies.length === 0 ? (
          <p className="map-edges-empty">{t('map.hotspots.dependencies.none')}</p>
        ) : (
          <ul className="map-hotspot-list">
            {dependencies.map((dep) => {
              const tech = identify({
                kind: 'infrastructure',
                connection_type: dep.connection_type,
              })
              return (
                <li key={`${dep.service}:${dep.connection_type}`}>
                  <Link
                    className="map-hotspot"
                    to={{ pathname: '/traces', search: withService(search, service) }}
                    style={{ borderLeftColor: HEALTH_VAR[healthOf(dep)] }}
                  >
                    <TechBadge tech={tech} size={15} />
                    <span className="map-hotspot-name" title={dep.service}>
                      {dep.service}
                    </span>
                    <Numbers red={dep} />
                  </Link>
                </li>
              )
            })}
          </ul>
        )}
      </section>
    </div>
  )
}

/** The three numbers, in the order they get asked about: how much, how much of
 *  it failed, how long it took. */
function Numbers({ red }: { red: { calls: number; errors: number; error_rate: number; latency: { p99_ns: number } } }) {
  const t = useT()
  return (
    <span className="map-hotspot-meta num">
      <span title={t('metric.calls')}>{formatCount(red.calls)}</span>
      <span className={red.errors > 0 ? 'cell-bad' : 'cell-sub'} title={t('metric.errors')}>
        {formatPercent(red.error_rate)}
      </span>
      <span className="cell-sub" title="p99">
        {formatDurationNs(red.latency.p99_ns)}
      </span>
    </span>
  )
}

/*
 * Total time, in nanoseconds, as far as a percentile lets it be estimated.
 *
 * p50 rather than p99: the median call is what most of the calls actually
 * cost, and multiplying the tail by the call count would rank a service by how
 * bad its worst minute was rather than by where its time went. It is an
 * estimate and it is only ever used to sort, never shown as a number — which
 * is the only reason a median standing in for a mean is honest here.
 */
export function timeSpent(red: { calls: number; latency: { p50_ns: number } }): number {
  return red.calls * red.latency.p50_ns
}

/** Anything failing first, then wherever the time goes. */
export function rankOperations(operations: OperationSummary[]): OperationSummary[] {
  return [...operations]
    .sort((a, b) => Number(b.errors > 0) - Number(a.errors > 0) || timeSpent(b) - timeSpent(a))
    .slice(0, SHOWN)
}

export function rankDependencies(dependencies: Dependency[]): Dependency[] {
  return [...dependencies]
    .sort((a, b) => Number(b.errors > 0) - Number(a.errors > 0) || timeSpent(b) - timeSpent(a))
    .slice(0, SHOWN)
}

function withService(search: string, name: string): string {
  const params = new URLSearchParams(search)
  params.delete('service')
  params.set('service', name)
  return `?${params.toString()}`
}
