import { useMemo } from 'react'
import type { ReactNode } from 'react'

import { useInsight, COMPARES } from './RequestInsight'
import type { Compare } from './RequestInsight'
import { GRADE_VAR, fillRequestBuckets, meanNs, worstCategory } from './grades'
import type { RequestBucket } from '../lib/api'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import type { ChartMarker, ChartPick, ChartSeries } from '../charts/TimeSeriesChart'
import { useT } from '../i18n/I18nProvider'
import { SelectField } from '../ui/Field'
import { EmptyState, ErrorState, Panel, Spinner } from '../ui/primitives'
import { formatCount, formatDurationNs, formatPerMinute, perMinuteUnit } from '../lib/format'
import { WidenRange } from '../ui/WidenRange'

/*
 * The four charts every performance screen needs, drawn from one summary:
 *
 *   requests   — every bucket's requests stacked by grade, so a stripe of
 *                slow or failed requests is visible as colour, not inferred
 *                from an average;
 *   load       — requests a minute, with the comparison dashed under it;
 *   response   — mean and p95, with the comparison's mean dashed;
 *   errors     — failed requests and 4xx a minute, with the comparison.
 *
 * A click on any of them opens the requests of that bucket (the worst kind
 * it has, for the stacked chart; slow ones for response time; failures for
 * errors), and a drag zooms the whole console into the stretch.
 */

export type InsightChart = 'grades' | 'load' | 'response' | 'errors'

const LOAD = 'var(--secondary-500)'
const RESPONSE = 'var(--accent-300)'
const BASELINE = 'var(--fg-faint)'

