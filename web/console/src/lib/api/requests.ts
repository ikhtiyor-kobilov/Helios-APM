import type { Phrase } from '../../i18n/phrase'
import { apiGet } from './client'
import type { TimeRangeJSON } from './types'
import type { WindowParams } from './services'

/*
 * Requests, one by one: the grades an operator acts on and the requests
 * behind each count. See internal/model/requests.go.
 *
 * Every request is in exactly one grade — normal, slow, very slow, stalled,
 * error — and the HTTP classes and "suspicious" (answered fine, recorded an
 * exception) are a second, overlapping view of the same requests.
 */

export type RequestGrade = 'normal' | 'slow' | 'very_slow' | 'stalled' | 'error'
export type RequestCategory = RequestGrade | '4xx' | '5xx' | 'suspicious'

export interface RequestBreakdown {
  calls: number
  normal: number
  slow: number
  very_slow: number
  stalled: number
  errors: number
  http_4xx: number
  http_5xx: number
  suspicious: number
  duration_sum_ns: number
  p50_ns: number
  p95_ns: number
  p99_ns: number
}

export interface RequestBucket extends RequestBreakdown {
  ts: string
}

export interface RequestProblem {
  category: '5xx' | 'error' | '4xx' | 'suspicious'
  service: string
  operation: string
  http_status: number
  message: string
  /** The message's network code in words. */
  plain?: Phrase
  count: number
  last_seen: string
  sample_trace_id: string
}

export interface RequestSummary {
  range: TimeRangeJSON
  step?: string
  totals: RequestBreakdown
  previous?: RequestBreakdown
  series: RequestBucket[]
  /** The comparison window's series, bucket for bucket. */
  previous_series?: RequestBucket[]
  /** The comparison window, when there is one. */
  compare?: TimeRangeJSON
  problems: RequestProblem[]
}

export interface RequestSample {
  trace_id: string
  ts: string
  service: string
  operation: string
  duration_ns: number
  http_method?: string
  http_status?: number
  status: string
  message?: string
  category: RequestGrade
  slow_ns?: number
  /** The request's value for each data collector it set. */
  collected?: Record<string, string>
}

/** What a set of requests is: some services' (each tier's own), or the
 *  requests that entered the system through them. */
export interface RequestScope {
  services?: string[]
  operation?: string
  entry?: boolean
}

export interface RequestQuery extends WindowParams {
  services?: string
  operation?: string
  entry?: string
  step?: string
  /** Seconds back to the comparison window; 0 is none, absent the window before. */
  compare?: number
  category?: RequestCategory
  limit?: number
  /** `key=value`: only requests whose span carries that attribute value. */
  attr?: string
}

export function requestParams(scope: RequestScope): Pick<RequestQuery, 'services' | 'operation' | 'entry'> {
  return {
    ...(scope.services?.length ? { services: scope.services.join(',') } : {}),
    ...(scope.operation ? { operation: scope.operation } : {}),
    ...(scope.entry ? { entry: '1' } : {}),
  }
}

export function getRequestSummary(query: RequestQuery, signal?: AbortSignal): Promise<RequestSummary> {
  return apiGet<RequestSummary>('/requests/summary', { params: { ...query }, ...(signal ? { signal } : {}) })
}

export function getRequests(
  query: RequestQuery,
  signal?: AbortSignal,
): Promise<{ range: TimeRangeJSON; requests: RequestSample[] }> {
  return apiGet('/requests', { params: { ...query }, ...(signal ? { signal } : {}) })
}

/** The count of one category in a breakdown. */
export function countOf(b: RequestBreakdown, category: RequestCategory): number {
  switch (category) {
    case 'error':
      return b.errors
    case '4xx':
      return b.http_4xx
    case '5xx':
      return b.http_5xx
    default:
      return b[category]
  }
}
