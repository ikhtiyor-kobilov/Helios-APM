import {
  getRequestSummary,
  getHeatmap,
  getIncidents,
  getLogPatterns,
  getRED,
  queryMetric,
} from '../lib/api'
import type { DashboardPanel, Heatmap as HeatmapData, PanelKind } from '../lib/api'
import { fillBuckets, metricChart } from '../charts/buckets'
import type { Series } from '../charts/scale'
import { fillRequestBuckets } from '../insight/grades'
import { formatCount, formatDurationNs, formatPercent, formatRate, formatPerMinute, perMinuteUnit } from '../lib/format'

/*
 * What a panel asks, and how its answer is shaped for a chart.
 *
 * This is the whole of the dashboard's data layer, and it is deliberately a
 * lookup rather than a query builder: every kind maps to one endpoint the
 * console already calls from a pillar page, with the same parameters that page
 * would send. A panel cannot ask anything a person could not have asked by
 * navigating there, which is what keeps "no query language" true at runtime
 * and not only in the schema.
 */

export interface WindowArgs {
  from: string
  to: string
  env?: string
}

/** A line on a panel's chart, already reduced to numbers. */
export interface PanelSeries {
  id: string
  label: string
  /** A null is a bucket the source did not report: drawn as a gap. */
  values: Series
}

/** A row on a table panel. */
export interface PanelRow {
  key: string
  label: string
  value: string
  /** The secondary number a row carries — an error count, a share. */
  detail?: string
}

/** One panel's answer, in the shape the renderer draws. A panel is a chart, a
 *  table or a single number, so the result carries whichever of those the kind
 *  produced rather than a union the renderer has to narrow twice. */
export interface PanelData {
  timestamps: string[]
  series: PanelSeries[]
  rows: PanelRow[]
  /** The headline number, for a `stat` panel. */
  stat?: { value: string; label: string }
  /** The distribution, for a heatmap panel. It is the endpoint's own shape
   *  because the panel hands it straight to the same Heatmap component the
   *  analysis page uses — there is no second charting path. */
  heatmap?: HeatmapData
  /** Formats a series value for the axis and the tooltip. */
  format: (value: number) => string
  /** Each series' colour, when the series mean something fixed (a grade);
   *  otherwise the panel's palette is used in order. */
  colors?: string[]
  /** Bars stack: every bucket's requests, split by grade. */
  stacked?: boolean
  /** Set when the panel has an answer but it is empty — the difference
   *  between "nothing matched" and "not loaded yet". */
  empty: boolean
}

const emptyData: Omit<PanelData, 'format'> = { timestamps: [], series: [], rows: [], empty: true }

/** Which RED field a panel draws. The endpoint returns all three in one
 *  answer, so this is a choice about the panel and not about the request. */
const RED_MEASURES = ['latency', 'calls', 'errors'] as const

export type RedMeasure = (typeof RED_MEASURES)[number]

export function redMeasure(params: Record<string, string>): RedMeasure {
  const measure = params.measure as RedMeasure
  return RED_MEASURES.includes(measure) ? measure : 'latency'
}

/** Bucket width for a window, as the API's `step`.
 *
 *  The pillar pages take this from the shell's preset; a panel resolves it from
 *  the window it was handed, because a dashboard can be opened at a range no
 *  preset covers and asking a week at 30s is twenty thousand buckets nobody
 *  meant to request. Aiming at ~200 buckets reproduces the presets' own steps
 *  for every range they define. */
export function stepFor(from: string, to: string): string {
  const seconds = Math.max(60, (Date.parse(to) - Date.parse(from)) / 1000)
  const target = seconds / 200
  const choices: [number, string][] = [
    [10, '10s'],
    [30, '30s'],
    [60, '1m'],
    [300, '5m'],
    [900, '15m'],
    [3600, '1h'],
    [21600, '6h'],
  ]
  for (const [width, label] of choices) {
    if (target <= width) return label
  }
  return '1d'
}

/** Seconds in one of stepFor's labels: 10s, 1m, 6h, 1d. */
function durationSeconds(label: string): number {
  const match = /^(\d+)([smhd])$/.exec(label)
  if (!match) return 60
  const unit = { s: 1, m: 60, h: 3600, d: 86400 }[match[2] as 's' | 'm' | 'h' | 'd']
  return Number(match[1]) * unit
}