export function RequestCharts({
  charts = ['grades', 'load', 'response', 'errors'],
  compact = false,
  markers,
}: {
  charts?: InsightChart[]
  /** One column of short charts with no panel chrome: the map's side panel. */
  compact?: boolean
  markers?: ChartMarker[]
}) {
  const t = useT()
  const { summary, open, stepSeconds, compare, setCompare } = useInsight()

  const view = useMemo(() => {
    const data = summary.data
    if (!data?.series || !data.range) return null
    const points = fillRequestBuckets(data.series, data.range.from, data.range.to, stepSeconds)
    const before =
      compare !== 'none' && data.compare && data.previous_series
        ? fillRequestBuckets(data.previous_series, data.compare.from, data.compare.to, stepSeconds)
        : null
    const perMin = (count: number) => (count / stepSeconds) * 60
    // Aligned by position: the comparison window is the same width, so its
    // nth bucket is the same moment of its own day or week.
    const align = (pick: (b: RequestBucket) => number | null) =>
      before ? points.map((_, i) => (before[i] ? pick(before[i]!) : null)) : null
    return {
      points,
      timestamps: points.map((p) => p.ts),
      load: points.map((p) => perMin(p.calls)),
      loadBefore: align((b) => perMin(b.calls)),
      mean: points.map(meanNs),
      p95: points.map((p) => (p.calls > 0 ? p.p95_ns : null)),
      meanBefore: align(meanNs),
      errors: points.map((p) => perMin(p.errors)),
      client: points.map((p) => perMin(p.http_4xx)),
      errorsBefore: align((b) => perMin(b.errors)),
    }
  }, [summary.data, compare, stepSeconds])

  if (summary.loading && !summary.data) return <Spinner label={t('insight.loading')} />
  if (summary.error && !summary.data) return <ErrorState error={summary.error} onRetry={summary.reload} />
  if (!view || view.points.length === 0) {
    return <EmptyState title={t('series.empty.title')} hint={t('series.empty.hint')} action={<WidenRange />} />
  }

  const pickWith = (category: (b: RequestBucket) => ReturnType<typeof worstCategory>) => (pick: ChartPick) => {
    const bucket = view.points[pick.index]
    open({ category: bucket ? category(bucket) : '', from: pick.from, to: pick.to })
  }
  const compareLabel = t(`insight.compare.${compare}`)
  const withBaseline = (series: ChartSeries[], values: (number | null)[] | null, id: string): ChartSeries[] =>
    values ? [...series, { id: `${id}-before`, label: compareLabel, values, color: BASELINE, dashed: true }] : series

  const height = compact ? 112 : 168
  const blocks: Record<InsightChart, { title: string; hint: string; chart: ReactNode }> = {
    grades: {
      title: t('insight.chart.grades'),
      hint: t('insight.chart.grades.hint'),
      chart: (
        <TimeSeriesChart
          label={t('insight.chart.grades')}
          height={height}
          timestamps={view.timestamps}
          markers={markers}
          format={formatCount}
          legend="total"
          onPick={pickWith(worstCategory)}
          series={(['normal', 'slow', 'very_slow', 'stalled', 'error'] as const).map((grade) => ({
            id: grade,
            label: t(`insight.category.${grade}`),
            values: view.points.map((p) => (grade === 'error' ? p.errors : p[grade])),
            color: GRADE_VAR[grade],
            kind: 'bar' as const,
          }))}
        />
      ),
    },
    load: {
      title: t('insight.chart.load'),
      hint: t('insight.chart.load.hint'),
      chart: (
        <TimeSeriesChart
          label={t('insight.chart.load')}
          height={height}
          timestamps={view.timestamps}
          markers={markers}
          format={(v) => `${formatPerMinute(v)}${perMinuteUnit()}`}
          onPick={pickWith(() => '')}
          series={withBaseline(
            [{ id: 'load', label: t('insight.chart.load'), values: view.load, color: LOAD, kind: 'area' }],
            view.loadBefore,
            'load',
          )}
        />
      ),
    },
    response: {
      title: t('insight.chart.response'),
      hint: t('insight.chart.response.hint'),
      chart: (
        <TimeSeriesChart
          label={t('insight.chart.response')}
          height={height}
          timestamps={view.timestamps}
          markers={markers}
          format={formatDurationNs}
          onPick={pickWith((b) => (b.stalled + b.very_slow + b.slow > 0 ? (b.stalled ? 'stalled' : b.very_slow ? 'very_slow' : 'slow') : ''))}
          series={withBaseline(
            [
              { id: 'p95', label: 'p95', values: view.p95, color: RESPONSE, weight: 'soft' },
              { id: 'mean', label: t('insight.mean'), values: view.mean, color: RESPONSE, kind: 'area' },
            ],
            view.meanBefore,
            'mean',
          )}
        />
      ),
    },
    errors: {
      title: t('insight.chart.errors'),
      hint: t('insight.chart.errors.hint'),
      chart: (
        <TimeSeriesChart
          label={t('insight.chart.errors')}
          height={height}
          timestamps={view.timestamps}
          markers={markers}
          format={(v) => `${formatPerMinute(v)}${perMinuteUnit()}`}
          onPick={pickWith((b) => (b.errors > 0 ? 'error' : b.http_4xx > 0 ? '4xx' : ''))}
          series={withBaseline(
            [
              { id: 'errors', label: t('insight.category.error'), values: view.errors, color: GRADE_VAR.error, kind: 'area' },
              { id: '4xx', label: t('insight.category.4xx'), values: view.client, color: GRADE_VAR['4xx'] },
            ],
            view.errorsBefore,
            'errors',
          )}
        />
      ),
    },
  }

  const compareControl = (
    <SelectField
      className="compare-control"
      label={t('insight.compare')}
      value={compare}
      onChange={(value) => setCompare(value as Compare)}
      options={COMPARES.map((option) => ({ value: option, label: t(`insight.compare.${option}`) }))}
    />
  )

  if (compact) {
    return (
      <div className="insight-compact-charts">
        <div className="insight-compact-head">{compareControl}</div>
        {charts.map((id) => (
          <section key={id} className="insight-compact-chart">
            <h4>{blocks[id].title}</h4>
            {blocks[id].chart}
          </section>
        ))}
      </div>
    )
  }

  return (
    <div className="insight-charts">
      {charts.map((id, index) => (
        <Panel
          key={id}
          title={blocks[id].title}
          subtitle={blocks[id].hint}
          actions={index === 0 ? compareControl : undefined}
          className={id === 'grades' ? 'insight-chart insight-chart-wide' : 'insight-chart'}
        >
          {blocks[id].chart}
        </Panel>
      ))}
    </div>
  )
}
