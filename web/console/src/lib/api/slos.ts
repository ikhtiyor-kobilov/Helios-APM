import type { RuleOrigin } from './alerting'
import { apiDelete, apiGet, apiPost } from './client'
import type { Quantiles, RED, TimeRangeJSON } from './types'

/* --- SLOs and error budgets ------------------------------------------------ */

export type SLOKind = 'availability' | 'latency'

/** What the promise is about. A service objective measures one service's own
 *  spans; a transaction objective measures one entry point end to end, across
 *  every service it crosses — which is the only one of the two that can be a
 *  promise about what a customer experienced. */
export type SLOSubject = 'service' | 'transaction'

/** The thresholds a latency objective may use. The counts behind them are
 *  pre-aggregated per minute, so a value off this ladder cannot be answered —
 *  which is why this is a dropdown and not a number field. */
export const LATENCY_LADDER_MS = [
  5, 10, 25, 50, 75, 100, 150, 200, 250, 300, 400, 500, 750, 1000, 1500, 2000, 3000, 5000, 10000,
]

export interface SLOBudget {
  total: number
  good: number
  bad: number
  sli: number
  allowed: number
  remaining: number
  /** 1 is untouched, 0 spent, negative overspent. It is not clamped: how far
   *  past the budget is matters. */
  remaining_fraction: number
  /** The average over the objective's own window — exactly 1 minus the
   *  remaining fraction — as opposed to the last hour. */
  window_burn_rate: number
  current_burn_rate: number
  exhausted_in?: string
  exhausted_at?: string
  summary: string
}

export interface SLO {
  id: number
  name: string
  service: string
  environment: string
  /** On a transaction objective this is the transaction's name and is
   *  required; on a service objective it narrows to one span name, and empty
   *  means the whole service. */
  operation?: string
  subject?: SLOSubject
  kind: SLOKind
  latency_threshold_ms?: number
  /** A fraction, not a percentage: 0.999. */
  objective: number
  window_days: number
  enabled: boolean
  /** See AlertRule.origin. */
  origin?: RuleOrigin
  budget?: SLOBudget
}

/** One place a transaction's time goes, measured exclusively: a span's own
 *  duration minus what its children took. Inclusive time would rank the entry
 *  point first every time, which is true and useless — a checkout's root span
 *  is by definition as slow as the checkout. */
export interface TransactionHotspot {
  service: string
  operation: string
  /** The span kind. A `client` row is time spent waiting on something else; a
   *  `server` or `internal` row is time spent here. */
  kind: string
  /** What a client span was talking to, where the telemetry said so. */
  backend?: string
  calls: number
  /** Calls per transaction. Forty database calls per checkout is a bug
   *  whatever the total is, and no total says so. */
  per_transaction: number
  errors: number
  self_ns: number
  avg_ns: number
  /** Of the time the breakdown accounts for, not of the wall clock: a
   *  transaction that waits on two services at once takes less time than the
   *  sum of its parts. */
  share: number
}

/** A trace kept as evidence, and why it was kept. */
export interface TransactionSnapshot {
  trace_id: string
  start: string
  duration_ns: number
  span_count: number
  error_count: number
  services?: string[]
  reason: 'failed' | 'slowest'
}

export interface TransactionDetail {
  service: string
  name: string
  range: { from: string; to: string }
  /** How many traces the breakdown was computed over. Reported because a
   *  breakdown over two hundred traces is a different claim from one over
   *  two. */
  sampled: number
  hotspots: TransactionHotspot[]
  snapshots: TransactionSnapshot[]
}

