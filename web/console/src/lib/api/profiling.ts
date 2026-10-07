import { apiGet, apiPost } from './client'
import type { WindowParams } from './services'
import type { TimeRangeJSON } from './types'

/* --- profiling ------------------------------------------------------------- */

export interface ProfileTypeSummary {
  service: string
  environment: string
  profile_type: string
  sample_type: string
  unit: string
  samples: number
  last_seen: string
}

export interface FlameRow {
  stack: string[]
  value: number
}

export interface Flamegraph {
  service: string
  profile_type: string
  sample_type: string
  unit: string
  /** The sum over every matching row, including the stacks the row limit cut.
   *  Percentages are computed against this and never against `rows`, which
   *  would inflate every frame in the picture. */
  total: number
  shown: number
  truncated: boolean
  rows: FlameRow[] | null
}

export interface ProfileQuery extends WindowParams {
  service?: string
  env?: string
  type?: string
  sample_type?: string
  limit?: number
}

export function getProfileTypes(
  query: ProfileQuery,
  signal?: AbortSignal,
): Promise<{ range: TimeRangeJSON; types: ProfileTypeSummary[] | null }> {
  return apiGet<{ range: TimeRangeJSON; types: ProfileTypeSummary[] | null }>('/profiles/types', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export function getFlamegraph(query: ProfileQuery, signal?: AbortSignal): Promise<Flamegraph> {
  return apiGet<Flamegraph>('/profiles/flamegraph', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

/* --- the latency heatmap and attribute diffing ----------------------------- */

export interface Exemplar {
  trace_id: string
  duration_ns: number
  error: boolean
}

export interface HeatmapCell {
  ts: string
  bucket: number
  low_ns: number
  high_ns: number
  count: number
  errors: number
  exemplars: Exemplar[] | null
}

export interface Heatmap {
  step_seconds: number
  cells: HeatmapCell[] | null
  /** The busiest cell. The colour scale is built from it server-side so the
   *  legend and the grid cannot disagree. */
  max_count: number
  total: number
}

export interface HeatmapQuery extends WindowParams {
  service?: string
  operation?: string
  env?: string
  status?: 'error' | 'ok'
  step?: number
  exemplars?: number
}

export function getHeatmap(query: HeatmapQuery, signal?: AbortSignal): Promise<Heatmap> {
  return apiGet<Heatmap>('/analysis/heatmap', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export interface AttributeDiff {
  key: string
  value: string
  selection_count: number
  selection_share: number
  baseline_count: number
  baseline_share: number
  lift: number
  score: number
  summary: string
}

export interface AttributeDiffResult {
  selection_total: number
  baseline_total: number
  attributes: AttributeDiff[] | null
}

export interface PopulationInput {
  from?: string
  to?: string
  min_duration_ns?: number
  max_duration_ns?: number
  only_errors?: boolean
}

export interface AttributeDiffInput {
  service?: string
  operation?: string
  env?: string
  from?: string
  to?: string
  selection: PopulationInput
  baseline: PopulationInput
  top_values?: number
  limit?: number
}

/** Compares two populations of spans. It is a POST because the request carries
 *  two windows and two duration bands, which no query string stays readable
 *  through. */
export function diffAttributes(
  input: AttributeDiffInput,
  signal?: AbortSignal,
): Promise<AttributeDiffResult> {
  return apiPost<AttributeDiffResult>('/analysis/attributes', input, {
    ...(signal ? { signal } : {}),
  })
}
