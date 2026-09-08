import {
  getBurndown,
  getHeatmap,
  getIncidents,
  getLogPatterns,
  getRED,
  queryMetric,
} from '../lib/api'
import type { DashboardPanel, Heatmap as HeatmapData, PanelKind } from '../lib/api'
import { formatCount, formatDurationNs, formatPercent, formatRate } from '../lib/format'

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
  values: number[]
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
    case 'slo_burndown':
      return loadBurndown(panel, signal)
    case 'log_patterns':
      return loadLogPatterns(panel, window, signal)
    case 'metric':
      return loadMetric(panel, window, signal)
    case 'heatmap':
      return loadHeatmap(panel, window, signal)
    case 'incident_counts':
      return loadIncidentCounts(panel, signal)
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

  const points = red.points ?? []
  const measure = redMeasure(panel.params)
  const values = points.map((point) => {
    if (measure === 'calls') return point.calls_per_sec
    if (measure === 'errors') return point.error_rate
    return point.latency.p95_ns
  })
  const format =
    measure === 'calls' ? formatRate : measure === 'errors' ? formatPercent : formatDurationNs

  return {
    timestamps: points.map((point) => point.timestamp),
    series: [{ id: measure, label: `${service} ${measure}`, values }],
    rows: [],
    // The headline is the last bucket rather than an average: a dashboard is
    // read as "what is it doing now".
    stat: values.length ? { value: format(values[values.length - 1]), label: measure } : undefined,
    format,
    empty: points.length === 0,
  }
}

async function loadBurndown(panel: DashboardPanel, signal?: AbortSignal): Promise<PanelData> {
  const id = Number(panel.params.slo_id)
  if (!Number.isFinite(id) || id <= 0) return { ...emptyData, format: formatPercent }

  const burndown = await getBurndown(id, signal)
  const points = burndown.points ?? []
  const values = points.map((point) => point.remaining_fraction)

  return {
    timestamps: points.map((point) => point.timestamp),
    series: [{ id: 'remaining', label: burndown.slo.name, values }],
    rows: [],
    stat: values.length
      ? { value: formatPercent(values[values.length - 1]), label: burndown.slo.name }
      : undefined,
    format: formatPercent,
    empty: points.length === 0,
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
  const timestamps = (lines[0]?.points ?? []).map((point) => point.timestamp)
  const series = lines.map((line, index) => ({
    id: labelOf(line.labels) || `series-${index}`,
    label: labelOf(line.labels) || result.name,
    values: (line.points ?? []).map((point) => point.value),
  }))
  const last = series[0]?.values.at(-1)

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
  slo_burndown: ['line', 'stat'],
  log_patterns: ['table', 'bar'],
  metric: ['line', 'area', 'stat'],
  heatmap: ['heatmap'],
  incident_counts: ['stat', 'table'],
}
