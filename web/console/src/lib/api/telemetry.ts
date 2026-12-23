import { apiGet } from './client'
import type { StatementVerdict } from './incidents'
import type { TransactionHealth } from './services'
import type { Quantiles, RED, TimeRangeJSON } from './types'
import type { Phrase } from '../../i18n/phrase'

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
  /** When the oldest and newest sampled traces started. The sample is the
   *  newest traces, so it can cover minutes of a day-long window. */
  sample_from?: string
  sample_to?: string
  hotspots: TransactionHotspot[]
  snapshots: TransactionSnapshot[]
  /** The transaction's own map: who called whom, and which databases and
   *  brokers it reached, as measured in the sample. */
  flow: TransactionEdge[]
  /** Every failure inside the sampled traces, grouped by kind — including the
   *  ones the entry point recovered from. */
  errors: ErrorClass[]
}

/** One hop of a transaction's flow. `to` is a backend when the callee does not
 *  report spans of its own. */
export interface TransactionEdge {
  from: string
  to: string
  backend?: boolean
  calls: number
  per_transaction: number
  errors: number
  avg_ns: number
}

/** One bucket of a transaction's series, its calls graded against the
 *  transaction's own baseline. */
export interface TransactionPoint extends RED {
  timestamp: string
  normal: number
  slow: number
  very_slow: number
  stalled: number
  failed: number
}

export interface TransactionSeries {
  service: string
  name: string
  range: TimeRangeJSON
  step_seconds: number
  /** The baseline and thresholds every point was graded against. */
  health?: TransactionHealth
  points: TransactionPoint[]
}