function numberOr(value: string | undefined, fallback: number): number {
  const parsed = Number(value)
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback
}

/** Fetches one panel. The kind decides the endpoint; nothing here is
 *  assembled from a string the user typed. */
export async function loadPanel(
  panel: DashboardPanel,
  window: WindowArgs,
  signal?: AbortSignal,
): Promise<PanelData> {
  switch (panel.kind) {
    case 'red':
      return loadRED(panel, window, signal)
    case 'log_patterns':
      return loadLogPatterns(panel, window, signal)
    case 'metric':
      return loadMetric(panel, window, signal)
    case 'heatmap':
      return loadHeatmap(panel, window, signal)
    case 'incident_counts':
      return loadIncidentCounts(panel, signal)
    case 'requests':
      return loadRequests(panel, window, signal)
    default:
      // An unknown kind is a dashboard stored by a newer build. Saying so is
      // better than a blank rectangle that reads as a broken query.
      return { ...emptyData, format: formatCount }
  }
}

async function loadRED(
  panel: DashboardPanel,
  window: WindowArgs,
  signal?: AbortSignal,
): Promise<PanelData> {
  const service = panel.params.service ?? ''
  if (!service) return { ...emptyData, format: formatDurationNs }

  const red = await getRED(
    {
      ...window,
      service,
      ...(panel.params.operation ? { operation: panel.params.operation } : {}),
      ...(panel.params.kind ? { kind: panel.params.kind } : {}),
      step: stepFor(window.from, window.to),
    },
    signal,
  )

  const reported = red.points ?? []
  // The whole window: the store sends only buckets that had spans, and the
  // chart places points by index, so a quiet hour would otherwise vanish.
  const points = fillBuckets({ ...red, points: reported })
  const measure = redMeasure(panel.params)
  const valueOf = (point: (typeof reported)[number]) => {
    if (measure === 'calls') return point.calls_per_sec
    if (measure === 'errors') return point.error_rate
    return point.latency.p95_ns
  }
  // As REDCharts: a bucket with no calls has no error rate and no latency, so
  // it is a gap rather than a measured zero. Its rate is a true zero.
  const values = points.map((point) => (measure === 'calls' || point.calls > 0 ? valueOf(point) : null))
  const format =
    measure === 'calls' ? formatRate : measure === 'errors' ? formatPercent : formatDurationNs
  // The headline is the last bucket that reported rather than an average: a
  // dashboard is read as "what is it doing now", and the still-empty current
  // bucket is not an answer to that.
  const latest = reported.at(-1)

  return {
    timestamps: points.map((point) => point.timestamp),
    series: [{ id: measure, label: `${service} ${measure}`, values }],
    rows: [],
    stat: latest ? { value: format(valueOf(latest)), label: measure } : undefined,
    format,
    empty: reported.length === 0,
  }
}

async function loadLogPatterns(
  panel: DashboardPanel,
  window: WindowArgs,
  signal?: AbortSignal,
): Promise<PanelData> {
  const response = await getLogPatterns(
    {
      ...window,
      ...(panel.params.service ? { service: panel.params.service } : {}),
      limit: numberOr(panel.params.limit, 10),
    },
    signal,
  )
  const patterns = response.patterns ?? []

  return {
    timestamps: [],
    // A bar panel draws the same rows; the count is the bar's length, so one
    // shape serves both chart types.
    series: [{ id: 'count', label: 'count', values: patterns.map((pattern) => pattern.count) }],
    rows: patterns.map((pattern) => ({
      key: pattern.hash,
      label: pattern.template,
      value: formatCount(pattern.count),
      detail: pattern.errors > 0 ? formatCount(pattern.errors) : undefined,
    })),
    format: formatCount,
    empty: patterns.length === 0,
  }
}

