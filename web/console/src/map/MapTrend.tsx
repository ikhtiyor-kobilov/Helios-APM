import { getRED } from '../lib/api'
import type { REDSeries } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { Sparkline } from '../charts/Sparkline'
import { useT } from '../i18n/I18nProvider'

/*
 * The shape of the window behind the numbers.
 *
 * A p99 of 400ms is a different fact depending on whether it has been 400ms
 * all hour or arrived four minutes ago, and the rollup in the panel above
 * cannot tell the two apart. Three glanceable lines can.
 *
 * Only for the selected node, and only for a service: this is one request made
 * on a click, not a series carried on the map's own response for every node at
 * once, which would be a payload nobody reads most of.
 */

interface Props {
  service: string
  /** Bumped by the page's poll so the trend ages with the rest of the panel. */
  refreshMs: number
}

export function MapTrend({ service, refreshMs }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()

  const series = useResource<REDSeries>(
    (signal) => getRED({ ...resolveWindow(), service }, signal),
    [service, resolveWindow],
    refreshMs,
  )

  const points = series.data?.points ?? []
  // Two points are the minimum a line can be drawn through, and a single
  // bucket says nothing about a trend anyway.
  if (series.error || points.length < 2) {
    return <p className="map-trend-empty">{t('map.trend.unavailable')}</p>
  }

  return (
    <div className="map-trend">
      <Row
        label={t('map.trend.throughput')}
        values={points.map((p) => p.calls_per_sec)}
        color="var(--plasma-500)"
      />
      <Row
        label={t('map.trend.errors')}
        values={points.map((p) => p.error_rate)}
        color="var(--error)"
      />
      <Row
        label={t('map.trend.latency')}
        values={points.map((p) => p.latency.p99_ns)}
        color="var(--solar-500)"
      />
    </div>
  )
}

function Row({ label, values, color }: { label: string; values: number[]; color: string }) {
  return (
    <div className="map-trend-row">
      <span className="map-trend-label">{label}</span>
      <Sparkline values={values} label={label} color={color} />
    </div>
  )
}