export function getTransactionSeries(
  params: { service: string; name: string } & Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<TransactionSeries> {
  return apiGet<TransactionSeries>('/transactions/series', { params, ...(signal ? { signal } : {}) })
}

export function getTransactionDetail(
  params: { service: string; name: string } & Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<TransactionDetail> {
  return apiGet<TransactionDetail>('/transactions/detail', { params, ...(signal ? { signal } : {}) })
}

/** A piece of code across a transaction's slowest traces. */
export interface SlowMethod {
  service: string
  name: string
  kind: string
  inferred?: boolean
  code?: string
  traces: number
  trace_share: number
  avg_self_ns: number
  self_share: number
  worst_trace_id: string
  worst_span_id: string
}

export interface TransactionMethods {
  service: string
  name: string
  sampled: number
  skipped: number
  inferred: boolean
  methods: SlowMethod[]
}

export function getTransactionMethods(
  params: { service: string; name: string } & Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<TransactionMethods> {
  return apiGet<TransactionMethods>('/transactions/methods', { params, ...(signal ? { signal } : {}) })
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
  /** The schema, or the topic or queue for a broker. */
  database?: string
  /** The services that made these calls. */
  services?: string[]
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
export interface ErrorCause {
  service: string
  operation?: string
  type?: string
  /** The cause row's key: numbers and ids made `?`. Groups; not for reading. */
  message?: string
  /** The cause row's most recent real message, secrets removed. */
  sample_message?: string
  /** The cause row's plain sentence. */
  plain?: Phrase
  location?: string
  /** The fraction of the symptom's traces that end in this failure. */
  share: number
}

export interface ErrorClass {
  service: string
  operation: string
  /** Empty for a span that failed without an exception event — a returned
   *  error, a 500 with nothing thrown. Those group by their status message. */
  type?: string
  message?: string
  /** `log` for a row read from ERROR lines alone, with no failed span behind
   *  them, as a classic APM lists logged errors: `operation` is then the logger
   *  that wrote them and `message` the line's shape. */
  source?: 'log'
  occurrences: number
  first_seen: string
  last_seen: string
  /** The most recent trace it happened in, so the row is one click from the
   *  thing itself. */
  sample_trace: string
  /** Location's parts, so the line can be opened. */
  file?: string
  line?: number
  /** The only frame known is a library's. */
  in_library?: boolean
  kind?: string
  /** HTTP statuses the spans recorded, smallest first. For a failure with no exception, all it says. */
  http_statuses?: number[]
  /** What a client span called: `host:port/path`, as recorded. */
  target?: string
  /** One real message, secrets removed, when the shape hid part of it. */
  sample_message?: string
  /** What happened, in words, for a failure reported by a network code
   *  (ECONNREFUSED...): the code's meaning with what the row recorded. */
  plain?: Phrase
  /** What kind of bug this is: the key of its steps in the catalogues. */
  advice?: string
  /** The client spans that recorded this same failure. */
  also_on?: string[]
  /** Most of this row's traces fail further down: this row is that failure's symptom. */
  caused_by?: ErrorCause
  /** Where in the application's own code it was thrown, `File.java:142 ·
   *  method`, from the most recent stack or the span's code attributes. */
  location?: string
  /** The most recent occurrence's stack trace, as recorded. */
  stack?: string
  /** For a row with no exception and no message: the ERROR line the sampled
   *  request wrote to its own log, secrets removed. */
  log_message?: string
  /** Why such a row has no line: the service sent no logs, its logs carry no
   *  trace id, or the request logged no error. */
  logs?: FailureLogs
  /** The URL the most recent span recorded: what a client called, or the
   *  path a server was asked. No query string. */
  url?: string
  /** The release the most recent occurrence ran. */
  service_version?: string
  /** host.name values the row's spans or lines carried, at most three. */
  hosts?: string[]
  /** Occurrences in equal slices of the window, oldest first. */
  trend?: number[]
  /** The root of the most recent occurrence's trace: the business
   *  transaction it happened in. */
  transaction?: { service: string; name: string; path?: string }
}

export type FailureLogs = 'none' | 'untraced' | 'no_error'

export interface ErrorsResponse {
  range: { from: string; to: string }
  errors: ErrorClass[]
}

/** The lines around a failure. `available` is false when the code is not
 *  connected or the file is not there, and `reason` says which. */
export interface SourceExcerpt {
  available: boolean
  reason?: string
  path?: string
  /** The branch, tag or commit the code was read at; absent for a directory. */
  ref?: string
  /** True when `ref` was chosen by the release that failed. */
  release?: boolean
  line?: number
  start?: number
  lines?: string[]
}

export function getErrorSource(params: { service: string; version?: string; file: string; line: number }, signal?: AbortSignal): Promise<SourceExcerpt> {
  return apiGet<SourceExcerpt>('/errors/source', { params, ...(signal ? { signal } : {}) })
}

export interface CacheWriter {
  command: string
  operation: string
  /** The Redis type the command stores: string, hash, list, set, zset. */
  type: string
  calls: number
  last_seen: string
}

/** A line of the service's code that writes the failing read's key. */
export interface CodeWrite {
  path: string
  line: number
  command: string
  text: string
}

/** What the service's code says about who writes the failing read's key:
 *  `key` is that key with each interpolated part as `*`. `reason` says why the
 *  code was not searched; `partial` that the search stopped at its limit. */
export interface KeyWrites {
  reason?: string
  key?: string
  writes: CodeWrite[] | null
  files: number
  partial?: boolean
}

export interface CacheWriters {
  writers: CacheWriter[]
  read_type?: string
  /** Present when the failing line was named and its read's type is known. */
  code?: KeyWrites
}

export function getCacheWriters(params: Record<string, string | number | undefined>, signal?: AbortSignal): Promise<CacheWriters> {
  return apiGet<CacheWriters>('/errors/cache-writers', { params, ...(signal ? { signal } : {}) })
}

/** One kind of exception in one service over every endpoint, as
 *  a classic APM's Exceptions tab lists them. `type` is `HTTP 503` for a failure
 *  that recorded only a status; `logger` names an ERROR line's logger when the
 *  line carried no exception type. */
export interface ExceptionGroup {
  service: string
  type?: string
  logger?: string
  /** `log` when every occurrence was an ERROR line no failed span is behind. */
  source?: 'log'
  occurrences: number
  /** How many of them an error rule said are not errors: still listed,
   *  never counted against an endpoint. */
  ignored?: number
  per_minute: number
  /** How many endpoints (or loggers) it was thrown on. */
  operations: number
  first_seen: string
  last_seen: string
  sample_message?: string
}

export interface ExceptionsResponse {
  range: { from: string; to: string }
  exceptions: ExceptionGroup[]
}

export function getExceptions(
  params: Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<ExceptionsResponse> {
  return apiGet<ExceptionsResponse>('/errors/exceptions', { params, ...(signal ? { signal } : {}) })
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
  heap_committed_bytes?: number
  non_heap_bytes?: number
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

/*
 * Databases: the statements the estate makes, each against the window before.
 * The verdicts are the investigation's own — slower, amplified (more calls per
 * request: the N+1 signature), failing, new.
 */

export interface DatabaseStatement {
  service: string
  dependency: string
  db_system?: string
  statement: string
  calls: number
  errors: number
  traces: number
  p95_ns: number
  baseline_calls: number
  baseline_errors: number
  baseline_traces: number
  baseline_p95_ns: number
  first_at: string
  first_slow_at?: string
  sample_trace?: string
  /** Calls graded 3×, 5× and 10× the statement's own baseline median,
   *  failures excluded; all zero without a baseline. */
  slow: number
  very_slow: number
  stalled: number
  calls_per_request: number
  error_rate: number
  verdicts?: StatementVerdict[]
  latency_ratio?: number
  calls_ratio?: number
  summary?: string
}

export interface Database extends Backend {
  /** Peak share of the server's connection limit, from its own metrics. */
  pool_utilisation?: number
  saturated: boolean
}

export interface DatabasesResponse {
  range: TimeRangeJSON
  baseline: TimeRangeJSON
  databases: Database[]
  statements: DatabaseStatement[]
}

export function getDatabases(
  params: Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<DatabasesResponse> {
  return apiGet<DatabasesResponse>('/databases', { params, ...(signal ? { signal } : {}) })
}

/** One profile and sample type a service sent in the window. */
export interface ProfileKind {
  profile_type: string
  sample_type: string
  unit: string
  samples: number
  profiles: number
}

export interface ProfileFunction {
  function: string
  self: number
  total: number
}

export interface ProfileLine {
  function: string
  location: string
  self: number
}

/** What one service's profiles of one kind add up to in the window. */
export interface ProfileTop {
  range: TimeRangeJSON
  kinds: ProfileKind[]
  profile_type?: string
  sample_type?: string
  unit?: string
  total: number
  functions: ProfileFunction[]
  lines: ProfileLine[]
}

export function getServiceProfiles(
  service: string,
  params: Record<string, string | number | undefined>,
  signal?: AbortSignal,
): Promise<ProfileTop> {
  return apiGet<ProfileTop>(`/services/${encodeURIComponent(service)}/profiles`, {
    params,
    ...(signal ? { signal } : {}),
  })
}
