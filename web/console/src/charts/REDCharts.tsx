import { useMemo, useState } from 'react'
import type { ReactNode } from 'react'

import { getAnnotations, getRED } from '../lib/api'
import type { REDSeries } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useI18n, useT } from '../i18n/I18nProvider'
import { fillBuckets } from './buckets'
import { BASELINE_DAYS, DAY_MS, MAX_BASELINE_SECONDS, baselineBand, outsideBand } from './baseline'
import type { Band, PastDay } from './baseline'
import { shiftRange } from '../lib/timeRange'
import { formatClock } from '../lib/format'
import { TimeSeriesChart } from './TimeSeriesChart'
import type { ChartMarker } from './TimeSeriesChart'
import { EmptyState, ErrorState, Panel, Spinner } from '../ui/primitives'
import { formatDurationNs, formatPercent, formatRate } from '../lib/format'
import type { REDPoint } from '../lib/api'
import { HEALTH_THRESHOLDS } from '../lib/health'
import { WidenRange } from '../ui/WidenRange'

/*
 * Load, errors and response time over the window — the three charts every
 * classic APM dashboard opens with: for one service, for a list of them summed
 * (one application's tiers), or, with neither, every service the reader may
 * see summed.
 *
 * The three share an x axis and each keep their own y axis. Throughput, error
 * rate and latency have nothing in common as numbers, and putting two of them
 * on one pair of axes would draw a relationship the data does not claim.
 */

const THROUGHPUT = 'var(--accent-500)'
const LATENCY = 'var(--secondary-500)'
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
  const { t, tn } = useI18n()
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

  // The usual range, from the same buckets on each of the past seven days.
  // Asked only when switched on: it is seven more reads of the same rollup.
  const [showBaseline, setShowBaseline] = useState(readBaselineChoice)
  const baselineFits = range.seconds <= MAX_BASELINE_SECONDS
  const baselineOn = showBaseline && baselineFits
  const past = useResource<{ daysBack: number; points: REDPoint[] }[] | null>(
    (signal) => {
      if (!baselineOn) return Promise.resolve(null)
      const window = resolveWindow()
      return Promise.all(
        Array.from({ length: BASELINE_DAYS }, (_, i) => i + 1).map((daysBack) =>
          getRED(
            {
              ...window,
              ...shiftRange(window, (daysBack * DAY_MS) / 1000),
              ...(service ? { service } : members ? { services: members } : {}),
              step: range.step,
            },
            signal,
          )
            // A day that cannot be read is a missing sample, not a lost band.
            // A day with no points at all is a day the service was not
            // there (a lab switched off, before it existed): no sample. Filled,
            // it would read as a day of zero traffic and make every request
            // today look unusual.
            .then((answer) => ({ daysBack, points: answer.points.length > 0 ? fillBuckets(answer) : [] }))
            .catch(() => ({ daysBack, points: [] as REDPoint[] })),
        ),
      )
    },
    [baselineOn, service, members, range.id, env],
    // The past does not move, but a relative window slides along it.
    baselineOn ? 5 * 60_000 : 0,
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

  const baseline = useMemo(() => {
    if (!past.data) return null
    const starts = chart.timestamps.map((at) => Date.parse(at))
    const days = (pick: (point: REDPoint) => number | null): PastDay[] =>
      past.data!.map(({ daysBack, points }) => ({
        daysBack,
        values: new Map(points.map((point) => [Date.parse(point.timestamp), pick(point)])),
      }))
    const rate = baselineBand(starts, days((point) => point.calls_per_sec))
    const errorRate = baselineBand(starts, days((point) => (point.calls > 0 ? point.error_rate : null)))
    const p95 = baselineBand(starts, days((point) => (point.calls > 0 ? point.latency.p95_ns : null)))
    return {
      rate,
      errorRate,
      p95,
      outliers: {
        rate: outsideBand(chart.rate, rate, { below: true }),
        // Under a percentage point past the usual is not news on a chart.
        errorRate: outsideBand(chart.errorRate, errorRate, { minDelta: 0.01 }),
        p95: outsideBand(chart.p95, p95),
      },
    }
  }, [past.data, chart])

  const usual = t('baseline.band')
  const bandOf = (band: Band, color: string) => ({ label: usual, lower: band.lower, upper: band.upper, color })
  const note = (indexes: readonly number[] | undefined) =>
    indexes && indexes.length > 0 ? (
      <p className="baseline-note">
        {tn('baseline.outside', indexes.length, { when: indexes.slice(0, 5).map((i) => formatClock(chart.timestamps[i]!)).join(', ') })}
      </p>
    ) : null

  return (
    <>
      <div className="baseline-toggle">
        <button
          type="button"
          className="button"
          aria-pressed={baselineOn}
          disabled={!baselineFits}
          title={baselineFits ? t('baseline.hint') : t('baseline.tooWide')}
          onClick={() => {
            writeBaselineChoice(!showBaseline)
            setShowBaseline(!showBaseline)
          }}
        >
          {t('baseline.toggle')}
        </button>
        {baselineOn && past.loading && <span className="baseline-loading">{t('baseline.loading')}</span>}
      </div>
      <div className="chart-grid-2">
        <Panel title={t('service.throughput')} subtitle={t('service.throughput.hint')}>
          <ChartBody resource={series}>
            <TimeSeriesChart
              label={t('service.chart.rateLabel', { name: subject })}
              timestamps={chart.timestamps}
              markers={markers}
              format={formatRate}
              {...(baseline ? { band: bandOf(baseline.rate, 'var(--fg-faint)'), outliers: baseline.outliers.rate } : {})}
              series={[
                { id: 'rate', label: t('service.chart.rate'), values: chart.rate, color: THROUGHPUT, kind: 'area' },
              ]}
            />
            {note(baseline?.outliers.rate)}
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
              {...(baseline ? { band: bandOf(baseline.errorRate, 'var(--fg-faint)'), outliers: baseline.outliers.errorRate } : {})}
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
            {note(baseline?.outliers.errorRate)}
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
            // With the usual range on, the band is p95's usual range and p95 is
            // the line read against it; the p50–p99 spread would be a second
            // band the chart cannot draw.
            band={baseline ? bandOf(baseline.p95, 'var(--fg-faint)') : { label: 'p50–p99', lower: chart.p50, upper: chart.p99, color: LATENCY }}
            {...(baseline ? { outliers: baseline.outliers.p95 } : {})}
            series={[
              { id: 'p95', label: 'p95', values: chart.p95, color: LATENCY },
              { id: 'p50', label: 'p50', values: chart.p50, color: LATENCY, weight: 'soft' },
              { id: 'p99', label: 'p99', values: chart.p99, color: LATENCY, weight: 'soft' },
            ]}
          />
          {note(baseline?.outliers.p95)}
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

const BASELINE_KEY = 'sirius.baseline'

/** The switch is remembered per browser: somebody who reads charts against
 *  their usual range wants it on every page, not only the one they set it on. */
function readBaselineChoice(): boolean {
  try {
    return window.localStorage.getItem(BASELINE_KEY) === '1'
  } catch {
    return false
  }
}

function writeBaselineChoice(on: boolean) {
  try {
    if (on) window.localStorage.setItem(BASELINE_KEY, '1')
    else window.localStorage.removeItem(BASELINE_KEY)
  } catch {
    // The switch still works for this page.
  }
}
