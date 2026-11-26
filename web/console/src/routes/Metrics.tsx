import { useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router'

import { getMetricNames, getMetricSeries, queryMetric } from '../lib/api'
import type { MetricResult, MetricSeriesInfo } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { metricChart } from '../charts/buckets'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { DataTable } from '../ui/DataTable'
import type { Column } from '../ui/DataTable'
import { formatRelative, formatDecimal, formatPercent } from '../lib/format'
import { SelectField } from '../ui/Field'
import { MetricTree } from '../metrics/MetricTree'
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

/* Keys, not labels: this is a module constant, built at import time before a
   locale has been resolved, so a label baked in here would be whichever
   language happened to load first. */
const AGGREGATIONS = ['avg', 'max', 'min', 'sum', 'quantile']

/* The quantiles worth offering, and what each of them is a claim about. A
   `<option>` could carry only its own name, so p50 and p99 arrived on this
   page as four numbers with no way to tell what picking one meant. */
const QUANTILES = ['0.5', '0.9', '0.95', '0.99']

export function Metrics() {
  const t = useT()
  const resolveWindow = useAppWindowResolver()
  const { range, env, app, refresh } = useQueryState()
  const [params, setParams] = useSearchParams()
  const [search, setSearch] = useState('')

  const name = params.get('name') ?? ''
  const service = params.get('service') ?? ''
  const agg = params.get('agg') ?? 'avg'
  const groupBy = params.get('group_by') ?? ''
  const quantile = Number(params.get('quantile')) || 0.99

  // One patch per change, never two calls: setParams hands each updater the URL
  // of the render it was called from, not the one a previous call queued, so a
  // second call in the same click would write the first one's change back out.
  const setParam = (patch: Record<string, string>) => {
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        for (const [key, value] of Object.entries(patch)) {
          if (value) next.set(key, value)
          else next.delete(key)
        }
        return next
      },
      { replace: true },
    )
  }

  const names = useResource<{ names: string[] | null }>(
    // The pickers narrow with the chart: a name only another application
    // reports would draw an empty chart here.
    (signal) => getMetricNames({ ...(search ? { q: search } : {}), ...(app ? { app } : {}), limit: 300 }, signal),
    [search, app],
  )

  // With a metric picked, its series (for the group-by choices); without one,
  // every series there is — the catalogue the page opens on, so the first
  // screen is a list of what can be charted rather than an empty box.
  const series = useResource<{ series: MetricSeriesInfo[] | null }>(
    (signal) => getMetricSeries({ ...(name ? { name } : {}), ...(app ? { app } : {}), limit: 300 }, signal),
    [name, app],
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
    [name, service, agg, groupBy, quantile, range.id, env, app],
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
      setParam({ name: '' })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [metricNames, name, search])

  const lines = chart.data?.lines ?? []
  // Every line on the window's grid: one that started late or skipped a bucket
  // keeps its own times instead of borrowing the longest line's.
  const { timestamps, values } = useMemo(
    () => (chart.data ? metricChart(chart.data) : { timestamps: [], values: [] }),
    [chart.data],
  )

  const unit = chart.data?.unit ?? ''

  return (
    <div className="page">
      <PageHeader title={t('metrics.title')} meta={t('metrics.meta')} />

      <div className="metric-layout">
        {/* Not "Metrics" again — that is the page's own title directly
            above it. This says what the rail is for. */}
        <Panel
          title={t('metrics.picker')}
          subtitle={metricNames.length > 0 ? t('metrics.picker.count', { count: String(metricNames.length) }) : undefined}
        >
          {/* The name is an aria-label rather than a visible one: the box is
              directly under the panel's own heading in a narrow rail, and a
              second line of label there explains less than it costs. A
              placeholder is not a name — it is gone as soon as somebody types,
              and it is not announced at all by half the readers in use. */}
          <input
            type="search"
            className="metric-search"
            aria-label={t('metrics.filter')}
            value={search}
            placeholder={t('metrics.filter.placeholder')}
            onChange={(e) => setSearch(e.target.value)}
          />
          {names.error ? (
            <ErrorState error={names.error} onRetry={names.reload} />
          ) : names.loading ? (
            <Spinner label={t('metrics.loading')} />
          ) : metricNames.length === 0 ? (
            <EmptyState
              title={t('metrics.empty.title')}
              hint={t('metrics.empty.hint')}
            />
          ) : (
            <MetricTree
              names={metricNames}
              selected={name}
              searching={search !== ''}
              onPick={(entry) => setParam({ name: entry, group_by: '' })}
            />
          )}
        </Panel>

        <div className="metric-main">
          {!name ? (
            <Panel title={t('metrics.catalog.title')} subtitle={t('metrics.catalog.hint')} flush>
              {series.loading ? (
                <Spinner />
              ) : (series.data?.series ?? []).length === 0 ? (
                <EmptyState title={t('metrics.pick.title')} hint={t('metrics.pick.hint')} />
              ) : (
                <MetricCatalog
                  series={series.data?.series ?? []}
                  onPick={(entry) => setParam({ name: entry.name, service: entry.service })}
                />
              )}
            </Panel>
          ) : (
            <>
              <Panel
                title={name}
                actions={
                  chart.data ? (
                    <span className="metric-meta">
                      <Pill>{chart.data.kind || t('metrics.unknown')}</Pill>
                      <Pill title={t('metrics.computed')}>{chart.data.aggregation}</Pill>
                      {unit && <Pill>{unit}</Pill>}
                    </span>
                  ) : null
                }
              >
                <div className="metric-controls">
                  <SelectField
                    layout="stacked"
                    className="metric-field"
                    label={t('metrics.agg')}
                    value={agg}
                    onChange={(value) => setParam({ agg: value })}
                    options={AGGREGATIONS.map((option) => ({
                      value: option,
                      label: t(`metrics.agg.${option}`),
                      // What the aggregation actually does to the samples in a
                      // bucket. It is the one control on this page somebody can
                      // set wrong without the chart looking wrong.
                      hint: t(`metrics.agg.${option}.hint`),
                    }))}
                  />

                  {agg === 'quantile' && (
                    <SelectField
                      layout="stacked"
                      className="metric-field"
                      label={t('metrics.quantile')}
                      value={String(quantile)}
                      onChange={(value) => setParam({ quantile: value })}
                      options={QUANTILES.map((level) => ({
                        value: level,
                        label: `p${level.slice(2)}`,
                        hint: t(`metrics.quantile.${level.slice(2)}.hint`),
                      }))}
                    />
                  )}

                  <SelectField
                    layout="stacked"
                    className="metric-field"
                    label={t('metrics.groupBy')}
                    value={groupBy}
                    onChange={(value) => setParam({ group_by: value })}
                    options={[
                      { value: '', label: t('metrics.groupBy.none'), hint: t('metrics.groupBy.none.hint') },
                      ...groupKeys.map((key) => ({
                        value: key,
                        label: key,
                        hint: t('metrics.groupBy.hint'),
                      })),
                    ]}
                  />
                </div>

                {chart.data?.aggregation === 'rate' && (
                  <p className="metric-note">{t('metrics.note.rate')}</p>
                )}
                {chart.data?.truncated && (
                  <p className="metric-note metric-note-warn">{t('metrics.note.truncated')}</p>
                )}
              </Panel>

              <Panel title={t('metrics.chart')}>
                {chart.error ? (
                  <ErrorState error={chart.error} onRetry={chart.reload} />
                ) : chart.loading ? (
                  <Spinner label={t('metrics.chart.loading')} />
                ) : lines.length === 0 || timestamps.length === 0 ? (
                  <EmptyState
                    title={t('metrics.chart.empty.title')}
                    hint={t('metrics.chart.empty.hint')}
                  />
                ) : (
                  <TimeSeriesChart
                    label={t('metrics.chart.label', { name })}
                    timestamps={timestamps}
                    format={(value) => formatMetricValue(value, unit, name)}
                    height={240}
                    series={lines.map((line, index) => ({
                      id: labelOf(line.labels) || 'series',
                      label: labelOf(line.labels) || name,
                      values: values[index] ?? [],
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
/** Every series the console holds, as a table: what it is called, who sends
 *  it, what kind of number it is and when it last arrived. A row opens its
 *  chart. */
function MetricCatalog({ series, onPick }: { series: MetricSeriesInfo[]; onPick: (entry: MetricSeriesInfo) => void }) {
  const t = useT()
  const columns: Column<MetricSeriesInfo>[] = [
    {
      key: 'name',
      header: t('metrics.catalog.name'),
      compare: (a, b) => a.name.localeCompare(b.name),
      render: (entry) => (
        <span className="metric-catalog-name">
          <span className="mono">{entry.name}</span>
          {entry.description && <span className="cell-sub">{entry.description}</span>}
        </span>
      ),
    },
    { key: 'service', header: t('metrics.catalog.service'), compare: (a, b) => a.service.localeCompare(b.service), render: (entry) => entry.service },
    { key: 'kind', header: t('metrics.catalog.kind'), compare: (a, b) => a.kind.localeCompare(b.kind), render: (entry) => <Pill>{entry.kind}</Pill> },
    { key: 'unit', header: t('metrics.catalog.unit'), render: (entry) => (entry.unit ? <Pill>{entry.unit}</Pill> : <span className="cell-sub">—</span>) },
    {
      key: 'seen',
      header: t('metrics.catalog.seen'),
      align: 'right',
      compare: (a, b) => Date.parse(a.last_seen) - Date.parse(b.last_seen),
      render: (entry) => <span className="cell-sub">{formatRelative(entry.last_seen)}</span>,
    },
  ]
  return (
    <DataTable
      caption={t('metrics.catalog.title')}
      columns={columns}
      rows={series}
      rowKey={(entry) => `${entry.name}|${entry.service}|${entry.environment}|${JSON.stringify(entry.attributes ?? {})}`}
      onRowClick={onPick}
      initialSort={{ key: 'name', direction: 'asc' }}
      pageSize={50}
    />
  )
}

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
export function formatMetricValue(value: number, unit: string, name = ''): string {
  if (!Number.isFinite(value)) return '—'

  // A *.utilization metric is a 0..1 share by the semantic conventions: the
  // instances table said "0,84%" and the chart beside it "0,0084".
  if (name.endsWith('utilization') && (unit === '1' || unit === '')) return formatPercent(value)

  if (unit === 'By' || unit === 'bytes') {
    const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
    let scaled = Math.abs(value)
    let index = 0
    while (scaled >= 1024 && index < units.length - 1) {
      scaled /= 1024
      index += 1
    }
    return `${formatDecimal(value < 0 ? -scaled : scaled, index === 0 ? 0 : 1)} ${units[index]}`
  }

  if (unit === 's') {
    if (Math.abs(value) < 1) return `${formatDecimal(value * 1000, 1)} ms`
    return `${formatDecimal(value, 2)} s`
  }

  const magnitude = Math.abs(value)
  if (magnitude >= 1000) return value.toFixed(0)
  // Trailing zeros dropped here too: a thread count of 15 read "15,00".
  if (magnitude >= 1) {
    const shown = Number(value.toFixed(2))
    return formatDecimal(shown, (String(shown).split('.')[1] ?? '').length)
  }
  if (magnitude === 0) return '0'
  // Number() drops the trailing zeros toPrecision leaves behind: 0.42 is the
  // value the exporter sent, and "0.420" claims a precision it never had.
  const shown = Number(value.toPrecision(3))
  return formatDecimal(shown, Math.min((String(shown).split('.')[1] ?? '').length, 6))
}
