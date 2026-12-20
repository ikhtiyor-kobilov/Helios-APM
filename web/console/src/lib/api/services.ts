import type { Phrase } from '../../i18n/phrase'
import { apiGet, apiPost } from './client'
import type { InstanceResources } from './telemetry'
import type {
  ChangeEvent,
  Health,
  MetricKind,
  RCAResult,
  RED,
  REDSeries,
  ServiceDetail,
  ServicesResponse,
  ServiceSummary,
  TierNodesResponse,
  TimeRangeJSON,
  Topology,
  TopologyEdge,
  TopologyNode,
  Trace,
  TracesResponse,
} from './types'

/* --- endpoints ------------------------------------------------------------ */

export interface WindowParams {
  from: string
  to: string
  env?: string
  /** The selected application. List endpoints narrow to it; detail endpoints
   *  ignore it. */
  app?: string
}

export function getHealth(signal?: AbortSignal): Promise<Health> {
  return apiGet<Health>('/health', signal ? { signal } : {})
}

export function getServices(window: WindowParams, signal?: AbortSignal): Promise<ServicesResponse> {
  return apiGet<ServicesResponse>('/services', { params: { ...window }, ...(signal ? { signal } : {}) })
}

/** One bucket of a service's trend. Counts, so buckets can be added up. */
export interface TrendPoint {
  timestamp: string
  calls: number
  errors: number
  p95_ns: number
}

export interface ServiceTrend {
  service: string
  points: TrendPoint[]
}

export interface ServiceTrendsResponse {
  range: TimeRangeJSON
  step_seconds: number
  trends: ServiceTrend[]
}

/** Every service's window in buckets, in one request: the sparkline column
 *  of the service list. */
export function getServiceTrends(
  window: WindowParams & { buckets?: number },
  signal?: AbortSignal,
): Promise<ServiceTrendsResponse> {
  return apiGet<ServiceTrendsResponse>('/service-trends', { params: { ...window }, ...(signal ? { signal } : {}) })
}

/** A process's heap floor over one bucket: what survived its collections. */
export interface HeapFloor {
  timestamp: string
  bytes: number
}

export type LeakVerdict = 'leak' | 'growing' | 'stable' | 'insufficient'

export interface HeapVerdict {
  instance: string
  metric: string
  limit_bytes?: number
  floors: HeapFloor[]
  verdict: LeakVerdict
  slope_bytes_per_hour: number
  growth: number
  fit: number
}

/** Whether each of a service's processes is leaking (GET /services/{name}/memory). */
export function getServiceMemory(
  name: string,
  window: WindowParams,
  signal?: AbortSignal,
): Promise<{ step_seconds: number; instances: HeapVerdict[] }> {
  return apiGet(`/services/${encodeURIComponent(name)}/memory`, { params: { ...window }, ...(signal ? { signal } : {}) })
}

export function getService(
  name: string,
  window: WindowParams,
  signal?: AbortSignal,
): Promise<ServiceDetail> {
  return apiGet<ServiceDetail>(`/services/${encodeURIComponent(name)}`, {
    params: { ...window },
    ...(signal ? { signal } : {}),
  })
}

export function getTopology(window: WindowParams, signal?: AbortSignal): Promise<Topology> {
  return apiGet<Topology>('/topology', { params: { ...window }, ...(signal ? { signal } : {}) })
}

/** Every service's instances by state, for the health rings on the map. A
 *  store without the instance rollup answers 404, and the map draws each ring
 *  as one arc in the tier's own health instead. */
export function getTierNodes(window: WindowParams, signal?: AbortSignal): Promise<TierNodesResponse> {
  return apiGet<TierNodesResponse>('/topology/nodes', { params: { ...window }, ...(signal ? { signal } : {}) })
}

