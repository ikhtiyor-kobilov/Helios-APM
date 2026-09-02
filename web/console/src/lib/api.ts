/*
 * The typed client for the HELIOS read API.
 *
 * Requests are relative to the current origin. The Go binary serves the app
 * and mounts the API under /api/ on the same listener, so there is no base URL
 * to configure and nothing to rebuild when the console moves to another
 * address.
 *
 * The shapes below mirror internal/model. Durations are nanoseconds with an
 * _ns suffix, exactly as the API sends them; nothing is converted here.
 */

export const API_BASE = '/api/v1'

/* --- wire types ----------------------------------------------------------- */

export interface Quantiles {
  p50_ns: number
  p95_ns: number
  p99_ns: number
}

export interface RED {
  calls: number
  errors: number
  error_rate: number
  calls_per_sec: number
  latency: Quantiles
}

export interface TimeRangeJSON {
  from: string
  to: string
}

export interface ServiceSummary extends RED {
  name: string
  environments: string[] | null
  versions: string[] | null
  last_seen: string
}

export interface ServicesResponse {
  range: TimeRangeJSON
  services: ServiceSummary[]
}

export interface OperationSummary extends RED {
  name: string
  kind: string
}

export interface Dependency extends RED {
  service: string
  connection_type: string
}

export interface ServiceDetail extends ServiceSummary {
  range: TimeRangeJSON
  operations: OperationSummary[] | null
  upstreams: Dependency[] | null
  downstreams: Dependency[] | null
}

export type NodeKind = 'service' | 'infrastructure'

export interface TopologyNode extends RED {
  name: string
  kind: NodeKind
  environments: string[] | null
  last_seen: string
}

export interface TopologyEdge extends RED {
  client: string
  server: string
  connection_type: string
}

export interface Topology {
  range: TimeRangeJSON
  nodes: TopologyNode[]
  edges: TopologyEdge[]
}

export interface TraceSummary {
  trace_id: string
  start: string
  end: string
  duration_ns: number
  root_service: string
  root_operation: string
  span_count: number
  error_count: number
  services: string[] | null
  environment: string
}

export interface TracesResponse {
  range: TimeRangeJSON
  traces: TraceSummary[]
}

/** One span as the waterfall draws it. The API sends the fields that explain a
 *  slow or failed call, not the whole span: a thousand-span trace carrying every
 *  resource attribute would be megabytes to render one screen. */
export interface TraceSpan {
  span_id: string
  /** Empty on a root span, and on one whose parent was not sampled. */
  parent_span_id: string
  service: string
  service_version: string
  operation: string
  kind: string
  start: string
  duration_ns: number
  status: string
  status_message?: string
  http_method?: string
  http_route?: string
  http_status_code?: number
  db_system?: string
  db_operation?: string
  db_statement?: string
  peer_service?: string
  attributes?: Record<string, string> | null
}

export interface Trace extends TraceSummary {
  spans: TraceSpan[]
}

export interface REDPoint extends RED {
  timestamp: string
}

export interface REDSeries {
  service: string
  operation?: string
  range: TimeRangeJSON
  step_seconds: number
  points: REDPoint[]
}

export interface Health {
  status: string
  version: string
}

/* --- intelligence plane --------------------------------------------------- */

/** The metrics the intelligence plane can be asked about. Latency is in
 *  nanoseconds, an error rate is a 0..1 fraction and a rate is per second, so
 *  a renderer has to know which it is holding. */
export type MetricKind = 'latency_p99' | 'latency_p50' | 'error_rate' | 'rate'

export interface SeriesPoint {
  timestamp: string
  value: number
}

/** The bucket at which a series changed regime, not the bucket at which the
 *  detector became sure of it. */
export interface ChangePoint {
  index: number
  timestamp: string
  /** +1 for a rise, -1 for a fall. */
  direction: number
  before: number
  after: number
  /** The shift in standard deviations of the previous regime. */
  magnitude: number
}

export interface ChangeEvent {
  id: number
  kind: string
  service: string
  environment: string
  version?: string
  previous_version?: string
  title?: string
  description?: string
  author?: string
  source?: string
  commit_sha?: string
  links?: Record<string, string> | null
  metadata?: Record<string, string> | null
  occurred_at: string
  created_at?: string
}

/** Each weighted term of a score. They sum to the score exactly, which is what
 *  lets the panel show the arithmetic instead of asking for trust. */