export function getTransactionDetail(
  params: { service: string; name: string } & Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<TransactionDetail> {
  return apiGet<TransactionDetail>('/transactions/detail', { params, ...(signal ? { signal } : {}) })
}

/** Something the estate calls but does not run: a database, a cache, a broker,
 *  a third-party API. It is measured entirely from the calls made to it,
 *  because it reports no telemetry of its own — which is exactly why "the
 *  database is slow" is the most expensive sentence in operations. */
export interface Backend {
  name: string
  technology?: string
  connection_type?: string
  calls: number
  errors: number
  error_rate: number
  calls_per_sec: number
  latency: Quantiles
  callers?: string[]
  /** The time the estate spent waiting on it. The only number that ranks
   *  backends against each other: a 2ms cache read taken a million times costs
   *  more than a 4s report taken twice. */
  total_ns: number
  previous?: RED
}

export interface BackendCaller {
  service: string
  calls: number
  errors: number
  error_rate: number
  calls_per_sec: number
  latency: Quantiles
  total_ns: number
}

/** One shape of call made to a backend: a SQL statement with its literals
 *  replaced, or the operation where there is no statement. */
export interface BackendStatement {
  statement: string
  operation?: string
  database?: string
  calls: number
  errors: number
  total_ns: number
  avg_ns: number
  p95_ns: number
  max_ns: number
}

export interface BackendDetail extends Backend {
  range: { from: string; to: string }
  caller_detail?: BackendCaller[]
  statements?: BackendStatement[]
  /** The oldest span the statements were computed from, which is not where the
   *  window starts: statements come from spans, and spans are kept for days
   *  where the rollups above them keep weeks. */
  statements_from?: string
}

export interface BackendsResponse {
  range: { from: string; to: string }
  backends: Backend[]
}

export function getBackends(
  params: Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<BackendsResponse> {
  return apiGet<BackendsResponse>('/backends', { params, ...(signal ? { signal } : {}) })
}

export function getBackend(
  name: string,
  params: Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<BackendDetail> {
  return apiGet<BackendDetail>(`/backends/${encodeURIComponent(name)}`, {
    params,
    ...(signal ? { signal } : {}),
  })
}

/** One kind of failure, with every occurrence collapsed into it. The identity
 *  is the exception type and the shape of its message: `order 8412 not found`
 *  and `order 8413 not found` are one failure that happened twice. */
export interface ErrorClass {
  service: string
  operation: string
  /** Empty for a span that failed without an exception event — a returned
   *  error, a 500 with nothing thrown. Those group by their status message. */
  type?: string
  message?: string
  occurrences: number
  first_seen: string
  last_seen: string
  /** The most recent trace it happened in, so the row is one click from the
   *  thing itself. */
  sample_trace: string
}

export interface ErrorsResponse {
  range: { from: string; to: string }
  errors: ErrorClass[]
}

export function getErrors(
  params: Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<ErrorsResponse> {
  return apiGet<ErrorsResponse>('/errors', { params, ...(signal ? { signal } : {}) })
}

/** One process of a service: one pod, one container, one machine. A service is
 *  a pool, and a pool average is what hides one broken instance. */
export interface ServiceInstance {
  id: string
  version?: string
  calls: number
  errors: number
  error_rate: number
  calls_per_sec: number
  latency: Quantiles
  last_seen: string
  previous?: RED
  /** What the process's runtime reported about its machine. Absent when it
   *  sends no metrics, which is not the same as 0% CPU. */
  resources?: InstanceResources
}

/** One process's CPU, memory, garbage collection and threads. Every field is
 *  absent when nothing reported it. */
export interface InstanceResources {
  cpu_mean?: number
  cpu_peak?: number
  memory_bytes?: number
  heap_used_bytes?: number
  heap_limit_bytes?: number
  gc_share?: number
  threads?: number
}

export interface InstancesResponse {
  range: { from: string; to: string }
  service: string
  instances: ServiceInstance[]
}

export function getInstances(
  service: string,
  params: Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<InstancesResponse> {
  return apiGet<InstancesResponse>(`/services/${encodeURIComponent(service)}/instances`, {
    params,
    ...(signal ? { signal } : {}),
  })
}

/** One build of a service, as the window saw it. */
export interface Release extends RED {
  version: string
  first_seen: string
  last_seen: string
  operations: ({ name: string } & RED)[]
}

export type ReleaseVerdict = 'regressed' | 'improved' | 'unchanged' | 'insufficient'

export interface OperationComparison {
  name: string
  base?: RED
  target?: RED
  verdict: ReleaseVerdict
  /** The measured differences behind the verdict, both numbers in each. */
  reasons?: string[]
}

export interface ReleaseComparison {
  base: string
  target: string
  verdict: ReleaseVerdict
  operations: OperationComparison[]
}

export interface ReleasesResponse {
  range: { from: string; to: string }
  service: string
  releases: Release[]
  /** Absent when the window saw only one build. */
  comparison: ReleaseComparison | null
}

export function getReleases(
  service: string,
  params: Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<ReleasesResponse> {
  return apiGet<ReleasesResponse>(`/services/${encodeURIComponent(service)}/releases`, {
    params,
    ...(signal ? { signal } : {}),
  })
}

/** One synthetic check and its latest run. */
export interface SyntheticCheck {
  id: number
  name: string
  url: string
  method: string
  expect_status?: number
  expect_body?: string
  interval_seconds: number
  timeout_ms: number
  service: string
  environment?: string
  enabled: boolean
  last?: SyntheticResult
}

export interface SyntheticResult {
  at: string
  duration_ms: number
  status?: number
  ok: boolean
  error?: string
}

export interface SyntheticDraft {
  name: string
  url: string
  interval_seconds: number
  expect_status?: number
  expect_body?: string
  service?: string
  enabled: boolean
}

export function getSynthetics(signal?: AbortSignal): Promise<{ checks: SyntheticCheck[] }> {
  return apiGet('/synthetics', signal ? { signal } : {})
}

export function createSynthetic(draft: SyntheticDraft): Promise<SyntheticCheck> {
  return apiPost<SyntheticCheck>('/synthetics', draft)
}

export function deleteSynthetic(id: number): Promise<void> {
  return apiDelete<void>(`/synthetics/${id}`)
}

export function runSynthetic(id: number): Promise<SyntheticResult> {
  return apiPost<SyntheticResult>(`/synthetics/${id}/run`, {})
}

export type VitalRating = 'good' | 'needs-improvement' | 'poor'

/** Google's Core Web Vitals at the 75th percentile, in ms except CLS. Zero is
 *  "nothing reported it". */
export interface Vitals {
  lcp_ms: number
  inp_ms: number
  cls: number
  fcp_ms: number
  ttfb_ms: number
  load_p50_ms: number
  load_p75_ms: number
  ratings?: Record<string, VitalRating>
}

export interface RUMApp {
  service: string
  views: number
  error_views: number
  sessions: number
  error_rate: number
}

export interface RUMPage {
  page: string
  views: number
  error_views: number
  sessions: number
  error_rate: number
  vitals: Vitals
}

export interface RUMOverview {
  service: string
  views: number
  error_views: number
  sessions: number
  error_rate: number
  vitals: Vitals
  pages: RUMPage[]
  errors: { type: string; message: string; count: number; sessions: number; page?: string; last_seen: string }[]
  browsers: { name: string; mobile: boolean; views: number; lcp_ms: number }[]
}

export function getRUMApps(
  params: Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<{ apps: RUMApp[] }> {
  return apiGet('/rum', { params, ...(signal ? { signal } : {}) })
}

export function getRUMOverview(
  service: string,
  params: Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<{ overview: RUMOverview | null }> {
  return apiGet(`/rum/${encodeURIComponent(service)}`, { params, ...(signal ? { signal } : {}) })
}

/** Requests counted in customers and money, from span attributes. */
export interface BusinessImpact {
  calls: number
  failed: number
  users: number
  users_failed: number
  value_ok: number
  value_failed: number
  currency?: string
}

export interface BusinessReport {
  service: string
  total: BusinessImpact
  operations: ({ name: string } & BusinessImpact)[]
  value_attributes: string[]
  user_attributes: string[]
}

export function getBusiness(
  service: string,
  params: Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<{ report: BusinessReport }> {
  return apiGet(`/services/${encodeURIComponent(service)}/business`, { params, ...(signal ? { signal } : {}) })
}

export interface WeeklyReport {
  from: string
  to: string
  services: number
  calls: number
  worse: { service: string; why: string }[]
  incidents: { opened: number; resolved: number; still_open: number; mttr_minutes: number }
  down: SyntheticCheck[]
}

export function getWeeklyReport(
  signal?: AbortSignal,
): Promise<{ report: WeeklyReport; text: string; scheduled: boolean }> {
  return apiGet('/reports/weekly', signal ? { signal } : {})
}

export function sendWeeklyReport(): Promise<{ sent: boolean }> {
  return apiPost('/reports/weekly/send', {})
}

export interface BurndownPoint {
  timestamp: string
  total: number
  good: number
  bad: number
  remaining_fraction: number
}

export interface Burndown {
  slo: SLO
  range: TimeRangeJSON
  step_seconds: number
  allowed: number
  points: BurndownPoint[]
}

export function getSLOs(signal?: AbortSignal): Promise<{ slos: SLO[] | null }> {
  return apiGet<{ slos: SLO[] | null }>('/slos', signal ? { signal } : {})
}

export type SLOInput = Omit<SLO, 'id' | 'budget'>

export function createSLO(objective: SLOInput): Promise<SLO> {
  return apiPost<SLO>('/slos', objective)
}

export function deleteSLO(id: number): Promise<void> {
  return apiDelete<void>(`/slos/${id}`)
}

export function getBurndown(id: number, signal?: AbortSignal): Promise<Burndown> {
  return apiGet<Burndown>(`/slos/${id}/burndown`, signal ? { signal } : {})
}
