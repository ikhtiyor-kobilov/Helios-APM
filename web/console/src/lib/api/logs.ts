import { apiGet } from './client'
import type { WindowParams } from './services'
import type { TimeRangeJSON } from './types'

/* --- logs ----------------------------------------------------------------- */

/** The six OTLP severity bands. The API filters on "this band and above", so
 *  the order here is the order of the dropdown. */
export const LOG_LEVELS = ['trace', 'debug', 'info', 'warn', 'error', 'fatal'] as const

export type LogLevel = (typeof LOG_LEVELS)[number]

export interface LogLine {
  timestamp: string
  observed: string
  trace_id: string
  span_id: string
  severity: number
  level: string
  severity_text: string
  service: string
  environment: string
  scope: string
  body: string
  /** A 64-bit hash, sent as a decimal string: a JavaScript number would lose
   *  its low bits and make two patterns look like one. */
  pattern_hash: string
  attributes: Record<string, string> | null
}

export interface LogsResponse {
  range: TimeRangeJSON
  lines: LogLine[] | null
}

export interface LogVolumePoint {
  timestamp: string
  total: number
  errors: number
  warnings: number
}

export interface LogVolume {
  range: TimeRangeJSON
  step_seconds: number
  points: LogVolumePoint[] | null
}

export interface LogPattern {
  hash: string
  template: string
  sample: string
  service: string
  environment: string
  count: number
  errors: number
  level: string
  last_seen: string
}

export interface LogPatternsResponse {
  range: TimeRangeJSON
  patterns: LogPattern[] | null
}

export interface LogQuery extends WindowParams {
  service?: string
  level?: string
  q?: string
  trace_id?: string
  span_id?: string
  pattern?: string
  before?: string
  limit?: number
}

export function getLogs(query: LogQuery, signal?: AbortSignal): Promise<LogsResponse> {
  return apiGet<LogsResponse>('/logs', { params: { ...query }, ...(signal ? { signal } : {}) })
}

export function getLogVolume(
  query: LogQuery & { step?: number },
  signal?: AbortSignal,
): Promise<LogVolume> {
  return apiGet<LogVolume>('/logs/volume', { params: { ...query }, ...(signal ? { signal } : {}) })
}

export function getLogPatterns(
  query: WindowParams & { service?: string; limit?: number },
  signal?: AbortSignal,
): Promise<LogPatternsResponse> {
  return apiGet<LogPatternsResponse>('/logs/patterns', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}
