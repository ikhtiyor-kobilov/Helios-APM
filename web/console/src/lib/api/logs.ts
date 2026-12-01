import { apiGet, apiPost } from './client'
import type { WindowParams } from './services'
import type { ChangeEvent, TimeRangeJSON } from './types'
import type { Phrase } from '../../i18n/phrase'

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
  first_seen: string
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
  /** A typed search: `service:a level:error @key:value "phrase" -word`. */
  query?: string
  trace_id?: string
  span_id?: string
  pattern?: string
  /** `key=value`: only lines carrying that attribute value; repeated for several. */
  attr?: string | string[]
  before?: string
  limit?: number
}

/** Why a request has no log line, per service: it sent none in the window,
 *  sent them without trace ids, or sent them with trace ids and wrote none in
 *  this request. */
export type LogCoverage = 'none' | 'untraced' | 'no_error'

export function getLogCoverage(
  params: { from: string; to: string; service: readonly string[] },
  signal?: AbortSignal,
): Promise<{ coverage: Record<string, LogCoverage> }> {
  return apiGet<{ coverage: Record<string, LogCoverage> }>('/logs/coverage', { params, ...(signal ? { signal } : {}) })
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
  query: WindowParams & { service?: string; limit?: number; /** only shapes not seen in the day before */ new?: 'true' },
  signal?: AbortSignal,
): Promise<LogPatternsResponse> {
  return apiGet<LogPatternsResponse>('/logs/patterns', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

/* --- root cause of one line ------------------------------------------------ */

export interface StackFrame {
  function?: string
  file?: string
  line?: number
  /** False for a frame inside a runtime, a framework or a dependency. */
  app: boolean
}

export interface OriginSpan {
  span_id: string
  service: string
  operation: string
  kind: string
  start: string
  duration_ns: number
  status_message?: string
  http_status_code?: number
  db_system?: string
  db_statement?: string
  peer_service?: string
  exception?: string
  attributes?: Record<string, string> | null
}

export interface CodePointer extends StackFrame {
  source: 'log' | 'span' | 'code_attrs'
}

export type RootCauseKind = 'span' | 'frame' | 'change' | 'neighbour' | 'unknown'

export interface LogRootCause {
  verdict: {
    kind: RootCauseKind
    service: string
    operation?: string
    message?: string
    confidence: 'low' | 'medium' | 'high'
    /** A network code in words: the origin span's, else the picked line's. */
    plain?: Phrase
  }
  origin?: OriginSpan
  chain?: OriginSpan[] | null
  trace_errors?: LogLine[] | null
  frames?: StackFrame[] | null
  code?: CodePointer
  pattern?: {
    range?: TimeRangeJSON
    first_seen?: string
    is_new: boolean
    total: number
    step_seconds: number
    points: LogVolumePoint[] | null
  }
  changes?: ChangeEvent[] | null
  neighbours?: { service: string; count: number; first: string; sample: string; before: boolean }[] | null
  missing?: Record<string, string> | null
}

/** Everything the stores know about where one line's failure started. A POST
 *  because it carries the line, stack trace and all. */
export function getLogRootCause(line: LogLine, signal?: AbortSignal): Promise<LogRootCause> {
  return apiPost<LogRootCause>(
    '/logs/root-cause',
    {
      timestamp: line.timestamp,
      service: line.service,
      environment: line.environment,
      trace_id: line.trace_id,
      span_id: line.span_id,
      pattern_hash: line.pattern_hash,
      body: line.body,
      attributes: line.attributes ?? {},
    },
    signal ? { signal } : {},
  )
}
