import { useMemo } from 'react'

import { fillBuckets } from '../charts/buckets'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { getRED, getService } from '../lib/api'
import type { ChangeEvent, REDSeries, ServiceDetail } from '../lib/api'
import { formatDurationNs, formatPercent, formatRate } from '../lib/format'
import type { ChangeUnit, Polarity } from '../lib/delta'
import { Delta } from '../ui/Delta'
import { ErrorState, Spinner } from '../ui/primitives'
import { deployWindows } from './compareWindows'
import './deployCompare.css'

/*
 * A deploy, before and after: the half hour before it against what has
 * happened since (up to half an hour), for the service it shipped.
 *
 * The verdict beside a deploy is the watcher's word for it; this is the
 * numbers that word stands on, so somebody reading "regressed" can see by how
 * much — and somebody reading nothing can still look.
 */
export function DeployCompare({ change }: { change: ChangeEvent }) {
  const t = useT()
  const windows = useMemo(() => deployWindows(change.occurred_at), [change.occurred_at])
  const env = change.environment ? { env: change.environment } : {}

  const read = useResource<{ before: ServiceDetail; after: ServiceDetail; around: REDSeries } | null>(
    (signal) =>
      windows.ready
        ? Promise.all([
            getService(change.service, { ...windows.before, ...env }, signal),
            getService(change.service, { ...windows.after, ...env }, signal),
            getRED({ ...windows.around, ...env, service: change.service, step: '1m' }, signal),
          ]).then(([before, after, around]) => ({ before, after, around }))
        : Promise.resolve(null),
    [change.id, windows.ready],
  )

  const chart = useMemo(() => {
    const points = read.data ? fillBuckets(read.data.around) : []
    return {
      timestamps: points.map((point) => point.timestamp),
      p95: points.map((point) => (point.calls > 0 ? point.latency.p95_ns : null)),
      errorRate: points.map((point) => (point.calls > 0 ? point.error_rate : null)),
    }
  }, [read.data])

  if (!windows.ready) return <p className="deploy-compare-note">{t('compare.tooSoon')}</p>
  if (read.loading) return <Spinner label={t('compare.loading')} />
  if (read.error) return <ErrorState error={read.error} onRetry={read.reload} />
  if (!read.data) return null

  const { before, after } = read.data
  const deployMarker = [{ id: 'deploy', at: change.occurred_at, label: t('compare.marker', { version: change.version ?? '' }).trim() }]
  const rows: { label: string; before: number; after: number; format: (v: number) => string; unit: ChangeUnit; polarity: Polarity }[] = [
    { label: t('compare.rate'), before: before.calls_per_sec, after: after.calls_per_sec, format: formatRate, unit: 'ratio', polarity: 'neutral' },
    { label: t('compare.errorRate'), before: before.error_rate, after: after.error_rate, format: formatPercent, unit: 'points', polarity: 'up-is-bad' },
    { label: 'p50', before: before.latency.p50_ns, after: after.latency.p50_ns, format: formatDurationNs, unit: 'ratio', polarity: 'up-is-bad' },
    { label: 'p95', before: before.latency.p95_ns, after: after.latency.p95_ns, format: formatDurationNs, unit: 'ratio', polarity: 'up-is-bad' },
    { label: 'p99', before: before.latency.p99_ns, after: after.latency.p99_ns, format: formatDurationNs, unit: 'ratio', polarity: 'up-is-bad' },
  ]

  return (
    <div className="deploy-compare">
      <table className="deploy-compare-table">
        <caption className="visually-hidden">{t('compare.caption', { service: change.service })}</caption>
        <thead>
          <tr>
            <th scope="col">{t('compare.metric')}</th>
            <th scope="col" className="align-right">
              {t('compare.before')}
            </th>
            <th scope="col" className="align-right">
              {t('compare.after', { minutes: Math.round(windows.afterMs / 60_000) })}
            </th>
            <th scope="col" className="align-right">
              {t('compare.change')}
            </th>
          </tr>
        </thead>
        <tbody>
          {rows.map((row) => (
            <tr key={row.label}>
              <th scope="row">{row.label}</th>
              <td className="align-right num">{row.format(row.before)}</td>
              <td className="align-right num">{row.format(row.after)}</td>
              <td className="align-right num">
                <Delta now={row.after} before={row.before} unit={row.unit} polarity={row.polarity} metric={row.label} />
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <div className="deploy-compare-charts">
        <TimeSeriesChart
          label={t('compare.chart.latency', { service: change.service })}
          timestamps={chart.timestamps}
          markers={deployMarker}
          format={formatDurationNs}
          height={120}
          onRange={false}
          series={[{ id: 'p95', label: 'p95', values: chart.p95, color: 'var(--plasma-500)' }]}
        />
        <TimeSeriesChart
          label={t('compare.chart.errors', { service: change.service })}
          timestamps={chart.timestamps}
          markers={deployMarker}
          format={formatPercent}
          height={120}
          onRange={false}
          series={[{ id: 'errors', label: t('compare.errorRate'), values: chart.errorRate, color: 'var(--error)', kind: 'area' }]}
        />
      </div>
    </div>
  )
}