export interface TraceQuery extends WindowParams {
  service?: string
  operation?: string
  status?: 'error' | 'ok' | ''
  min_duration_ns?: number
  /** `key=value`: traces with a span carrying that attribute value. */
  attr?: string
  /** Words, each found in some span's name, route, statement or attributes. */
  q?: string
  /** `duration`: the window's slowest traces. Omitted: the newest. */
  order?: 'duration'
  limit?: number
}

export function getTraces(query: TraceQuery, signal?: AbortSignal): Promise<TracesResponse> {
  return apiGet<TracesResponse>('/traces', { params: { ...query }, ...(signal ? { signal } : {}) })
}

export function getTrace(id: string, signal?: AbortSignal): Promise<Trace> {
  return apiGet<Trace>(`/traces/${encodeURIComponent(id)}`, signal ? { signal } : {})
}

/** One row of a trace's call tree: a span, or several identical sibling
 *  calls folded into one (`count`). See GET /traces/{id}/callgraph. */
export interface CallGraphNode {
  span_id?: string
  name: string
  service: string
  kind: string
  /** Made by a profiler: its time is a sample, not a measurement. */
  inferred?: boolean
  detached?: boolean
  error?: boolean
  start_ns: number
  total_ns: number
  self_ns: number
  /** The trace time the self time covered, overlap between calls counted
   *  once. Absent from an older API. */
  wall_ns?: number
  /** Wall time over the trace's duration. */
  share: number
  count: number
  code?: string
  hot_path?: boolean
  /** Set on a fold: the row stands for that many smaller nodes. */
  other?: number
  children?: CallGraphNode[]
}

export interface CallGraph {
  duration_ns: number
  spans: number
  nodes: number
  folded: number
  inferred: boolean
  roots: CallGraphNode[]
  heaviest: {
    span_id: string
    name: string
    service: string
    kind: string
    inferred?: boolean
    count: number
    self_ns: number
    wall_ns?: number
    share: number
  }[]
  unexplained: { service: string; span_id: string; self_ns: number; share: number }[]
}

export function getCallGraph(id: string, signal?: AbortSignal): Promise<CallGraph> {
  return apiGet<CallGraph>(`/traces/${encodeURIComponent(id)}/callgraph`, signal ? { signal } : {})
}

export interface REDQuery extends WindowParams {
  /** Omitted is every service the caller may see, summed — which is the line
   *  the service map draws under itself. "Is the whole system busier than it
   *  was" is not a question about any one node. */
  service?: string
  /** Several services summed, comma-separated — one application's tiers.
   *  Ignored when `service` is set. */
  services?: string
  operation?: string
  /** Span kind the series covers. The API defaults to `server`: a service's own
   *  throughput is what was asked of it, not what it asked of others. */
  kind?: string
  /** Bucket width, as a Go duration such as `30s`. */
  step?: string
}

export function getRED(query: REDQuery, signal?: AbortSignal): Promise<REDSeries> {
  return apiGet<REDSeries>('/metrics/red', { params: { ...query }, ...(signal ? { signal } : {}) })
}

export interface EdgeREDQuery extends WindowParams {
  /** Omitted is every caller of `server` summed: a database's own series. */
  client?: string
  server: string
  connection_type?: string
  step?: string
}

/** The series of one line on the map: the calls `client` made to `server`. */
export function getEdgeRED(query: EdgeREDQuery, signal?: AbortSignal): Promise<REDSeries> {
  return apiGet<REDSeries>('/edges/red', { params: { ...query }, ...(signal ? { signal } : {}) })
}

/*
 * One thing the system was asked to do, measured end to end.
 *
 * A transaction is the root operation of a trace, not an endpoint of a service:
 * "POST /checkout" is what a customer did, and the twelve service calls under
 * it are how it was done. No service rollup can say this — it measures each of
 * the twelve separately, and none of them is the thing that either worked or
 * did not.
 */
/** How a window of one transaction's calls was spent, graded against what that
 *  transaction normally costs rather than against a fixed threshold: three
 *  times its own baseline is slow, five very slow, ten stalled. The five counts
 *  add up to `calls`. */
