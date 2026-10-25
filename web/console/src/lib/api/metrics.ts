import { apiGet } from './client'
import type { WindowParams } from './services'
import type { TimeRangeJSON } from './types'

/* --- metrics -------------------------------------------------------------- */

export interface MetricSeriesInfo {
  name: string
  service: string
  environment: string
  unit: string
  kind: string
  description: string
  attributes: Record<string, string> | null
  last_seen: string
}

export interface MetricSample {
  timestamp: string
  value: number
}

export interface MetricLine {
  labels: Record<string, string> | null
  points: MetricSample[] | null
}

export interface MetricResult {
  name: string
  unit: string
  kind: string
  aggregation: string
  range: TimeRangeJSON
  step_seconds: number
  lines: MetricLine[] | null
  /** The chart is showing some of the series, not all of them. The console has
   *  to say so: a silently cut chart reads as "this is all there is". */
  truncated: boolean
}

export interface MetricQueryParams extends WindowParams {
  name: string
  service?: string
  /** One process (service.instance.id): a node's own chart, not its tier's. */
  instance?: string
  agg?: string
  quantile?: number
  group_by?: string
  step?: number
  max_series?: number
}

export function getMetricNames(
  query: { q?: string; service?: string; app?: string; limit?: number },
  signal?: AbortSignal,
): Promise<{ names: string[] | null }> {
  return apiGet<{ names: string[] | null }>('/metrics/names', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export function getMetricSeries(
  query: { name?: string; q?: string; service?: string; app?: string; limit?: number },
  signal?: AbortSignal,
): Promise<{ series: MetricSeriesInfo[] | null }> {
  return apiGet<{ series: MetricSeriesInfo[] | null }>('/metrics/series', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export function queryMetric(
  query: MetricQueryParams,
  signal?: AbortSignal,
): Promise<MetricResult> {
  return apiGet<MetricResult>('/metrics/query', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}
