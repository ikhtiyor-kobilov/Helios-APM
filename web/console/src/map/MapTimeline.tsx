import { useMemo } from 'react'

import { getRED } from '../lib/api'
import type { ChangeEvent, REDSeries } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import type { ChartMarker } from '../charts/TimeSeriesChart'
import { useT } from '../i18n/I18nProvider'
import { formatDurationNs, formatPercent, formatRate, formatRelative } from '../lib/format'
import { SelectField } from '../ui/Field'
import { Spinner } from '../ui/primitives'

/*
 * The window, under the map.
 *
 * A map is a photograph. Every number on it is an average over the window, and
 * an average cannot tell "it has been like this all hour" from "it started
 * four minutes ago" — which is the first thing anybody needs to know and the
 * one thing the picture above structurally cannot say.
 *
 * It follows the selection rather than sitting beside it. With a node selected
 * it is that node's line; with nothing selected it is every service the viewer
 * may see, summed, which is the honest answer to "is the system busier than it
 * was" and is a question about no single node. Both come from the same
 * endpoint, and the API's rule is the same one: a named service is one series,
 * an unnamed one is all of them.
 *
 * Deploys are drawn on it as markers, because "it changed" and "we changed it"
 * are the two halves of nearly every incident and reading them off two charts
 * is how people miss that they line up.
 */

/** Which measure the chart is showing. In the URL next to the selection, so a
 *  link to "checkout's error rate, last hour" is a link. */
export type TimelineMetric = 'throughput' | 'errors' | 'latency'

export function isTimelineMetric(value: string | null): value is TimelineMetric {
  return value === 'throughput' || value === 'errors' || value === 'latency'
}

/** Roughly this many buckets, whatever the window: enough to see a shape, few
 *  enough that each one is a real aggregate rather than a sample. */
const TARGET_BUCKETS = 90

interface Props {
  /** The selected node, or null for every service at once. */
  service: string | null
  metric: TimelineMetric
  onMetric: (metric: TimelineMetric) => void
  /** Deploys and rollbacks inside the window, already scoped to whatever the
   *  chart is showing. */
  deploys: ChangeEvent[]
  refreshMs: number
}

export function MapTimeline({ service, metric, onMetric, deploys, refreshMs }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()

  const series = useResource<REDSeries>(
    (signal) => {
      const window = resolveWindow()
      return getRED(
        { ...window, ...(service ? { service } : {}), step: stepFor(window) },
        signal,
      )
    },
    [service, resolveWindow],
    refreshMs,
  )

  const points = series.data?.points ?? []

  const chart = useMemo(() => {
    const timestamps = points.map((point) => point.timestamp)
    switch (metric) {
      case 'errors':
        return {
          timestamps,
          format: formatPercent,
          series: [
            {
              id: 'errors',
              label: t('map.trend.errors'),
              values: points.map((point) => point.error_rate),
              color: 'var(--error)',
              kind: 'area' as const,
            },
          ],
        }
      case 'latency':
        return {
          timestamps,
          format: formatDurationNs,
          series: [
            {
              id: 'p99',
              label: 'p99',
              values: points.map((point) => point.latency.p99_ns),
              color: 'var(--solar-500)',
            },
            // p50 beside it, thin. The gap between the two is the shape of the
            // tail, and a p99 on its own cannot show that the median never
            // moved — which is the difference between "everything is slow" and
            // "one in a hundred requests is".
            {
              id: 'p50',
              label: 'p50',
              values: points.map((point) => point.latency.p50_ns),
              color: 'var(--lunar-500)',
              weight: 'soft' as const,
            },
          ],
        }
      default:
        return {
          timestamps,
          format: formatRate,
          series: [
            {
              id: 'throughput',
              label: t('map.trend.throughput'),
              values: points.map((point) => point.calls_per_sec),
              color: 'var(--plasma-500)',
              kind: 'area' as const,
            },
          ],
        }
    }
  }, [points, metric, t])

  const markers: ChartMarker[] = useMemo(
    () =>
      deploys.map((change) => ({
        id: String(change.id),
        at: change.occurred_at,
        label: t('map.timeline.deploy', {
          service: change.service,
          when: formatRelative(change.occurred_at),
          version: change.version ?? '—',
        }),
      })),
    [deploys, t],
  )

  return (
    <section className="map-timeline" aria-labelledby="map-timeline-title">
      <header className="map-timeline-head">
        <div>
          <h3 id="map-timeline-title" className="map-section-title">
            {service
              ? t('map.timeline.title.service', { service })
              : t('map.timeline.title.all')}
          </h3>
          <p className="map-section-hint">
            {service ? t('map.timeline.hint.service') : t('map.timeline.hint.all')}
          </p>
        </div>

        <SelectField
          label={t('map.timeline.metric')}
          value={metric}
          onChange={(value) => onMetric(isTimelineMetric(value) ? value : 'throughput')}
          options={[
            { value: 'throughput', label: t('map.trend.throughput') },
            { value: 'errors', label: t('map.trend.errors') },
            { value: 'latency', label: t('map.trend.latency') },
          ]}
        />
      </header>

      {series.loading ? (
        <Spinner label={t('map.loading')} />
      ) : points.length < 2 ? (
        // Two points are the minimum a line can be drawn through, and one
        // bucket says nothing about a trend anyway.
        <p className="map-trend-empty">{t('map.trend.unavailable')}</p>
      ) : (
        <TimeSeriesChart
          timestamps={chart.timestamps}
          series={chart.series}
          format={chart.format}
          markers={markers}
          height={150}
          label={
            service
              ? t('map.timeline.title.service', { service })
              : t('map.timeline.title.all')
          }
        />
      )}
    </section>
  )
}

/*
 * A bucket width that gives the chart a usable number of points whatever the
 * window is, rounded to something a person would have typed.
 *
 * Not the finest available: a 24-hour window at the rollup's own minute grain
 * is 1440 points into 700 pixels, which is two aggregates per column and a
 * request twenty times larger than the picture it draws.
 */
export function stepFor(window: { from: string; to: string }): string {
  const seconds = (Date.parse(window.to) - Date.parse(window.from)) / 1000
  if (!Number.isFinite(seconds) || seconds <= 0) return '1m'

  const wanted = seconds / TARGET_BUCKETS
  // The rollup is per minute, so nothing finer than a minute exists to ask for.
  const choices = [60, 120, 300, 600, 900, 1800, 3600, 7200, 21600, 43200, 86400]
  const step = choices.find((choice) => choice >= wanted) ?? choices[choices.length - 1]!
  return step % 3600 === 0 ? `${step / 3600}h` : `${step / 60}m`
}