export interface TransactionHealth {
  normal: number
  slow: number
  very_slow: number
  stalled: number
  failed: number
  /** What the thresholds were derived from: this transaction's median over the
   *  week before the window. Shown, because "slow" means nothing without it. */
  baseline_ns: number
  slow_ns: number
  very_slow_ns: number
  stalled_ns: number
  /** True when the thresholds are an operator's, set for this transaction. */
  static?: boolean
  /** True when the baseline came from the window being graded — a transaction
   *  first seen an hour ago is graded against itself, which can say how many
   *  calls were slow but not that it has got slower. */
  estimated?: boolean
}

/** A transaction's verdict. Unknown is "too few calls to say", which is a
 *  different fact from normal. */
export type TransactionLevel = 'unknown' | 'normal' | 'warning' | 'critical'

export type TransactionReasonCode =
  | 'errors'
  | 'slow_calls'
  | 'stalled_calls'
  | 'latency_regression'
  | 'error_regression'
  | 'low_traffic'

/** One rule that fired, with the numbers it fired on. Shares are fractions,
 *  regressions are ratios against the window before. */
export interface TransactionReason {
  code: TransactionReasonCode
  level: TransactionLevel
  value: number
  threshold: number
}

export interface TransactionStatus {
  level: TransactionLevel
  reasons?: TransactionReason[]
}

export interface BusinessTransaction extends RED {
  service: string
  name: string
  /** The services the traces under it touched, scoped to what the caller may
   *  see. This is what makes it a path across the map rather than a table row. */
  services?: string[]
  /** Average spans in one of these. A checkout that became 40 spans overnight
   *  is a fan-out regression no per-service number shows. */
  spans_per_call?: number
  health?: TransactionHealth
  /** See TopologyNode.previous: absent is "not seen before", not "was fine". */
  previous?: RED
  /** The verdict the API's rules reached on the numbers above. */
  status?: TransactionStatus
}

export interface TransactionsResponse {
  range: TimeRangeJSON
  transactions: BusinessTransaction[]
}

export interface TransactionQuery extends WindowParams {
  /** Narrows to the transactions one service is the entry point for. */
  service?: string
  /** With service, narrows to one transaction. */
  name?: string
  limit?: number
}

