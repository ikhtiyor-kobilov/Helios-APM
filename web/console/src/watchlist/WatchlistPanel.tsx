import { useMemo } from 'react'
import { Link, useLocation } from 'react-router'

import { Sparkline } from '../charts/Sparkline'
import type { ServiceSummary, ServiceTrendsResponse } from '../lib/api'
import { formatDurationNs, formatPercent, formatRate } from '../lib/format'
import { HEALTH_VAR, healthOf } from '../lib/health'
import { alignTrends } from '../lib/trends'
import { useI18n } from '../i18n/I18nProvider'
import { StatusDot } from '../ui/primitives'
import { StarButton } from './StarButton'
import { useWatchlist } from './WatchlistProvider'
import './watchlist.css'

/*
 * The starred services, first on the home page: the handful somebody is
 * responsible for, read before the estate. Nothing is drawn until something
 * is starred — an empty box asking to be filled is noise on a page that is
 * already full.
 *
 * It fetches nothing of its own. The service rollup and the trends are what
 * the page already holds, so a star costs no query.
 */
export function WatchlistPanel({
  services,
  trends,
}: {
  services: readonly ServiceSummary[] | null
  trends: ServiceTrendsResponse | null
}) {
  const { t } = useI18n()
  const { search } = useLocation()
  const { watched } = useWatchlist()

  const byName = useMemo(() => new Map((services ?? []).map((service) => [service.name, service])), [services])
  const trendOf = useMemo(
    () => (trends ? alignTrends(trends.trends ?? [], trends).byService : null),
    [trends],
  )

  if (watched.length === 0) return null

  return (
    <section className="watchlist" aria-labelledby="watchlist-title">
      <h2 className="watchlist-title" id="watchlist-title">
        {t('watch.title')}
      </h2>
      <ul className="watchlist-grid">
        {watched.map((name) => {
          const service = byName.get(name)
          // A star on a service that sent nothing in the window stays: it is
          // the quiet one somebody wanted to keep an eye on, and "no traffic"
          // is the reading.
          const health = service ? healthOf(service) : 'idle'
          const calls = trendOf?.get(name)?.calls
          return (
            <li key={name} className={`watch-tile watch-${health}`}>
              <div className="watch-head">
                <StatusDot health={health} />
                <Link className="watch-name" to={{ pathname: `/services/${encodeURIComponent(name)}`, search }}>
                  {name}
                </Link>
                <StarButton name={name} />
              </div>
              {service ? (
                <dl className="watch-numbers num">
                  <div>
                    <dt>{t('watch.rate')}</dt>
                    <dd>{formatRate(service.calls_per_sec)}</dd>
                  </div>
                  <div>
                    <dt>{t('watch.errors')}</dt>
                    <dd>{formatPercent(service.error_rate)}</dd>
                  </div>
                  <div>
                    <dt>p95</dt>
                    <dd>{formatDurationNs(service.latency.p95_ns)}</dd>
                  </div>
                </dl>
              ) : (
                <p className="watch-quiet">{t('watch.quiet')}</p>
              )}
              {calls && <Sparkline values={calls} label={t('watch.trend', { name })} color={HEALTH_VAR[health]} width={200} height={28} />}
            </li>
          )
        })}
      </ul>
    </section>
  )
}