async function loadMetric(
  panel: DashboardPanel,
  window: WindowArgs,
  signal?: AbortSignal,
): Promise<PanelData> {
  const name = panel.params.name ?? ''
  if (!name) return { ...emptyData, format: formatCount }

  const result = await queryMetric(
    {
      ...window,
      name,
      ...(panel.params.service ? { service: panel.params.service } : {}),
      ...(panel.params.agg ? { agg: panel.params.agg } : {}),
      ...(panel.params.group_by ? { group_by: panel.params.group_by } : {}),
      ...(panel.params.quantile ? { quantile: Number(panel.params.quantile) } : {}),
    },
    signal,
  )

  const lines = result.lines ?? []
  // Each line on the window's grid by its own times: one that started late is
  // not shifted under the first line's buckets.
  const { timestamps, values } = metricChart(result)
  const series = lines.map((line, index) => ({
    id: labelOf(line.labels) || `series-${index}`,
    label: labelOf(line.labels) || result.name,
    values: values[index] ?? [],
  }))
  const last = lines[0]?.points?.at(-1)?.value

  return {
    timestamps,
    series,
    rows: [],
    stat: last === undefined ? undefined : { value: formatCount(last), label: result.unit || result.name },
    format: formatCount,
    empty: series.length === 0,
  }
}

async function loadHeatmap(
  panel: DashboardPanel,
  window: WindowArgs,
  signal?: AbortSignal,
): Promise<PanelData> {
  const service = panel.params.service ?? ''
  if (!service) return { ...emptyData, format: formatDurationNs }

  const heatmap = await getHeatmap(
    {
      ...window,
      service,
      ...(panel.params.operation ? { operation: panel.params.operation } : {}),
      // A panel is a thumbnail: the exemplars are what makes a cell clickable
      // on the analysis page, and nothing here opens a trace.
      exemplars: 0,
    },
    signal,
  )
  const cells = heatmap.cells ?? []

  return {
    timestamps: [],
    series: [],
    rows: [],
    heatmap,
    stat: { value: formatCount(heatmap.total), label: service },
    format: formatDurationNs,
    empty: cells.length === 0,
  }
}

async function loadIncidentCounts(panel: DashboardPanel, signal?: AbortSignal): Promise<PanelData> {
  const response = await getIncidents(
    {
      ...(panel.params.status ? { status: panel.params.status } : { status: 'unresolved' }),
      ...(panel.params.service ? { service: panel.params.service } : {}),
      limit: 100,
    },
    signal,
  )
  const incidents = response.incidents ?? []

  const bySeverity = new Map<string, number>()
  for (const incident of incidents) {
    bySeverity.set(incident.severity, (bySeverity.get(incident.severity) ?? 0) + 1)
  }

  return {
    timestamps: [],
    series: [],
    rows: [...bySeverity.entries()].map(([severity, count]) => ({
      key: severity,
      label: severity,
      value: formatCount(count),
    })),
    stat: { value: formatCount(incidents.length), label: panel.params.status || 'unresolved' },
    format: formatCount,
    // A count of zero is an answer, not an absence: "no open incidents" is the
    // thing the panel exists to say.
    empty: false,
  }
}

function labelOf(labels: Record<string, string> | null): string {
  if (!labels) return ''
  return Object.entries(labels)
    .map(([key, value]) => `${key}=${value}`)
    .join(' ')
}

/** The chart types a kind can be drawn as, for a console that has not loaded
 *  the API's catalogue yet. The API is the authority; this is only what the
 *  editor falls back to while its request is in flight. */
export const FALLBACK_CHARTS: Record<PanelKind, string[]> = {
  red: ['line', 'area', 'stat'],
  log_patterns: ['table', 'bar'],
  metric: ['line', 'area', 'stat'],
  heatmap: ['heatmap'],
  incident_counts: ['stat', 'table'],
  requests: ['bar', 'line', 'area', 'stat', 'table'],
}

/* Parameters with a closed set of values, which the editor offers as a pick
   rather than a text box: a typo in `measure` was a panel that silently drew
   the default. Values only — the labels are `dashboard.choice.<key>.<value>`. */
export const PARAM_CHOICES: Record<string, readonly string[]> = {
  measure: ['grades', 'load', 'response', 'errors', 'latency', 'calls'],
  entry: ['1'],
  kind: ['server', 'client', 'consumer', 'producer', 'internal'],
  agg: ['avg', 'sum', 'min', 'max', 'quantile'],
}

