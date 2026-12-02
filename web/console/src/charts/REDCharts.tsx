import { useMemo } from 'react'
import type { ReactNode } from 'react'

import { getAnnotations, getRED } from '../lib/api'
import type { REDSeries } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { fillBuckets } from './buckets'
import { TimeSeriesChart } from './TimeSeriesChart'
import type { ChartMarker } from './TimeSeriesChart'
import { EmptyState, ErrorState, Panel, Spinner } from '../ui/primitives'
import { formatDurationNs, formatPercent, formatRate } from '../lib/format'
import { HEALTH_THRESHOLDS } from '../lib/health'
import { WidenRange } from '../ui/WidenRange'

/*
 * Load, errors and response time over the window — the three charts every
 * AppDynamics dashboard opens with: for one service, for a list of them summed
 * (one application's tiers), or, with neither, every service the reader may
 * see summed.
 *
 * The three share an x axis and each keep their own y axis. Throughput, error
 * rate and latency have nothing in common as numbers, and putting two of them
 * on one pair of axes would draw a relationship the data does not claim.
 */

const THROUGHPUT = 'var(--solar-500)'
const LATENCY = 'var(--plasma-500)'
const ERRORS = 'var(--error)'

export function REDCharts({
  service,
  services,
  subject,
}: {
  service?: string
  services?: string[]
  subject: string
}) {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()

  // Joined once, so a new array with the same members is not a new query.
  const members = services?.join(',') ?? ''

  const series = useResource<REDSeries>(
    (signal) =>
      getRED(
        {
          ...resolveWindow(),
          ...(service ? { service } : members ? { services: members } : {}),
          step: range.step,
        },
        signal,
      ),
    [service, members, range.id, env],
    refresh.ms,
  )

  // The markers under the charts. Annotations are fetched separately from the
  // series because they are control-plane rows on a different clock: a chart
  // that reloaded its data every time somebody wrote a note would flicker for
  // everybody watching it.
  const annotations = useResource(
    (signal) => getAnnotations({ ...resolveWindow(), ...(service ? { service } : {}) }, signal),
    [service, range.id, env],
    refresh.ms,
  )

  const markers = useMemo<ChartMarker[]>(
    () =>
      (annotations.data?.annotations ?? []).map((annotation) => ({
        id: String(annotation.id),
        at: annotation.occurred_at,
        ...(annotation.ends_at ? { until: annotation.ends_at } : {}),
        // The author is part of the label: "rolled back" without a name is a
        // note nobody can follow up on.
        label: [annotation.kind, annotation.text, annotation.author && `— ${annotation.author}`]
          .filter(Boolean)
          .join(' '),
      })),
    [annotations.data],
  )

  // A bucket with no calls has no error rate and no latency to report. Zero
  // would be a measurement; null is the truth, and the chart leaves a gap.
  const chart = useMemo(() => {
    const points = series.data ? fillBuckets(series.data) : []
    const measured = <T,>(pick: (index: number) => T) =>
      points.map((point, index) => (point.calls > 0 ? pick(index) : null))

    return {
      timestamps: points.map((point) => point.timestamp),
      rate: points.map((point) => point.calls_per_sec),
      errorRate: measured((index) => points[index]!.error_rate),
      p50: measured((index) => points[index]!.latency.p50_ns),
      p95: measured((index) => points[index]!.latency.p95_ns),
      p99: measured((index) => points[index]!.latency.p99_ns),
    }
  }, [series.data])

  return (
    <>
      <div className="chart-grid-2">
        <Panel title={t('service.throughput')} subtitle={t('service.throughput.hint')}>
          <ChartBody resource={series}>
            <TimeSeriesChart
              label={t('service.chart.rateLabel', { name: subject })}
              timestamps={chart.timestamps}
              markers={markers}
              format={formatRate}
              series={[
                { id: 'rate', label: t('service.chart.rate'), values: chart.rate, color: THROUGHPUT, kind: 'area' },
              ]}
            />
          </ChartBody>
        </Panel>

        <Panel title={t('service.errors')} subtitle={t('service.errors.hint')}>
          <ChartBody resource={series}>
            <TimeSeriesChart
              label={t('service.chart.errorLabel', { name: subject })}
              timestamps={chart.timestamps}
              markers={markers}
              format={formatPercent}
              reference={{ value: HEALTH_THRESHOLDS.warn, label: t('service.degraded') }}
              series={[
                {
                  id: 'errors',
                  label: t('service.stat.errorRate'),
                  values: chart.errorRate,
                  color: ERRORS,
                  kind: 'area',
                },
              ]}
            />
          </ChartBody>
        </Panel>
      </div>

      <Panel title={t('service.latency')} subtitle={t('service.latency.hint')}>
        <ChartBody resource={series}>
          <TimeSeriesChart
            label={t('service.chart.latencyLabel', { name: subject })}
            height={200}
            timestamps={chart.timestamps}
            markers={markers}
            format={formatDurationNs}
            band={{ label: 'p50–p99', lower: chart.p50, upper: chart.p99, color: LATENCY }}
            series={[
              { id: 'p95', label: 'p95', values: chart.p95, color: LATENCY },
              { id: 'p50', label: 'p50', values: chart.p50, color: LATENCY, weight: 'soft' },
              { id: 'p99', label: 'p99', values: chart.p99, color: LATENCY, weight: 'soft' },
            ]}
          />
        </ChartBody>
      </Panel>
    </>
  )
}

function ChartBody({
  resource,
  children,
}: {
  resource: { loading: boolean; error: Error | null; reload: () => void; data: REDSeries | null }
  children: ReactNode
}) {
  const t = useT()
  if (resource.loading) return <Spinner label={t('series.loading')} />
  if (resource.error) return <ErrorState error={resource.error} onRetry={resource.reload} />
  if ((resource.data?.points.length ?? 0) === 0) {
    return <EmptyState title={t('series.empty.title')} hint={t('series.empty.hint')} action={<WidenRange />} />
  }
  return <>{children}</>
}