export function getTransactions(
  query: TransactionQuery,
  signal?: AbortSignal,
): Promise<TransactionsResponse> {
  return apiGet<TransactionsResponse>('/transactions', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export interface ChangesResponse {
  range: TimeRangeJSON
  changes: ChangeEvent[]
}

export interface ChangeQuery extends WindowParams {
  service?: string
  /** Comma-separated kinds, e.g. `deploy,rollback`. */
  kind?: string
  limit?: number
}

/** The deploy and config timeline. */
export function getChanges(query: ChangeQuery, signal?: AbortSignal): Promise<ChangesResponse> {
  return apiGet<ChangesResponse>('/changes', { params: { ...query }, ...(signal ? { signal } : {}) })
}

export interface RCAQuery extends WindowParams {
  service: string
  operation?: string
  metric?: MetricKind
  /** How far downstream a candidate may be. The API defaults to three hops. */
  max_hops?: number
  max_causes?: number
  step_seconds?: number
}

/** Asks why one service's metric changed, and gets back a ranked list in which
 *  every score carries the numbers behind it. */
export function analyzeRootCause(query: RCAQuery, signal?: AbortSignal): Promise<RCAResult> {
  return apiPost<RCAResult>('/rca', query, signal ? { signal } : {})
}

/*
 * Applications: services grouped the way a team ships them, read from
 * service.namespace or set in the registry. An application is judged by its
 * worst business transaction, and by its own summed error rate beside that.
 */

export interface TransactionCounts {
  critical: number
  warning: number
  normal: number
  unknown: number
}

export interface Application {
  name: string
  services: string[]
  calls: number
  errors: number
  error_rate: number
  calls_per_sec: number
  transactions: TransactionCounts
  status: TransactionStatus
  /** Its retired services that still sent telemetry in the window. */
  retired_sending?: RetiredService[]
}

/** A registry row, as restoring one names it. */
export interface RetiredService {
  service: string
  environment: string
}

export interface ApplicationsResponse {
  range: TimeRangeJSON
  applications: Application[]
  /** Services filed under no application. */
  unassigned: string[]
}

export interface ApplicationDetail extends Application {
  range: TimeRangeJSON
  tiers: ServiceSummary[]
  business_transactions: BusinessTransaction[]
  /** Its part of the service map. A node not in `services` is a neighbour. */
  nodes: TopologyNode[]
  edges: TopologyEdge[]
}

export function getApplications(query: WindowParams, signal?: AbortSignal): Promise<ApplicationsResponse> {
  return apiGet<ApplicationsResponse>('/applications', { params: { ...query }, ...(signal ? { signal } : {}) })
}

export function getApplication(name: string, query: WindowParams, signal?: AbortSignal): Promise<ApplicationDetail> {
  return apiGet<ApplicationDetail>(`/applications/${encodeURIComponent(name)}`, {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

/*
 * Infrastructure: the hosts and containers under the services, read from the
 * Collector's hostmetrics and docker_stats receivers. Utilisations are 0..1;
 * zero means nothing reported one.
 */

export interface HostPoint {
  timestamp: string
  cpu: number
  memory: number
}

export interface Host {
  name: string
  cpu?: number
  memory?: number
  disk?: number
  last_seen: string
  services?: string[]
  saturated: boolean
  series?: HostPoint[]
}

export interface Container {
  service: string
  name?: string
  image?: string
  host?: string
  cpu?: number
  memory?: number
  cpu_throttled?: number
  saturated: boolean
  last_seen: string
}

export interface InfrastructureResponse {
  range: TimeRangeJSON
  step_seconds: number
  hosts: Host[]
  containers: Container[]
}

/** What one container's runtime reports: how much, against what limit. */
export interface ContainerFootprint {
  id: string
  name?: string
  host?: string
  memory_peak_bytes: number
  memory_limit_bytes?: number
  unlimited?: boolean
  cpu_mean_cores?: number
  cpu_peak_cores?: number
  cpu_limit_cores?: number
  cpu_throttled?: number
  floors?: { timestamp: string; bytes: number }[]
}

export interface ProcessFootprint {
  instance: string
  resources: InstanceResources
  heap?: { instance: string; metric: string; limit_bytes?: number; floors: { timestamp: string; bytes: number }[] }
}

export interface ResourceFinding {
  code: string
  severity: 'critical' | 'warning' | 'info'
  subject?: string
  others?: number
  summary: string
  summary_phrase?: Phrase | null
  fix: string
  fix_phrase?: Phrase | null
  saving_bytes?: number
}

export interface ServiceResources {
  service: string
  language?: string
  depth: 'runtime' | 'container'
  replicas: number
  memory_bytes: number
  memory_limit_bytes?: number
  cpu_cores?: number
  containers?: ContainerFootprint[]
  processes?: ProcessFootprint[]
  findings: ResourceFinding[]
}

export interface ResourcesResponse {
  range: TimeRangeJSON
  services: ServiceResources[]
}

export function getResources(query: WindowParams, signal?: AbortSignal): Promise<ResourcesResponse> {
  return apiGet<ResourcesResponse>('/resources', { params: { ...query }, ...(signal ? { signal } : {}) })
}

export function getInfrastructure(
  query: WindowParams & { step?: string },
  signal?: AbortSignal,
): Promise<InfrastructureResponse> {
  return apiGet<InfrastructureResponse>('/infrastructure', { params: { ...query }, ...(signal ? { signal } : {}) })
}
