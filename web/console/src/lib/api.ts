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

/** Performs one GET and decodes it, turning the API's error envelope into an
 *  ApiError so callers never have to look at two failure shapes. */
export async function apiGet<T>(path: string, options: RequestOptions = {}): Promise<T> {
  const url = `${API_BASE}${path}${buildQuery(options.params ?? {})}`

  const response = await fetch(url, {
    method: 'GET',
    headers: { Accept: 'application/json' },
    ...(options.signal ? { signal: options.signal } : {}),
  })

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
