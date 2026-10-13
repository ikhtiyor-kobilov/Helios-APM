import { useMemo } from 'react'

import type { DashboardPanel } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { Heatmap } from '../charts/Heatmap'
import { EmptyState, ErrorState, Panel, Spinner } from '../ui/primitives'
import { loadPanel } from './panels'
import type { WindowArgs } from './panels'

/*
 * One panel.
 *
 * It fetches its own source and hands the answer to the same chart components
 * the pillar pages use. Fetching per panel rather than once for the dashboard
 * is deliberate: the sources are unrelated endpoints, a slow one should not
 * hold up the other five, and one that fails should fail inside its own frame
 * instead of blanking the screen.
 */

/** Six colours, matching the metric explorer's. A panel with more lines than
 *  this is a panel nobody reads. */
const LINE_COLORS = [
  'var(--plasma-500)',
  'var(--solar-500)',
  'var(--ok)',
  'var(--error)',
  'var(--warn)',
  'var(--plasma-300)',
]

export function PanelCard({
  panel,
  window: range,
  actions,
}: {
  panel: DashboardPanel
  window: WindowArgs
  actions?: React.ReactNode
}) {
  const { t } = useI18n()

  const data = useResource(
    (signal) => loadPanel(panel, range, signal),
    // The panel's own definition is the dependency, not its identity: an
    // edited panel has to re-ask, and a reordered one must not.
    [panel.kind, JSON.stringify(panel.params), range.from, range.to, range.env],
  )

  const title = panel.title || t(`dashboard.kind.${panel.kind}`)

  const body = useMemo(() => {
    if (data.error) return <ErrorState error={data.error} onRetry={data.reload} />
    if (data.loading || !data.data) return <Spinner label={t('common.loading')} />
    const answer = data.data

    if (answer.empty) return <EmptyState title={t('dashboard.panel.empty')} />

    if (panel.chart === 'stat') {
      return (
        <div className="dashboard-stat">
          <span className="dashboard-stat__value">{answer.stat?.value ?? '—'}</span>
          <span className="dashboard-stat__label">{answer.stat?.label ?? ''}</span>
        </div>
      )
    }

    if (panel.chart === 'heatmap') {
      return answer.heatmap ? <Heatmap data={answer.heatmap} /> : <EmptyState title={t('dashboard.panel.empty')} />
    }

    // A bar chart of a time series (requests by grade) is stacked bars over
    // time; a bar chart of rows (log patterns) is the row list below.
    if (panel.chart === 'bar' && answer.timestamps.length > 0) {
      return (
        <TimeSeriesChart
          label={title}
          timestamps={answer.timestamps}
          format={answer.format}
          height={180}
          series={answer.series.map((line, index) => ({
            id: line.id,
            label: line.label,
            values: line.values,
            color: answer.colors?.[index] ?? LINE_COLORS[index % LINE_COLORS.length]!,
            kind: 'bar' as const,
          }))}
        />
      )
    }

    if (panel.chart === 'table' || panel.chart === 'bar') {
      const largest = Math.max(1, ...answer.rows.map((row) => Number(row.value.replace(/[^0-9.]/g, '')) || 0))
      return (
        <ul className="dashboard-rows">
          {answer.rows.map((row) => (
            <li key={row.key} className="dashboard-row">
              {/* A bar is the same row with its share drawn behind it, so the
                  two chart types cannot disagree about the numbers. */}
              {panel.chart === 'bar' && (
                <span
                  className="dashboard-row__bar"
                  style={{ width: `${((Number(row.value.replace(/[^0-9.]/g, '')) || 0) / largest) * 100}%` }}
                />
              )}
              <span className="dashboard-row__label" title={row.label}>
                {row.label}
              </span>
              <span className="dashboard-row__value">{row.value}</span>
              {row.detail && <span className="dashboard-row__detail">{row.detail}</span>}
            </li>
          ))}
        </ul>
      )
    }

    return (
      <TimeSeriesChart
        label={title}
        timestamps={answer.timestamps}
        format={answer.format}
        height={180}
        series={answer.series.map((line, index) => ({
          id: line.id,
          label: line.label,
          values: line.values,
          color: answer.colors?.[index] ?? LINE_COLORS[index % LINE_COLORS.length]!,
          kind: answer.stacked ? 'bar' : panel.chart === 'area' ? 'area' : 'line',
        }))}
      />
    )
  }, [data.data, data.error, data.loading, data.reload, panel.chart, t, title])

  return (
    <Panel title={title} actions={actions} className="dashboard-panel">
      {body}
    </Panel>
  )
}
