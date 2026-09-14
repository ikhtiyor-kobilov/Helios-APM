import { useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router'

import { getMetricNames, getMetricSeries, queryMetric } from '../lib/api'
import type { MetricResult, MetricSeriesInfo } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import './metrics.css'

/*
 * The metric explorer.
 *
 * A picker and one chart, rather than a dashboard builder: what an operator
 * needs at 3am is "show me this number for this host over this window", and
 * every dashboard product on earth already exists for the other case.
 *
 * The aggregation is offered but the rate is not. A cumulative counter's stored
 * value is its running total, so charting the average of it would chart how
 * long the process has been up; the API derives the rate from the series kind
 * and says so in the response, and this page repeats what it was told.
 */

/** One colour per line. Six, because a chart with more lines than this is a
 *  chart nobody reads — the query caps the series count for the same reason. */
const LINE_COLORS = [
  'var(--plasma-500)',
  'var(--solar-500)',
  'var(--ok)',
  'var(--error)',
  'var(--warn)',
  'var(--plasma-300)',
]

const AGGREGATIONS = [
  { value: 'avg', label: 'Average' },
  { value: 'max', label: 'Maximum' },
  { value: 'min', label: 'Minimum' },
  { value: 'sum', label: 'Sum' },
  { value: 'quantile', label: 'Quantile (histograms)' },
]

export function Metrics() {
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()
  const [params, setParams] = useSearchParams()
  const [search, setSearch] = useState('')

  const name = params.get('name') ?? ''
  const service = params.get('service') ?? ''
  const agg = params.get('agg') ?? 'avg'
  const groupBy = params.get('group_by') ?? ''
  const quantile = Number(params.get('quantile')) || 0.99

  const setParam = (key: string, value: string) => {
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        if (value) next.set(key, value)
        else next.delete(key)
        return next
      },
      { replace: true },
    )
  }

  const names = useResource<{ names: string[] | null }>(
    (signal) => getMetricNames({ ...(search ? { q: search } : {}), limit: 300 }, signal),
    [search],
  )

  const series = useResource<{ series: MetricSeriesInfo[] | null }>(
    (signal) => (name ? getMetricSeries({ name, limit: 300 }, signal) : Promise.resolve({ series: [] })),
    [name],
  )

  const chart = useResource<MetricResult | null>(
    (signal) =>
      name
        ? queryMetric(
            {
              ...resolveWindow(),
              name,
              ...(service ? { service } : {}),
              agg,
              ...(agg === 'quantile' ? { quantile } : {}),
              ...(groupBy ? { group_by: groupBy } : {}),
            },
            signal,
          )
        : Promise.resolve(null),
    [name, service, agg, groupBy, quantile, range.id, env],
    refresh.ms,
  )

  // Every attribute key any series of this metric carries, which is exactly the
  // set a chart can be broken down by.
  const groupKeys = useMemo(() => {
    const keys = new Set<string>()
    for (const entry of series.data?.series ?? []) {
      for (const key of Object.keys(entry.attributes ?? {})) keys.add(key)
    }
    return [...keys].sort()
  }, [series.data])

  const metricNames = names.data?.names ?? []

  // A metric that is gone from the picker should not leave a stale chart
  // behind claiming to be current.
  useEffect(() => {
    if (name && metricNames.length > 0 && !metricNames.includes(name) && !search) {
      setParam('name', '')
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [metricNames, name, search])

  const lines = chart.data?.lines ?? []
  const timestamps = useMemo(() => {
    // Every line is bucketed on the same grid, so the longest one carries the
    // axis. A line that started late is short, not misaligned.
    let longest: string[] = []
    for (const line of lines) {
      const points = line.points ?? []
      if (points.length > longest.length) longest = points.map((p) => p.timestamp)
    }
    return longest
  }, [lines])

  const unit = chart.data?.unit ?? ''

  return (
    <div className="page">
      <PageHeader title="Metrics" meta="Infrastructure and runtime numbers, beside the traces." />

      <div className="metric-layout">
        <Panel title="Metrics">
          {/* The name is an aria-label rather than a visible one: the box is
              directly under the panel's own heading in a narrow rail, and a
              second line of label there explains less than it costs. A
              placeholder is not a name — it is gone as soon as somebody types,
              and it is not announced at all by half the readers in use. */}
          <input
            type="search"
            className="metric-search"
            aria-label="Filter metrics by name"
            value={search}
            placeholder="Filter by name"
            onChange={(e) => setSearch(e.target.value)}
          />
          {names.error ? (
            <ErrorState error={names.error} onRetry={names.reload} />
          ) : names.loading ? (
            <Spinner label="Reading the catalogue" />
          ) : metricNames.length === 0 ? (
            <EmptyState
              title="No metrics yet"
              hint="Point an OTLP exporter or a Collector at /v1/metrics and they appear here."
            />
          ) : (
            <ul className="metric-names">
              {metricNames.map((entry) => (
                <li key={entry}>
                  <button
                    type="button"
                    className={entry === name ? 'metric-name metric-name-active' : 'metric-name'}
                    onClick={() => {
                      setParam('name', entry)
                      setParam('group_by', '')
                    }}
                  >
                    {entry}
                  </button>
                </li>
              ))}
            </ul>
          )}
        </Panel>

        <div className="metric-main">
          {!name ? (
            <Panel>
              <EmptyState title="Pick a metric" hint="The chart is drawn for one metric at a time." />
            </Panel>
          ) : (
            <>
              <Panel
                title={name}
                actions={
                  chart.data ? (
                    <span className="metric-meta">
                      <Pill>{chart.data.kind || 'unknown'}</Pill>
                      <Pill title="What the API actually computed">{chart.data.aggregation}</Pill>
                      {unit && <Pill>{unit}</Pill>}
                    </span>
                  ) : null
                }
              >
                <div className="metric-controls">
                  <label className="metric-field">
                    <span>Aggregation</span>
                    <select value={agg} onChange={(e) => setParam('agg', e.target.value)}>
                      {AGGREGATIONS.map((option) => (
                        <option key={option.value} value={option.value}>
                          {option.label}
                        </option>
                      ))}
                    </select>
                  </label>

                  {agg === 'quantile' && (
                    <label className="metric-field">
                      <span>Quantile</span>
                      <select
                        value={String(quantile)}
                        onChange={(e) => setParam('quantile', e.target.value)}
                      >
                        {['0.5', '0.9', '0.95', '0.99'].map((level) => (
                          <option key={level} value={level}>
                            p{level.slice(2)}
                          </option>
                        ))}
                      </select>
                    </label>
                  )}

                  <label className="metric-field">
                    <span>Break down by</span>
                    <select value={groupBy} onChange={(e) => setParam('group_by', e.target.value)}>
                      <option value="">Nothing — one line</option>
                      {groupKeys.map((key) => (
                        <option key={key} value={key}>
                          {key}
                        </option>
                      ))}
                    </select>
                  </label>
                </div>

                {chart.data?.aggregation === 'rate' && (
                  <p className="metric-note">
                    This is a cumulative counter, so it is charted as a per-second rate. The stored
                    value is the running total, and averaging that would chart the process uptime.
                  </p>
                )}
                {chart.data?.truncated && (
                  <p className="metric-note metric-note-warn">
                    Showing the first series only — this metric has more than the chart draws. Narrow
                    it with a service or a break-down.
                  </p>
                )}
              </Panel>

              <Panel title="Chart">
                {chart.error ? (
                  <ErrorState error={chart.error} onRetry={chart.reload} />
                ) : chart.loading ? (
                  <Spinner label="Reading points" />
                ) : lines.length === 0 || timestamps.length === 0 ? (
                  <EmptyState
                    title="Nothing reported in this window"
                    hint="Widen the range, or check that the exporter is still running."
                  />
                ) : (
                  <TimeSeriesChart
                    label={`${name} over time`}
                    timestamps={timestamps}
                    format={(value) => formatMetricValue(value, unit)}
                    height={240}
                    series={lines.map((line, index) => ({
                      id: labelOf(line.labels) || 'series',
                      label: labelOf(line.labels) || name,
                      values: (line.points ?? []).map((p) => p.value),
                      color: LINE_COLORS[index % LINE_COLORS.length],
                    }))}
                  />
                )}
              </Panel>
            </>
          )}
        </div>
      </div>
    </div>
  )
}

/** A line's name: its grouping values, or nothing when the query drew one line. */
function labelOf(labels: Record<string, string> | null): string {
  if (!labels) return ''
  return Object.entries(labels)
    .map(([key, value]) => `${key}=${value || '∅'}`)
    .join(' ')
}

/**
 * Renders a value with the unit the metric declared.
 *
 * Only bytes and seconds are special-cased. They are the two UCUM units where
 * the raw number is unreadable — 4294967296 and 0.0032 — and inventing a
 * conversion for a unit HELIOS does not understand would be worse than showing
 * the number the exporter sent.
 */
export function formatMetricValue(value: number, unit: string): string {
  if (!Number.isFinite(value)) return '—'

  if (unit === 'By' || unit === 'bytes') {
    const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
    let scaled = Math.abs(value)
    let index = 0
    while (scaled >= 1024 && index < units.length - 1) {
      scaled /= 1024
      index += 1
    }
    return `${(value < 0 ? -scaled : scaled).toFixed(index === 0 ? 0 : 1)} ${units[index]}`
  }

  if (unit === 's') {
    if (Math.abs(value) < 1) return `${(value * 1000).toFixed(1)} ms`
    return `${value.toFixed(2)} s`
  }

  const magnitude = Math.abs(value)
  if (magnitude >= 1000) return value.toFixed(0)
  if (magnitude >= 1) return value.toFixed(2)
  if (magnitude === 0) return '0'
  // Number() drops the trailing zeros toPrecision leaves behind: 0.42 is the
  // value the exporter sent, and "0.420" claims a precision it never had.
  return String(Number(value.toPrecision(3)))
}
