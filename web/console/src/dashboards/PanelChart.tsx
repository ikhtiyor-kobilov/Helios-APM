import { useMemo } from 'react'

import { NodeChart, drawnLines } from '../analysis/NodeRuntime'
import { fillBuckets } from '../charts/buckets'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { getRED, queryMetric } from '../lib/api'
import type { DashboardPanel, MetricResult, REDSeries } from '../lib/api'
import { formatDurationNs, formatPercent, formatRate } from '../lib/format'
import { useQueryState, useWindowResolver } from '../state/query'
import { EmptyState, ErrorState, Spinner } from '../ui/primitives'

/*
 * One panel of a dashboard, read through the same endpoints as the rest of
 * the console and on its window: a reader scoped to fewer services than the
 * dashboard's owner gets an empty panel, not somebody else's numbers.
 */

const COLOR = { rate: 'var(--accent-500)', errors: 'var(--error)', latency: 'var(--secondary-500)' }

export function panelTitle(t: (key: string, vars?: Record<string, string | number>) => string, panel: DashboardPanel): string {
  if (panel.title) return panel.title
  if (panel.kind === 'metric') return panel.service ? `${panel.metric} · ${panel.service}` : (panel.metric ?? '')
  return t(`dashboards.signal.${panel.signal}.of`, { service: panel.service || t('dashboards.allServices') })
}

export function PanelChart({ panel }: { panel: DashboardPanel }) {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()

  const data = useResource<{ red: REDSeries } | { metric: MetricResult }>(
    async (signal) => {
      if (panel.kind === 'red') {
        return { red: await getRED({ ...resolveWindow(), ...(panel.service ? { service: panel.service } : {}), step: range.step }, signal) }
      }
      return {
        metric: await queryMetric(
          {
            ...resolveWindow(),
            name: panel.metric ?? '',
            ...(panel.service ? { service: panel.service } : {}),
            ...(panel.agg ? { agg: panel.agg } : {}),
            // A dashboard panel is one look, not an investigation.
            max_series: 8,
          },
          signal,
        ),
      }
    },
    [panel.kind, panel.service, panel.signal, panel.metric, panel.agg, range.id, env],
    refresh.ms,
  )

  const title = panelTitle(t, panel)
  const red = useMemo(() => {
    if (!data.data || !('red' in data.data)) return null
    const points = fillBuckets(data.data.red)
    // A bucket with no calls has no error rate or latency: a gap, not a zero.
    const value = (i: number) => {
      const point = points[i]!
      if (panel.signal === 'rate') return point.calls_per_sec
      if (point.calls === 0) return null
      return panel.signal === 'errors' ? point.error_rate : point.latency.p95_ns
    }
    return { timestamps: points.map((point) => point.timestamp), values: points.map((_, i) => value(i)), empty: points.every((point) => point.calls === 0) }
  }, [data.data, panel.signal])

  if (data.error) return <ErrorState error={data.error} onRetry={data.reload} />
  if (!data.data) return <Spinner label={title} />

  if ('metric' in data.data) {
    if (drawnLines(data.data.metric).length === 0) return <EmptyState title={t('dashboards.panel.empty')} />
    return <NodeChart title={title} result={data.data.metric} />
  }
  if (!red || red.empty) return <EmptyState title={t('dashboards.panel.empty')} />
  const signal = panel.signal ?? 'rate'
  return (
    <figure className="node-chart">
      <figcaption>{title}</figcaption>
      <TimeSeriesChart
        label={title}
        timestamps={red.timestamps}
        height={160}
        format={signal === 'rate' ? formatRate : signal === 'errors' ? formatPercent : formatDurationNs}
        series={[{ id: signal, label: signal === 'latency' ? 'p95' : t(`dashboards.signal.${signal}`), values: red.values, color: COLOR[signal], kind: signal === 'latency' ? 'line' : 'area' }]}
      />
    </figure>
  )
}