export interface RCAComponents {
  correlation: number
  contribution: number
  lead_time: number
  change_proximity: number
}

export interface RCAEvidence {
  correlation: number
  contribution: number
  /** Positive means the candidate moved before the symptom. */
  lead_seconds: number
  change_proximity_seconds?: number
  sample_count: number
  change_point?: ChangePoint
  before: number
  after: number
  delta: number
  components: RCAComponents
}

export interface RCACause {
  kind: 'service' | 'call'
  service?: string
  operation?: string
  client?: string
  server?: string
  hops: number
  score: number
  evidence: RCAEvidence
  change?: ChangeEvent
  summary: string
  series?: SeriesPoint[] | null
  metric: MetricKind
}

export interface RCAWeights {
  correlation: number
  contribution: number
  lead_time: number
  change_proximity: number
}

export interface RCAResult {
  symptom: { service: string; operation?: string; metric: MetricKind }
  range: TimeRangeJSON
  step_seconds: number
  environment?: string
  change_point?: ChangePoint
  symptom_series?: SeriesPoint[] | null
  weights: RCAWeights
  causes: RCACause[]
  narrative: string
  /** Why an answer is thin: no change log, no downstream, nothing to explain. */
  notes?: string[] | null
}

/* --- transport ------------------------------------------------------------ */

/** An error the API described, carrying the code it chose. */
export class ApiError extends Error {
  readonly status: number
  readonly code: string

  constructor(status: number, code: string, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
  }
}

export type QueryValue = string | number | undefined | null

/** Builds a query string, dropping anything unset. An empty parameter is not
 *  the same as an absent one to the API: `status=` would be a filter. */
export function buildQuery(params: Record<string, QueryValue>): string {
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') continue
    search.set(key, String(value))
  }
  const query = search.toString()
  return query ? `?${query}` : ''
}

export interface RequestOptions {
  signal?: AbortSignal
  params?: Record<string, QueryValue>
}

/** Performs one request and decodes it, turning the API's error envelope into
 *  an ApiError so callers never have to look at two failure shapes. */
async function send<T>(url: string, init: RequestInit): Promise<T> {
  const response = await fetch(url, init)
  const body: unknown = await response.json().catch(() => null)

  if (!response.ok) {
    const envelope = body as { error?: { code?: string; message?: string } } | null
    throw new ApiError(
      response.status,
      envelope?.error?.code ?? 'unknown',
      envelope?.error?.message ?? `${response.status} ${response.statusText}`,
    )
  }
  return body as T
}

export function apiGet<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const url = `${API_BASE}${path}${buildQuery(options.params ?? {})}`
  return send<T>(url, {
    method: 'GET',
    headers: { Accept: 'application/json' },
    ...(options.signal ? { signal: options.signal } : {}),
  })
}

/** Performs one POST with a JSON body. Only the analysis endpoints take one:
 *  a question with a window, a metric and a set of bounds does not fit in a
 *  path, and it is not a resource to GET. */
export function apiPost<T>(path: string, body: unknown, options: RequestOptions = {}): Promise<T> {
  const url = `${API_BASE}${path}${buildQuery(options.params ?? {})}`
  return send<T>(url, {
    method: 'POST',
    headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    ...(options.signal ? { signal: options.signal } : {}),
  })
}

/* --- endpoints ------------------------------------------------------------ */

export interface WindowParams {
  from: string
  to: string
  env?: string
}

export function getHealth(signal?: AbortSignal): Promise<Health> {
  return apiGet<Health>('/health', signal ? { signal } : {})
}

export function getServices(window: WindowParams, signal?: AbortSignal): Promise<ServicesResponse> {
  return apiGet<ServicesResponse>('/services', { params: { ...window }, ...(signal ? { signal } : {}) })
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

export interface TraceQuery extends WindowParams {
  service?: string
  operation?: string
  status?: 'error' | 'ok' | ''
  min_duration_ns?: number
  limit?: number
}

export function getTraces(query: TraceQuery, signal?: AbortSignal): Promise<TracesResponse> {
  return apiGet<TracesResponse>('/traces', { params: { ...query }, ...(signal ? { signal } : {}) })
}

export function getTrace(id: string, signal?: AbortSignal): Promise<Trace> {
  return apiGet<Trace>(`/traces/${encodeURIComponent(id)}`, signal ? { signal } : {})
}

export interface REDQuery extends WindowParams {
  service: string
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