/** Which of PARAM_CHOICES' measures a kind accepts. */
export function measuresFor(kind: PanelKind): readonly string[] {
  return kind === 'requests' ? ['grades', 'load', 'response', 'errors'] : ['latency', 'calls', 'errors']
}

const GRADE_COLORS: Record<string, string> = {
  normal: 'var(--grade-normal)',
  slow: 'var(--grade-slow)',
  very_slow: 'var(--grade-very-slow)',
  stalled: 'var(--grade-stalled)',
  errors: 'var(--grade-error)',
}

/** Requests graded one by one (see insight/): the stacked grades, or one of
 *  load, response time and errors, for some services or the whole system. */
async function loadRequests(panel: DashboardPanel, window: WindowArgs, signal?: AbortSignal): Promise<PanelData> {
  const step = stepFor(window.from, window.to)
  const summary = await getRequestSummary(
    {
      ...window,
      ...(panel.params.services ? { services: panel.params.services } : {}),
      ...(panel.params.operation ? { operation: panel.params.operation } : {}),
      ...(panel.params.entry === '1' || !panel.params.services ? { entry: '1' } : {}),
      step,
    },
    signal,
  )
  const totals = summary.totals
  const seconds = Math.max(1, (Date.parse(window.to) - Date.parse(window.from)) / 1000)
  // The step this request asked for. Not the distance between the first two
  // buckets: the store leaves quiet buckets out, so two buckets five minutes
  // apart would turn a 30s step into 300s and the rate into a tenth of itself.
  const stepSeconds = durationSeconds(step)
  const points = fillRequestBuckets(summary.series ?? [], window.from, window.to, stepSeconds)
  const perMin = (n: number) => (n / stepSeconds) * 60
  const measure = panel.params.measure || 'grades'
  const timestamps = points.map((p) => p.ts)
  const rows: PanelRow[] = (['normal', 'slow', 'very_slow', 'stalled', 'errors', 'http_5xx', 'http_4xx', 'suspicious'] as const).map((key) => ({
    key,
    label: key.replace('_', ' '),
    value: formatCount(totals[key]),
    detail: totals.calls > 0 ? formatPercent(totals[key] / totals.calls) : undefined,
  }))
  const base = { timestamps, rows, empty: totals.calls === 0 }

  if (measure === 'load') {
    const format = (v: number) => `${formatPerMinute(v)}${perMinuteUnit()}`
    return { ...base, series: [{ id: 'load', label: 'requests/min', values: points.map((p) => perMin(p.calls)) }], stat: { value: format((totals.calls / seconds) * 60), label: 'requests/min' }, format }
  }
  if (measure === 'response') {
    return {
      ...base,
      series: [
        { id: 'mean', label: 'average', values: points.map((p) => (p.calls > 0 ? p.duration_sum_ns / p.calls : 0)) },
        { id: 'p95', label: 'p95', values: points.map((p) => p.p95_ns) },
      ],
      stat: { value: formatDurationNs(totals.calls > 0 ? totals.duration_sum_ns / totals.calls : 0), label: 'average' },
      format: formatDurationNs,
    }
  }
  if (measure === 'errors') {
    return {
      ...base,
      series: [
        { id: 'errors', label: 'failed/min', values: points.map((p) => perMin(p.errors)) },
        { id: '4xx', label: '4xx/min', values: points.map((p) => perMin(p.http_4xx)) },
      ],
      colors: ['var(--grade-error)', 'var(--grade-4xx)'],
      stat: { value: formatPercent(totals.calls > 0 ? totals.errors / totals.calls : 0), label: 'failed' },
      format: (v: number) => `${formatPerMinute(v)}${perMinuteUnit()}`,
    }
  }
  const grades = ['normal', 'slow', 'very_slow', 'stalled', 'errors'] as const
  return {
    ...base,
    series: grades.map((grade) => ({ id: grade, label: grade.replace('_', ' '), values: points.map((p) => p[grade]) })),
    colors: grades.map((grade) => GRADE_COLORS[grade]!),
    stacked: true,
    stat: { value: formatCount(totals.slow + totals.very_slow + totals.stalled + totals.errors), label: 'slow or failed' },
    format: formatCount,
  }
}
