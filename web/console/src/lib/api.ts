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

/** What a node is made of, as opposed to how it is doing. Every field is
 *  optional because every field is an attribute the instrumentation may simply
 *  not have set, and an absent one is absent rather than guessed. */
export interface EntityFacet {
  /** `db.system`, `messaging.system` or `rpc.system` of the calls made to a
   *  node that never reports for itself: postgresql, redis, kafka. */
  technology?: string
  /** `telemetry.sdk.language` and the process resource behind it, which
   *  describe an instrumented service rather than one of its calls. */
  language?: string
  runtime?: string
  runtime_version?: string
  sdk?: string
}

export interface TopologyNode extends RED {
  name: string
  kind: NodeKind
  environments: string[] | null
  versions: string[] | null
  last_seen: string
  /** How a node that never reports for itself was reached — db, messaging,
   *  grpc, http — from the busiest edge into it. Empty on a service. */
  connection_type?: string
  facet?: EntityFacet
  /** The same rollup over the window of equal width immediately before.
   *  Absent, never zeroed, when nothing was reported then: a service that did
   *  not exist an hour ago has no error rate to be compared against. */
  previous?: RED
}

export interface TopologyEdge extends RED {
  client: string
  server: string
  connection_type: string
  /** Share of calls the caller gave up on. Separate from the error rate: a
   *  refused connection is the callee's problem and a timeout is a
   *  disagreement between its latency and the caller's budget. */
  timeout_rate: number
  /** See TopologyNode.previous: absent is "not seen before", not "was fine". */
  previous?: RED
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
  /** Which pillars this instance stores. Absent from an older API, which is
   *  read as "all of them" rather than "none": hiding a working view is worse
   *  than offering one that turns out to be empty. */
  pillars?: { traces: boolean; logs: boolean; metrics: boolean; profiles?: boolean }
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

/* --- identity ------------------------------------------------------------- */

export type Role = 'viewer' | 'editor' | 'admin' | 'owner'

export interface PrincipalUser {
  id: number
  email: string
  display_name: string
  role: Role | ''
  kind: 'user' | 'api_key'
}

export interface Principal {
  user: PrincipalUser
  /** What this principal actually holds, which for a key is its role narrowed
   *  by its scopes. The console renders navigation from this rather than from
   *  a second copy of the role matrix, because a second copy is one that
   *  drifts. */
  permissions: string[]
  scope: { mode: 'all' | 'teams'; services: string[] }
  /** False when the server is running with HELIOS_AUTH_ENABLED=false. */
  auth_enabled: boolean
}

export interface SessionSummary {
  id: number
  user_agent: string
  ip: string
  created_at: string
  last_seen_at: string
  expires_at: string
  current: boolean
}

export interface AdminUser {
  id: number
  email: string
  display_name: string
  role: Role
  scope_mode: 'all' | 'teams'
  is_active: boolean
  last_login_at?: string
  locked_until?: string
  created_at: string
}

/* --- transport ------------------------------------------------------------ */

/** The name of the event dispatched when the API says the session is over.
 *
 *  Any call can be the one that discovers it, so the discovery is broadcast
 *  rather than returned: a provider listens once instead of every caller
 *  having to handle a 401 it did not ask about. */
export const SESSION_ENDED_EVENT = 'helios:session-ended'

/** Reads the double-submit CSRF token the server set at login.
 *
 *  It is a readable cookie on purpose: this page can read it and a page on
 *  another origin cannot, which is the whole of the scheme. */
export function csrfToken(): string {
  for (const part of document.cookie.split(';')) {
    const [name, ...rest] = part.trim().split('=')
    if (name === 'helios_csrf') return decodeURIComponent(rest.join('='))
  }
  return ''
}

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
  const response = await fetch(url, { credentials: 'same-origin', ...init })

  // 204 is the answer to every write that has nothing to say. Asking it for
  // JSON would throw on an empty body.
  const body: unknown =
    response.status === 204 ? null : await response.json().catch(() => null)

  if (!response.ok) {
    const envelope = body as { error?: { code?: string; message?: string } } | null
    if (response.status === 401) {
      // The credential is gone, whichever call happened to find out.
      window.dispatchEvent(new CustomEvent(SESSION_ENDED_EVENT))
    }
    throw new ApiError(
      response.status,
      envelope?.error?.code ?? 'unknown',
      envelope?.error?.message ?? `${response.status} ${response.statusText}`,
    )
  }
  return body as T
}

/** Headers for a request that changes something.
 *
 *  The CSRF token goes only on these: a GET carries no side effect worth
 *  forging, and the server does not ask for one. */
function writeHeaders(): HeadersInit {
  return {
    Accept: 'application/json',
    'Content-Type': 'application/json',
    'X-Helios-CSRF': csrfToken(),
  }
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
    headers: writeHeaders(),
    body: JSON.stringify(body),
    ...(options.signal ? { signal: options.signal } : {}),
  })
}

export function apiPatch<T>(path: string, body: unknown): Promise<T> {
  return send<T>(`${API_BASE}${path}`, {
    method: 'PATCH',
    headers: writeHeaders(),
    body: JSON.stringify(body),
  })
}

/** PUT is a full replacement, which is what the admin screens send: they edit a
 *  form they loaded a moment earlier, and a partial update of a document with
 *  nested fields is where two editors quietly overwrite each other. */
export function apiPut<T>(path: string, body: unknown): Promise<T> {
  return send<T>(`${API_BASE}${path}`, {
    method: 'PUT',
    headers: writeHeaders(),
    body: JSON.stringify(body),
  })
}

export function apiDelete<T>(path: string): Promise<T> {
  return send<T>(`${API_BASE}${path}`, { method: 'DELETE', headers: writeHeaders() })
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
  /** Omitted is every service the caller may see, summed — which is the line
   *  the service map draws under itself. "Is the whole system busier than it
   *  was" is not a question about any one node. */
  service?: string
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
  /** True when the baseline came from the window being graded — a transaction
   *  first seen an hour ago is graded against itself, which can say how many
   *  calls were slow but not that it has got slower. */
  estimated?: boolean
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
}

export interface TransactionsResponse {
  range: TimeRangeJSON
  transactions: BusinessTransaction[]
}

export interface TransactionQuery extends WindowParams {
  /** Narrows to the transactions one service is the entry point for. */
  service?: string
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

/* --- identity endpoints --------------------------------------------------- */

export function getPrincipal(signal?: AbortSignal): Promise<Principal> {
  return apiGet<Principal>('/auth/me', signal ? { signal } : {})
}

export function login(email: string, password: string): Promise<Principal> {
  return apiPost<Principal>('/auth/login', { email, password })
}

export function logout(): Promise<void> {
  return apiPost<void>('/auth/logout', {})
}

export function changePassword(currentPassword: string, newPassword: string): Promise<void> {
  return apiPost<void>('/auth/password', {
    current_password: currentPassword,
    new_password: newPassword,
  })
}

export function getSessions(signal?: AbortSignal): Promise<{ sessions: SessionSummary[] }> {
  return apiGet<{ sessions: SessionSummary[] }>('/auth/sessions', signal ? { signal } : {})
}

export function revokeSession(id: number): Promise<void> {
  return apiDelete<void>(`/auth/sessions/${id}`)
}

export function getUsers(signal?: AbortSignal): Promise<{ users: AdminUser[] }> {
  return apiGet<{ users: AdminUser[] }>('/admin/users', signal ? { signal } : {})
}

export function createUser(input: {
  email: string
  display_name: string
  role: Role
  password: string
}): Promise<AdminUser> {
  return apiPost<AdminUser>('/admin/users', input)
}

export function updateUser(
  id: number,
  patch: { display_name?: string; role?: Role; is_active?: boolean },
): Promise<AdminUser> {
  return apiPatch<AdminUser>(`/admin/users/${id}`, patch)
}

export function deleteUser(id: number): Promise<void> {
  return apiDelete<void>(`/admin/users/${id}`)
}

/* --- administration ------------------------------------------------------- */

export interface ServiceRef {
  name: string
  environment: string
}

export interface TeamMember {
  user_id: number
  email: string
  display_name: string
  joined_at: string
}

export interface Team {
  id: number
  name: string
  slug: string
  description: string
  created_at: string
  members: TeamMember[] | null
  services: ServiceRef[] | null
}

export type InvitationStatus = 'pending' | 'accepted' | 'expired'

export interface Invitation {
  id: number
  email: string
  role: Role
  status: InvitationStatus
  invited_by?: number
  expires_at: string
  created_at: string
}

export interface ApiKey {
  id: number
  name: string
  prefix: string
  scopes: string[]
  service?: string
  created_by: number
  last_used_at?: string
  expires_at?: string
  created_at: string
  /** The per-key ingest limits, 0 meaning unlimited. Absent from an older API,
   *  which reads as unlimited rather than as a limit of zero. */
  quota_rps?: number
  quota_bytes_per_minute?: number
}

export interface AuditEntry {
  actor_user_id?: number
  actor_api_key_id?: number
  actor: string
  action: string
  target_kind?: string
  target_id?: string
  status_code: number
  ip?: string
  user_agent?: string
  metadata?: Record<string, unknown> | null
  occurred_at: string
}

/** One signal's tier: how long its raw rows live, and how long the aggregate
 *  that outlives them does. Zero on either half means "use the instance-wide
 *  default", which is what lets a settings row written before the tier existed
 *  keep behaving exactly as it did. */
export interface PillarRetention {
  hot_days: number
  aggregated_days: number
}

export interface PillarRetentions {
  traces: PillarRetention
  logs: PillarRetention
  metrics: PillarRetention
  profiles: PillarRetention
}

export const RETENTION_PILLARS = ['traces', 'logs', 'metrics', 'profiles'] as const

export type RetentionPillar = (typeof RETENTION_PILLARS)[number]

export interface RetentionPolicy {
  raw_days: number
  rollup_days: number
  /** Per-pillar overrides. Absent from an older API, which reads as "no
   *  override" rather than as zeroes nobody chose. */
  pillars?: PillarRetentions
}

export interface InstanceSettings {
  instance_name: string
  otlp_http_endpoint: string
  otlp_grpc_endpoint: string
  default_environment: string
  retention: RetentionPolicy
}

export interface SettingsResponse {
  settings: InstanceSettings
  /** The storage tables whose TTL the write rewrote, empty when retention was
   *  unchanged. Rendered so the answer to "did that do anything" is on screen. */
  applied_to?: string[] | null
}

export interface RegistryEntry {
  id: number
  service: string
  environment: string
  display_name: string
  team: string
  tier: number
  repository_url: string
  runbook_url: string
  first_seen_at: string
  last_seen_at: string
  /** When somebody took this service out of the console. Absent is the normal
   *  case. A retired entry keeps everything else it had, `last_seen_at`
   *  included — which is what lets the registry show "retired, and still
   *  sending" rather than pretending the service stopped. */
  retired_at?: string
}

export interface PurgeResult {
  service: string
  environment: string
  /** The tables a delete was issued against. The deletes are background
   *  mutations, so this is what was asked, not what is already gone. */
  purged: string[] | null
  pending: boolean
}

export function getTeams(signal?: AbortSignal): Promise<{ teams: Team[] | null }> {
  return apiGet<{ teams: Team[] | null }>('/admin/teams', signal ? { signal } : {})
}

export function createTeam(input: { name: string; description: string }): Promise<Team> {
  return apiPost<Team>('/admin/teams', input)
}

export function deleteTeam(id: number): Promise<void> {
  return apiDelete<void>(`/admin/teams/${id}`)
}

/** Both setters replace the whole list. The server takes the set it is sent,
 *  so two people editing one team cannot merge into a state neither chose. */
export function setTeamMembers(id: number, userIDs: number[]): Promise<Team> {
  return apiPut<Team>(`/admin/teams/${id}/members`, { user_ids: userIDs })
}

export function setTeamServices(id: number, services: ServiceRef[]): Promise<Team> {
  return apiPut<Team>(`/admin/teams/${id}/services`, { services })
}

export function getInvitations(signal?: AbortSignal): Promise<{ invitations: Invitation[] | null }> {
  return apiGet<{ invitations: Invitation[] | null }>('/admin/invitations', signal ? { signal } : {})
}

export interface CreatedInvitation {
  invitation: Invitation
  /** The path of the link, shown once. It is not recoverable afterwards, which
   *  is why the screen keeps it on display until it is dismissed. */
  link_shown_once: string
}

export function createInvitation(input: { email: string; role: Role }): Promise<CreatedInvitation> {
  return apiPost<CreatedInvitation>('/admin/invitations', input)
}

export function deleteInvitation(id: number): Promise<void> {
  return apiDelete<void>(`/admin/invitations/${id}`)
}

export interface PendingInvitation {
  email: string
  role: Role
  expires_at: string
}

/** Both of these are called without a session: the invitee has no account yet. */
export function getInvitation(token: string): Promise<PendingInvitation> {
  return apiGet<PendingInvitation>(`/invitations/${encodeURIComponent(token)}`)
}

export function acceptInvitation(
  token: string,
  input: { display_name: string; password: string },
): Promise<{ email: string; role: Role }> {
  return apiPost<{ email: string; role: Role }>(
    `/invitations/${encodeURIComponent(token)}/accept`,
    input,
  )
}

export function getApiKeys(signal?: AbortSignal): Promise<{ api_keys: ApiKey[] | null }> {
  return apiGet<{ api_keys: ApiKey[] | null }>('/admin/api-keys', signal ? { signal } : {})
}

export interface CreatedApiKey {
  api_key: ApiKey
  key_shown_once: string
}

export function createApiKey(input: {
  name: string
  scopes: string[]
  service?: string
  /** 0, or absent, is unlimited. */
  quota_rps?: number
  quota_bytes_per_minute?: number
}): Promise<CreatedApiKey> {
  return apiPost<CreatedApiKey>('/admin/api-keys', input)
}

export function revokeApiKey(id: number): Promise<void> {
  return apiDelete<void>(`/admin/api-keys/${id}`)
}

export function getAudit(
  params: { limit?: number; actor?: number } = {},
  signal?: AbortSignal,
): Promise<{ entries: AuditEntry[] | null }> {
  return apiGet<{ entries: AuditEntry[] | null }>('/admin/audit', {
    params,
    ...(signal ? { signal } : {}),
  })
}

export function getSettings(signal?: AbortSignal): Promise<SettingsResponse> {
  return apiGet<SettingsResponse>('/admin/settings', signal ? { signal } : {})
}

export function saveSettings(settings: InstanceSettings): Promise<SettingsResponse> {
  return apiPut<SettingsResponse>('/admin/settings', settings)
}

export function getRegistry(
  options: { env?: string; includeRetired?: boolean; signal?: AbortSignal } = {},
): Promise<{ services: RegistryEntry[] | null }> {
  return apiGet<{ services: RegistryEntry[] | null }>('/registry', {
    // The flag is sent only when it is on: the API reads its presence, and an
    // `include_retired=0` would switch retired services back on.
    params: { env: options.env, ...(options.includeRetired ? { include_retired: '1' } : {}) },
    ...(options.signal ? { signal: options.signal } : {}),
  })
}

/** Hides a service. Nothing is deleted and `restoreService` undoes it. */
export function retireService(service: string, environment?: string): Promise<RegistryEntry> {
  return apiDelete<RegistryEntry>(`/registry/${encodeURIComponent(service)}${envQuery(environment)}`)
}

export function restoreService(service: string, environment?: string): Promise<RegistryEntry> {
  return apiPost<RegistryEntry>(
    `/registry/${encodeURIComponent(service)}/restore${envQuery(environment)}`,
    null,
  )
}

/** Deletes a retired service's telemetry and then its registry row.
 *
 *  `confirm` has to repeat the service name — the API refuses the call
 *  otherwise, so the typed name is a requirement rather than a nicety the
 *  console could decide to skip. */
export function purgeService(
  service: string,
  input: { environment?: string; confirm: string },
): Promise<PurgeResult> {
  return apiPost<PurgeResult>(`/registry/${encodeURIComponent(service)}/purge`, {
    environment: input.environment ?? '',
    confirm: input.confirm,
  })
}

/** `?env=` for the two lifecycle calls, which take it in the URL rather than in
 *  a body — DELETE has none, and restore's body would then be the only place
 *  the pair disagreed. */
function envQuery(environment?: string): string {
  return environment ? `?env=${encodeURIComponent(environment)}` : ''
}

export function updateRegistryEntry(
  service: string,
  patch: Partial<Pick<RegistryEntry, 'display_name' | 'team' | 'tier' | 'repository_url' | 'runbook_url'>> & {
    environment?: string
  },
): Promise<RegistryEntry> {
  return apiPut<RegistryEntry>(`/registry/${encodeURIComponent(service)}`, patch)
}

/* --- quick setup ---------------------------------------------------------- */

export type SetupTargetKind = 'language' | 'platform'

export interface SetupTarget {
  id: string
  label: string
  kind: SetupTargetKind
  summary: string
  docs_url?: string
  auto_instrumented: boolean
}

export interface SetupSnippet {
  title: string
  filename?: string
  language: string
  body: string
}

export interface SetupInstructions {
  target: SetupTarget
  snippets: SetupSnippet[]
  notes: string[] | null
}

export type SetupState =
  | 'waiting'
  | 'connected'
  | 'key_rejected'
  | 'payload_rejected'
  | 'throttled'
  | 'wrong_service'

export interface SetupStatus {
  state: SetupState
  service: string
  headline: string
  hint?: string
  spans: number
  first_seen_at?: string
  last_seen_at?: string
  other_services?: string[] | null
  detail?: string
}

export function getSetupTargets(signal?: AbortSignal): Promise<{ targets: SetupTarget[] }> {
  return apiGet<{ targets: SetupTarget[] }>('/setup/targets', signal ? { signal } : {})
}

/** The key travels in a POST body, never a query string: a key in a URL is a
 *  key in an access log and in this browser's history. */
export function getSetupSnippet(input: {
  target: string
  service: string
  environment?: string
  api_key?: string
}): Promise<SetupInstructions> {
  return apiPost<SetupInstructions>('/setup/snippet', input)
}

export interface MintedSetupKey {
  api_key: ApiKey
  key_shown_once: string
  key_prefix: string
  instructions?: SetupInstructions
}

export function mintSetupKey(input: {
  service: string
  environment?: string
  target?: string
}): Promise<MintedSetupKey> {
  return apiPost<MintedSetupKey>('/setup/keys', input)
}

export function getSetupStatus(
  params: { service: string; env?: string; key_prefix?: string },
  signal?: AbortSignal,
): Promise<SetupStatus> {
  return apiGet<SetupStatus>('/setup/status', { params, ...(signal ? { signal } : {}) })
}

/* --- alerting ------------------------------------------------------------- */

export type AlertPhase = 'ok' | 'pending' | 'firing' | 'resolved'
export type Severity = 'info' | 'warning' | 'critical'
export type RuleKind = 'threshold' | 'baseline_deviation' | 'heartbeat' | 'slo_burn'
export type AlertMetric = 'latency_p99' | 'latency_p50' | 'error_rate' | 'rate'

export interface Alert {
  fingerprint: string
  rule_id: number
  rule: string
  severity: Severity
  service: string
  environment?: string
  operation?: string
  phase: AlertPhase
  summary: string
  value: number
  since: string
  firing_since?: string
  acknowledged_at?: string
  acknowledged_by?: string
  /** Who silenced it, and why. Present when something is firing and nobody was
   *  told, which is the question that screen has to answer. */
  silenced?: string
  silenced_reason?: string
}

export interface AlertRuleDefinition {
  metric?: AlertMetric
  comparator?: '>' | '<'
  threshold?: number
  sigma?: number
  stale_after_seconds?: number
  group_by?: string[]
}

export interface AlertRule {
  id: number
  name: string
  kind: RuleKind
  /** The objective a `slo_burn` rule watches. Zero for every other kind: the
   *  subject of a burn rule is a promise, not a metric on a service. */
  slo_id?: number
  service: string
  environment: string
  operation?: string
  severity: Severity
  enabled: boolean
  for_seconds: number
  escalate_after_seconds: number
  definition: AlertRuleDefinition
  channel_ids: number[]
  escalation_channel_ids: number[]
  /** `automatic` when HELIOS provisioned this rule on discovering the service.
   *  It changes nothing about how the rule behaves; the console says which so
   *  a team can tell what they chose from what they were given. */
  origin?: RuleOrigin
}

export type RuleOrigin = 'manual' | 'automatic'

export interface Silence {
  id: number
  reason: string
  author: string
  service?: string
  environment?: string
  operation?: string
  rule_id?: number
  severity?: string
  starts_at: string
  ends_at: string
  recurrence: 'none' | 'weekly'
}

export interface NotificationChannel {
  id: number
  name: string
  kind: 'telegram' | 'webhook' | 'slack' | 'email'
  enabled: boolean
  created_at: string
  /** Secrets arrive as a fixed marker, never as their value. Sending the marker
   *  back keeps whatever is stored. */
  config: Record<string, unknown>
}

export interface DeliveryReceipt {
  id: number
  channel_id: number
  fingerprint?: string
  notification: string
  status: string
  attempts: number
  last_error?: string
  created_at: string
  delivered_at?: string
}

export function getAlerts(
  includeResolved = false,
  signal?: AbortSignal,
): Promise<{ alerts: Alert[] | null }> {
  return apiGet<{ alerts: Alert[] | null }>('/alerts', {
    params: includeResolved ? { include: 'all' } : {},
    ...(signal ? { signal } : {}),
  })
}

export function acknowledgeAlert(fingerprint: string): Promise<{ acknowledged_by: string }> {
  return apiPost<{ acknowledged_by: string }>(`/alerts/${encodeURIComponent(fingerprint)}/ack`, {})
}

/** The RCA answer frozen when the alert fired, not a fresh one: the telemetry
 *  has moved on, and what fired it is the question. */
export function getAlertCause(fingerprint: string, signal?: AbortSignal): Promise<RCAResult> {
  return apiGet<RCAResult>(`/alerts/${encodeURIComponent(fingerprint)}/cause`, signal ? { signal } : {})
}

export function getAlertRules(signal?: AbortSignal): Promise<{ rules: AlertRule[] | null }> {
  return apiGet<{ rules: AlertRule[] | null }>('/alert-rules', signal ? { signal } : {})
}

export type AlertRuleInput = Omit<AlertRule, 'id'>

export function createAlertRule(rule: AlertRuleInput): Promise<AlertRule> {
  return apiPost<AlertRule>('/alert-rules', rule)
}

export function updateAlertRule(id: number, rule: AlertRuleInput): Promise<AlertRule> {
  return apiPut<AlertRule>(`/alert-rules/${id}`, rule)
}

export function deleteAlertRule(id: number): Promise<void> {
  return apiDelete<void>(`/alert-rules/${id}`)
}

export function getSilences(signal?: AbortSignal): Promise<{ silences: Silence[] | null }> {
  return apiGet<{ silences: Silence[] | null }>('/silences', signal ? { signal } : {})
}

export function createSilence(input: {
  reason: string
  service?: string
  rule_id?: number
  minutes: number
}): Promise<Silence> {
  return apiPost<Silence>('/silences', input)
}

export function deleteSilence(id: number): Promise<void> {
  return apiDelete<void>(`/silences/${id}`)
}

export function getChannels(signal?: AbortSignal): Promise<{ channels: NotificationChannel[] | null }> {
  return apiGet<{ channels: NotificationChannel[] | null }>('/channels', signal ? { signal } : {})
}

export function createChannel(input: {
  name: string
  kind: NotificationChannel['kind']
  config: Record<string, unknown>
  enabled?: boolean
}): Promise<NotificationChannel> {
  return apiPost<NotificationChannel>('/channels', input)
}

export function updateChannel(
  id: number,
  input: { name: string; kind: NotificationChannel['kind']; config: Record<string, unknown>; enabled?: boolean },
): Promise<NotificationChannel> {
  return apiPut<NotificationChannel>(`/channels/${id}`, input)
}

export function deleteChannel(id: number): Promise<void> {
  return apiDelete<void>(`/channels/${id}`)
}

/** Sends a real message now. A channel that has never been tested is a channel
 *  that fails during the first outage. */
export function testChannel(id: number): Promise<{ sent: boolean }> {
  return apiPost<{ sent: boolean }>(`/channels/${id}/test`, {})
}

export function getDeliveries(signal?: AbortSignal): Promise<{ deliveries: DeliveryReceipt[] | null }> {
  return apiGet<{ deliveries: DeliveryReceipt[] | null }>('/notifications', signal ? { signal } : {})
}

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

export function getSLO(id: number, signal?: AbortSignal): Promise<SLO> {
  return apiGet<SLO>(`/slos/${id}`, signal ? { signal } : {})
}

export type SLOInput = Omit<SLO, 'id' | 'budget'>

export function createSLO(objective: SLOInput): Promise<SLO> {
  return apiPost<SLO>('/slos', objective)
}

export function updateSLO(id: number, objective: SLOInput): Promise<SLO> {
  return apiPut<SLO>(`/slos/${id}`, objective)
}

export function deleteSLO(id: number): Promise<void> {
  return apiDelete<void>(`/slos/${id}`)
}

export function getBurndown(id: number, signal?: AbortSignal): Promise<Burndown> {
  return apiGet<Burndown>(`/slos/${id}/burndown`, signal ? { signal } : {})
}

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
  agg?: string
  quantile?: number
  group_by?: string
  step?: number
  max_series?: number
}

export function getMetricNames(
  query: { q?: string; service?: string; limit?: number },
  signal?: AbortSignal,
): Promise<{ names: string[] | null }> {
  return apiGet<{ names: string[] | null }>('/metrics/names', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export function getMetricSeries(
  query: { name?: string; q?: string; service?: string; limit?: number },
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

/* --- incidents, timelines and annotations ---------------------------------- */

export const INCIDENT_STATUSES = ['open', 'acknowledged', 'mitigated', 'resolved'] as const

export type IncidentStatus = (typeof INCIDENT_STATUSES)[number]

export type IncidentSeverity = 'info' | 'warning' | 'critical'

export interface Incident {
  id: number
  title: string
  status: IncidentStatus
  severity: IncidentSeverity
  service?: string
  environment?: string
  summary?: string
  alert_rule_id?: number
  fingerprint?: string
  assignee_id?: number
  assignee?: string
  impact?: string
  root_cause?: string
  lessons?: string
  started_at: string
  acknowledged_at?: string
  mitigated_at?: string
  resolved_at?: string
  /** How long it lasted, or has lasted. Computed by the API so an ongoing
   *  incident's duration does not depend on the reader's clock. */
  duration_seconds: number
  /** Whether the analysis frozen at detection exists. The snapshot itself is
   *  only sent for a single incident, never in a list. */
  has_snapshot: boolean
  rca_snapshot?: RCAResult
}

export type IncidentEventKind = 'detected' | 'status' | 'assigned' | 'comment' | 'alert' | 'note'

export interface IncidentEvent {
  id: number
  kind: IncidentEventKind
  actor: string
  text: string
  metadata?: Record<string, string>
  occurred_at: string
}

export interface Annotation {
  id: number
  service?: string
  environment?: string
  kind?: string
  text: string
  tags?: string[] | null
  author?: string
  incident_id?: number
  occurred_at: string
  /** Present when the marker covers a window — a maintenance, a load test —
   *  which the chart draws as a band rather than a line. */
  ends_at?: string
}

/** "unresolved" is the three statuses a triage list wants, in one word. */
export function getIncidents(
  params: { status?: string; service?: string; limit?: number } = {},
  signal?: AbortSignal,
): Promise<{ incidents: Incident[] | null }> {
  const query: Record<string, string> = {}
  if (params.status) query.status = params.status
  if (params.service) query.service = params.service
  if (params.limit) query.limit = String(params.limit)
  return apiGet<{ incidents: Incident[] | null }>('/incidents', {
    params: query,
    ...(signal ? { signal } : {}),
  })
}

export function getIncident(id: number, signal?: AbortSignal): Promise<Incident> {
  return apiGet<Incident>(`/incidents/${id}`, signal ? { signal } : {})
}

export function getIncidentTimeline(
  id: number,
  signal?: AbortSignal,
): Promise<{ events: IncidentEvent[] | null }> {
  return apiGet<{ events: IncidentEvent[] | null }>(
    `/incidents/${id}/timeline`,
    signal ? { signal } : {},
  )
}

export function declareIncident(input: {
  title: string
  severity: IncidentSeverity
  service?: string
  environment?: string
  summary?: string
}): Promise<Incident> {
  return apiPost<Incident>('/incidents', input)
}

/** A patch: only the fields sent are changed, so two people editing different
 *  halves of an incident page do not overwrite each other. */
export function updateIncident(
  id: number,
  patch: Partial<
    Pick<
      Incident,
      'title' | 'status' | 'severity' | 'assignee' | 'impact' | 'root_cause' | 'lessons'
    >
  >,
): Promise<Incident> {
  return apiPatch<Incident>(`/incidents/${id}`, patch)
}

export function commentOnIncident(id: number, text: string): Promise<IncidentEvent> {
  return apiPost<IncidentEvent>(`/incidents/${id}/comments`, { text })
}

/** The rendered postmortem. JSON rather than the download, because the console
 *  shows it before anybody decides to copy it. */
export function getPostmortem(id: number, signal?: AbortSignal): Promise<{ markdown: string }> {
  return apiGet<{ markdown: string }>(`/incidents/${id}/postmortem`, {
    params: { format: 'json' },
    ...(signal ? { signal } : {}),
  })
}

export function getAnnotations(
  params: WindowParams & { service?: string; incident_id?: number },
  signal?: AbortSignal,
): Promise<{ annotations: Annotation[] | null }> {
  const query: Record<string, string> = { from: params.from, to: params.to }
  if (params.env) query.env = params.env
  if (params.service) query.service = params.service
  if (params.incident_id) query.incident_id = String(params.incident_id)
  return apiGet<{ annotations: Annotation[] | null }>('/annotations', {
    params: query,
    ...(signal ? { signal } : {}),
  })
}

export function createAnnotation(input: {
  text: string
  service?: string
  environment?: string
  kind?: string
  incident_id?: number
  occurred_at?: string
  ends_at?: string
}): Promise<Annotation> {
  return apiPost<Annotation>('/annotations', input)
}

export function deleteAnnotation(id: number): Promise<void> {
  return apiDelete<void>(`/annotations/${id}`)
}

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

/* --- the causal engine: issues, anomalies, predictions --------------------- */

export type AnomalySeverity = 'none' | 'low' | 'medium' | 'high' | 'critical'

/** The order the API grades in, so a console sort cannot invent its own. */
export const SEVERITY_RANK: Record<AnomalySeverity, number> = {
  none: 0,
  low: 1,
  medium: 2,
  high: 3,
  critical: 4,
}

export type EventType =
  | 'request'
  | 'span'
  | 'log'
  | 'error'
  | 'deployment'
  | 'metric_anomaly'
  | 'dependency_failure'
  | 'timeout'
  | 'db_slow_query'
  | 'connection_pool_exhaustion'
  | 'queue_lag'
  | 'cache_failure'
  | 'infrastructure_anomaly'

/** One thing that happened, in the one shape everything happens in. Every
 *  field but the timestamp and the type is optional: a log line has no
 *  duration, a deploy has neither a trace nor a metric. */
export interface SignalEvent {
  id: string
  timestamp: string
  type: EventType
  severity?: AnomalySeverity
  trace_id?: string
  span_id?: string
  parent_span_id?: string
  service?: string
  service_version?: string
  environment?: string
  host?: string
  endpoint?: string
  dependency?: string
  duration_ns?: number
  http_status?: number
  status?: string
  fingerprint?: string
  deployment_id?: number
  value?: number
  baseline?: number
  deviation?: number
  detector?: string
  message?: string
  /** Set on the one event the engine judged to be where it started. */
  first_bad?: boolean
  /** Already happening before the incident started, at the same rate: shown,
   *  and left out of the ranking. */
  chronic?: boolean
  attributes?: Record<string, string> | null
}

export interface Issue {
  fingerprint: string
  service: string
  environment?: string
  exception?: string
  message?: string
  location?: string
  endpoint?: string
  dependency?: string
  http_status?: number
  occurrence_count: number
  first_seen: string
  last_seen: string
  affected_traces?: string[] | null
  affected_endpoints?: string[] | null
  trace_count?: number
  endpoint_count?: number
}

export interface Anomaly {
  subject: string
  service?: string
  metric: string
  kind: EventType
  timestamp: string
  duration_seconds?: number
  baseline: number
  current: number
  deviation: number
  unit: string
  detector: string
  severity: AnomalySeverity
  /** The other detectors, from other families of signal, that agree. One
   *  detector on one series never promotes itself past medium. */
  confirmations?: string[] | null
  summary: string
}

export interface Prediction {
  subject: string
  service?: string
  metric: string
  current: number
  ceiling: number
  slope_per_second: number
  /** How well the line fits. A low r² is why a prediction is not shown. */
  r_squared: number
  seconds_to_ceiling?: number
  reaches_at?: string
  severity: AnomalySeverity
  summary: string
}

export interface IssueQuery extends Partial<WindowParams> {
  service?: string
  env?: string
  endpoint?: string
  limit?: number
}

export function getIssues(
  query: IssueQuery = {},
  signal?: AbortSignal,
): Promise<{ range: TimeRangeJSON; issues: Issue[] | null }> {
  return apiGet<{ range: TimeRangeJSON; issues: Issue[] | null }>('/issues', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export function getIssue(fingerprint: string, query: IssueQuery = {}, signal?: AbortSignal): Promise<Issue> {
  return apiGet<Issue>(`/issues/${encodeURIComponent(fingerprint)}`, {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export function getAnomalies(
  query: { service?: string; env?: string } & Partial<WindowParams> = {},
  signal?: AbortSignal,
): Promise<{ range: TimeRangeJSON; anomalies: Anomaly[] | null }> {
  return apiGet<{ range: TimeRangeJSON; anomalies: Anomaly[] | null }>('/anomalies', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export function getPredictions(
  query: { env?: string } & Partial<WindowParams> = {},
  signal?: AbortSignal,
): Promise<{ range: TimeRangeJSON; predictions: Prediction[] | null }> {
  return apiGet<{ range: TimeRangeJSON; predictions: Prediction[] | null }>('/predictions', {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

/* --- per service: DNA, health, explanation, playbook ----------------------- */

export interface DNAMeasure {
  name: string
  unit: string
  baseline: number
  current: number
  low_band: number
  high_band: number
  changed: boolean
  change_ratio?: number
}

export interface ServiceDNA {
  service: string
  environment?: string
  reference_range: TimeRangeJSON
  current_range: TimeRangeJSON
  measures: DNAMeasure[]
  changed: boolean
  summary: string
}

export interface HealthFactor {
  name: string
  weight: number
  value: number
  earned: number
  detail?: string
}

export interface ServiceHealthScore {
  service: string
  score: number
  level: AnomalySeverity
  factors: HealthFactor[]
  summary: string
}

export interface Evidence {
  kind: string
  source: string
  timestamp?: string
  metric?: string
  expected_value?: number
  actual_value?: number
  unit?: string
  severity?: AnomalySeverity
  relation: string
  summary: string
  event_id?: string
}

/** Each weighted term of a root-cause score. A term that could not be judged
 *  is `evaluable: false` and leaves the denominator rather than scoring zero. */
export interface ScoreTerm {
  name: string
  weight: number
  earned: number
  evaluable: boolean
  why?: string
}

export interface RootCauseCandidate {
  component: string
  kind: string
  service?: string
  environment?: string
  /** 0..100, and an evidence score rather than a probability — which is why
   *  the label beside it is the API's word and not a percent sign. */
  score: number
  score_label: string
  terms: ScoreTerm[]
  evidence: Evidence[]
  first_event_id?: string
  first_seen?: string
  change?: ChangeEvent
  summary: string
}

export interface Explanation {
  subject: string
  reasons: string[]
  candidate?: RootCauseCandidate
  evidence?: Evidence[]
  summary: string
}

export interface PlaybookStep {
  order: number
  action: string
  why?: string
}

export interface PlaybookCommand {
  label: string
  platform: string
  command: string
  /** "safe" or "destructive". A destructive command is written down and graded
   *  so the list is reviewable; there is deliberately no run button. */
  safety: string
  explanation?: string
}

export interface Playbook {
  id: string
  title: string
  condition: string
  confidence: number
  matched: string[]
  diagnostics: PlaybookStep[]
  remediation: PlaybookStep[]
  commands?: PlaybookCommand[] | null
  related_metrics?: string[] | null
  related_logs?: string[] | null
  related_traces?: string[] | null
}

export function getServiceDNA(
  name: string,
  query: Partial<WindowParams> & { env?: string } = {},
  signal?: AbortSignal,
): Promise<ServiceDNA> {
  return apiGet<ServiceDNA>(`/services/${encodeURIComponent(name)}/dna`, {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export function getServiceHealthScore(
  name: string,
  query: Partial<WindowParams> & { env?: string } = {},
  signal?: AbortSignal,
): Promise<ServiceHealthScore> {
  return apiGet<ServiceHealthScore>(`/services/${encodeURIComponent(name)}/health`, {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export function explainService(
  name: string,
  query: Partial<WindowParams> & { env?: string } = {},
  signal?: AbortSignal,
): Promise<Explanation> {
  return apiGet<Explanation>(`/services/${encodeURIComponent(name)}/explain`, {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

export function getServicePlaybook(
  name: string,
  query: Partial<WindowParams> & { env?: string } = {},
  signal?: AbortSignal,
): Promise<{ service: string; playbooks: Playbook[] | null }> {
  return apiGet<{ service: string; playbooks: Playbook[] | null }>(
    `/services/${encodeURIComponent(name)}/playbook`,
    { params: { ...query }, ...(signal ? { signal } : {}) },
  )
}

/* --- what-if simulation ---------------------------------------------------- */

export interface ImpactNode {
  service: string
  hops: number
  endpoints?: string[] | null
  calls_per_sec?: number
}

export interface Simulation {
  target: string
  mode: string
  /** Always true in this build: there is no adapter that could make a
   *  simulation touch anything. */
  dry_run: boolean
  directly_affected: ImpactNode[]
  indirectly_affected: ImpactNode[]
  affected_endpoints: number
  risk: AnomalySeverity
  summary: string
  notes?: string[] | null
}

export function simulate(
  input: { target: string; mode?: string; env?: string; from?: string; to?: string },
  signal?: AbortSignal,
): Promise<Simulation> {
  return apiPost<Simulation>('/simulations', input, { ...(signal ? { signal } : {}) })
}

/* --- an incident's investigation ------------------------------------------- */

export type Relationship =
  | 'caused'
  | 'propagated_to'
  | 'depends_on'
  | 'preceded'
  | 'correlated_with'
  | 'amplified_by'
  | 'blocked_by'

export interface CausalEdge {
  /** Event IDs, not service names: one pair of services can be linked twice in
   *  one incident for different reasons. */
  source_event: string
  target_event: string
  relationship_type: Relationship
  time_delta_seconds: number
  evidence_count: number
  confidence_score: number
  explanation: string
  source_component?: string
  target_component?: string
}

export interface CausalGraph {
  events: SignalEvent[] | null
  edges: CausalEdge[] | null
  /** The path from the root cause to the symptom, as event IDs, with the
   *  readable labels beside it. */
  chain?: string[] | null
  chain_labels?: string[] | null
}

export interface BlastRadius {
  services: string[] | null
  endpoints: string[] | null
  dependencies: string[] | null
  service_count: number
  endpoint_count: number
  trace_count: number
  request_count: number
  error_count: number
  timeout_count: number
  affected_users?: number
  infrastructure_count?: number
  latency_impact_ns?: number
  summary: string
}

export interface SeverityBreakdown {
  factor: string
  weight: number
  value: number
  earned: number
  why?: string
}

/** The engine's own grade for an incident, which is not the declared
 *  `IncidentSeverity` beside it: one is what somebody typed when they opened
 *  the incident, this one is computed from the blast radius and the signal. */
export interface ComputedSeverity {
  level: AnomalySeverity
  score: number
  factors: SeverityBreakdown[]
  summary: string
}

export interface FirstBadEvent {
  event: SignalEvent
  reason: string
  /** Why the obvious candidates were not it. "Why is the gateway not the
   *  cause" is asked at every incident review. */
  rejected?: string[] | null
}

export interface ScoreWeights {
  first_anomaly: number
  direct_dependency: number
  temporal_relation: number
  trace_evidence: number
  error_propagation: number
  deployment_correlation: number
  resource_saturation: number
  blast_radius_consistency: number
  competing_evidence: number
}

export interface SimilarIncident {
  incident_id: number
  title: string
  similarity: number
  matched_features: string[]
  root_cause?: string
  resolution?: string
  started_at: string
  resolved_at?: string
}

export interface Investigation {
  id?: number
  incident_id?: number
  range: TimeRangeJSON
  environment?: string
  engine: string
  source: string
  computed_at: string
  root_cause?: RootCauseCandidate
  candidates: RootCauseCandidate[] | null
  weights: ScoreWeights
  explanation: Explanation
  first_bad_event?: FirstBadEvent
  causal_graph: CausalGraph
  blast_radius: BlastRadius
  severity: ComputedSeverity
  timeline: SignalEvent[] | null
  issues: Issue[] | null
  anomalies: Anomaly[] | null
  deployments: ChangeEvent[] | null
  service_dna?: ServiceDNA[] | null
  predictions?: Prediction[] | null
  playbooks: Playbook[] | null
  similar_incidents?: SimilarIncident[] | null
  trace_samples?: string[] | null
  /** Database statements that moved against their own history, costliest first. */
  statements?: StatementFinding[] | null
  notes?: string[] | null
}

export type StatementVerdict = 'slower' | 'amplified' | 'failing' | 'new'

export interface StatementFinding {
  service: string
  dependency: string
  db_system?: string
  /** The statement's shape: each literal collapsed to `?`. */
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
  verdicts: StatementVerdict[]
  latency_ratio?: number
  calls_ratio?: number
  error_rate: number
  summary: string
}

export interface AutopsyEntry {
  at: string
  what: string
  source?: string
  event_id?: string
  kind?: string
}

export interface Autopsy {
  incident_id: number
  title: string
  generated_at: string
  what_happened: string
  root_cause: string
  first_bad_event: string
  timeline: AutopsyEntry[] | null
  affected_services: string[] | null
  affected_endpoints: string[] | null
  blast_radius: BlastRadius
  causal_chain: string[] | null
  deployment_relation?: string
  evidence: Evidence[] | null
  similar_incidents?: SimilarIncident[] | null
  detection_seconds?: number
  recovery_seconds?: number
  recommended_prevention: string[] | null
  missing_alerts: string[] | null
  missing_slos: string[] | null
  missing_resilience: string[] | null
  markdown: string
}

/** An incident nothing has analysed yet is a 404, never an empty
 *  investigation: "nothing has looked at this" and "the analysis found
 *  nothing" are different facts, and only the first is fixed by asking. */
export function getInvestigation(id: number, signal?: AbortSignal): Promise<Investigation> {
  return apiGet<Investigation>(`/incidents/${id}/investigation`, signal ? { signal } : {})
}

export function getIncidentRootCause(
  id: number,
  signal?: AbortSignal,
): Promise<{
  root_cause?: RootCauseCandidate
  candidates: RootCauseCandidate[] | null
  weights: ScoreWeights
  explanation: Explanation
  first_bad_event?: FirstBadEvent
  computed_at: string
  engine: string
}> {
  return apiGet(`/incidents/${id}/root-cause`, signal ? { signal } : {})
}

export function getIncidentEvidence(
  id: number,
  signal?: AbortSignal,
): Promise<{ evidence: Evidence[] | null; issues: Issue[] | null; anomalies: Anomaly[] | null }> {
  return apiGet(`/incidents/${id}/evidence`, signal ? { signal } : {})
}

export function getIncidentGraph(id: number, signal?: AbortSignal): Promise<CausalGraph> {
  return apiGet<CausalGraph>(`/incidents/${id}/causal-graph`, signal ? { signal } : {})
}

export function getIncidentBlastRadius(
  id: number,
  signal?: AbortSignal,
): Promise<{ blast_radius: BlastRadius; severity: ComputedSeverity }> {
  return apiGet(`/incidents/${id}/blast-radius`, signal ? { signal } : {})
}

export function getIncidentPlaybook(
  id: number,
  signal?: AbortSignal,
): Promise<{ playbooks: Playbook[] | null; actions_enabled?: boolean }> {
  return apiGet(`/incidents/${id}/playbook`, signal ? { signal } : {})
}

/** Names one recommended step or command; the server looks up the text itself,
 *  so nothing a client writes reaches the runbook endpoint. */
export interface IncidentActionRequest {
  playbook_id: string
  step?: number
  command?: string
  note?: string
}

export interface IncidentActionResponse {
  id: string
  accepted: boolean
  result: { status: number; body?: string }
}

export function sendIncidentAction(id: number, request: IncidentActionRequest): Promise<IncidentActionResponse> {
  return apiPost<IncidentActionResponse>(`/incidents/${id}/actions`, request)
}

export function getSimilarIncidents(
  id: number,
  signal?: AbortSignal,
): Promise<{ similar_incidents: SimilarIncident[] | null }> {
  return apiGet(`/incidents/${id}/similar`, signal ? { signal } : {})
}

export function getAutopsy(id: number, signal?: AbortSignal): Promise<Autopsy> {
  return apiGet<Autopsy>(`/incidents/${id}/autopsy`, signal ? { signal } : {})
}

/** Asks for a fresh analysis. The 202 carries the *previous* investigation as
 *  `current`, so a caller that renders it as its own result would show a stale
 *  analysis as a fresh one. */
export function requestInvestigation(
  id: number,
  signal?: AbortSignal,
): Promise<{ incident_id: number; queued: boolean; queued_at: string; current?: Investigation }> {
  return apiPost(`/incidents/${id}/investigate`, {}, signal ? { signal } : {})
}

/* --- code intelligence ----------------------------------------------------- */

export type RepositoryProvider = 'github' | 'gitlab' | 'bitbucket' | 'local'
export type IndexStatus = 'pending' | 'indexing' | 'ready' | 'failed'

/** A connected repository. There is no token field anywhere in this type: the
 *  API stores a *reference* to a secret and resolves it server-side, so a
 *  credential never reaches the browser even for an admin. */
export interface Repository {
  id: number
  name: string
  provider: RepositoryProvider
  url: string
  project_identifier: string
  default_branch: string
  local_path: string
  services: string[] | null
  auth_secret_ref?: string
  status: IndexStatus
  indexed_commit?: string
  indexed_at?: string
  last_error?: string
}

export type CodeSeverity = 'low' | 'medium' | 'high' | 'critical'

export interface CodeFinding {
  id: string
  rule_id: string
  rule: string
  severity: CodeSeverity
  file: string
  line: number
  function?: string
  evidence: string
  explanation: string
  recommendation: string
}

export interface CodeHotspot {
  file: string
  line: number
  function?: string
  symbol?: string
  errors: number
  executions: number
  latency_ns: number
  last_change?: string
  hotspot_score: number
  runtime_error_score: number
  latency_score: number
  frequency_score: number
  change_score: number
  grade: string
  explanation: string
}

/** `high` is only reachable where the runtime is already paying for a static
 *  risk. A finding on its own never gets there, which is the whole point of
 *  the intersection. */
export type CodeConfidence = 'low' | 'medium' | 'high'

export interface CodeDiagnosis {
  file: string
  line: number
  function?: string
  confidence: CodeConfidence
  score: number
  static?: CodeFinding[] | null
  runtime?: CodeHotspot | null
  changed_in_deployment: boolean
  evidence: string[] | null
  summary: string
}

export interface CodeMeasurement {
  label: string
  value: number
  unit?: string
}

/** The measured case for or against one location. `proven` false is a real
 *  answer, not a failure: it means the numbers do not support the claim. */
export interface CodeProof {
  file: string
  line: number
  function?: string
  measurements: CodeMeasurement[] | null
  failure_rate: number
  conclusion: string
  proven: boolean
}

export interface CodeAnalysis {
  repository: Repository
  service: string
  from: string
  to: string
  hotspots: CodeHotspot[] | null
  diagnoses: CodeDiagnosis[] | null
  proofs?: CodeProof[] | null
}

export interface CodeSymbol {
  file: string
  name: string
  kind: string
  package?: string
  receiver?: string
  start_line: number
  end_line: number
}

export interface CodeRoute {
  method: string
  path: string
  handler: string
  file: string
  line: number
}

export interface CodeLocation {
  file: string
  line: number
  function?: string
  symbol?: string
  commit?: string
  confidence: number
  method: string
  explanation: string
}

export interface CodePathStep {
  symbol: string
  file: string
  line: number
  score: number
  grade: string
  position: number
}

export interface CodeLocateResult {
  repository: Repository
  locations: CodeLocation[] | null
  findings?: CodeFinding[] | null
  code_path?: CodePathStep[] | null
}

export interface BlameLine {
  line: number
  sha: string
  short?: string
  author: string
  email?: string
  when: string
  summary?: string
  text?: string
}

export interface CodeCommit {
  sha: string
  short: string
  author: string
  email?: string
  when: string
  subject: string
  files?: { path: string; added: number; deleted: number; status?: string }[] | null
}

export function getRepositories(signal?: AbortSignal): Promise<{ repositories: Repository[] | null }> {
  return apiGet('/repositories', signal ? { signal } : {})
}

export function createRepository(repo: Partial<Repository>): Promise<Repository> {
  return apiPost<Repository>('/repositories', repo)
}

export function deleteRepository(id: number): Promise<void> {
  return apiDelete<void>(`/repositories/${id}`)
}

/** The finished run, when the server indexed it here and now. */
export interface IndexRunSummary {
  commit: string
  mode: string
  files_indexed: number
  files_skipped: number
  symbols: number
  findings: number
}

/** The accepted run, when the server put it on its indexing queue. A full run
 *  of a large repository is minutes, which is longer than any proxy in front
 *  of the API will hold a connection open, so the repository's own status is
 *  what says when it finished. */
export interface IndexRunQueued {
  status: 'queued' | 'already_queued'
  repository_id: number
}

export type IndexRunResult = IndexRunSummary | IndexRunQueued

export function isQueuedRun(result: IndexRunResult): result is IndexRunQueued {
  return 'status' in result
}

/** Asks for an indexing run. An instance with a queue answers immediately and
 *  indexes in the background; one without still runs it inline and answers
 *  with the summary, so both shapes have to be handled. */
export function indexRepository(
  id: number,
  mode: 'full' | 'incremental' = 'incremental',
): Promise<IndexRunResult> {
  return apiPost(`/repositories/${id}/index`, {}, { params: { mode, async: 'true' } })
}

export function getCodeHotspots(
  repositoryID: number,
  signal?: AbortSignal,
): Promise<{ hotspots: CodeHotspot[] | null }> {
  return apiGet('/code/hotspots', {
    params: { repository_id: repositoryID },
    ...(signal ? { signal } : {}),
  })
}

export function getCodeFindings(
  repositoryID: number,
  params: { rule?: string; file?: string } = {},
  signal?: AbortSignal,
): Promise<{ findings: CodeFinding[] | null }> {
  return apiGet('/code/findings', {
    params: { repository_id: repositoryID, ...params },
    ...(signal ? { signal } : {}),
  })
}

/** The measured window for one service's code. `prove` asks for the top
 *  locations' arithmetic with it, which costs two more aggregates each. */
export function getCodeAnalysis(
  params: { service: string; from?: string; to?: string; env?: string; prove?: number },
  signal?: AbortSignal,
): Promise<CodeAnalysis> {
  return apiGet('/code/analysis', {
    params: {
      service: params.service,
      ...(params.from ? { from: params.from } : {}),
      ...(params.to ? { to: params.to } : {}),
      ...(params.env ? { env: params.env } : {}),
      ...(params.prove ? { prove: params.prove } : {}),
    },
    ...(signal ? { signal } : {}),
  })
}

export function proveLocation(
  request: {
    service: string
    file: string
    line: number
    function?: string
    local_timeout_ms?: number
    from?: string
    to?: string
  },
  signal?: AbortSignal,
): Promise<CodeProof> {
  return apiPost<CodeProof>('/code/prove', request, signal ? { signal } : {})
}

/** The code beneath an incident, measured over the window the investigation
 *  itself was computed over. A 404 means one of two different things — nothing
 *  has analysed the incident, or no repository is connected for its service —
 *  and the panel says which. */
export function getIncidentCode(id: number, signal?: AbortSignal): Promise<CodeAnalysis> {
  return apiGet<CodeAnalysis>(`/incidents/${id}/code`, signal ? { signal } : {})
}

/** The line range is `from`/`to` because that is what the endpoint calls it —
 *  line numbers, not a time window, which is the one place in this client
 *  where those two names mean something else. */
/** Maps a runtime signal — a span's code attributes, a stack trace, an
 *  endpoint — to ranked source locations. A POST because a stack trace does
 *  not fit in a query string, not because anything changes. */
export function locateCode(
  request: {
    service: string
    code_file?: string
    code_line?: number
    code_function?: string
    stack?: string
    http_method?: string
    http_route?: string
    operation?: string
  },
  signal?: AbortSignal,
): Promise<CodeLocateResult> {
  return apiPost<CodeLocateResult>('/code/locate', request, signal ? { signal } : {})
}

export function getBlame(
  params: { repository_id: number; file: string; from?: number; to?: number },
  signal?: AbortSignal,
): Promise<{ file: string; blame: BlameLine[] | null }> {
  return apiGet('/code/blame', {
    params: {
      repository_id: params.repository_id,
      file: params.file,
      ...(params.from ? { from: params.from } : {}),
      ...(params.to ? { to: params.to } : {}),
    },
    ...(signal ? { signal } : {}),
  })
}

export function getCodeCommits(
  params: { repository_id: number; file?: string; limit?: number },
  signal?: AbortSignal,
): Promise<{ commits: CodeCommit[] | null }> {
  return apiGet('/code/commits', {
    params: {
      repository_id: params.repository_id,
      ...(params.file ? { file: params.file } : {}),
      ...(params.limit ? { limit: params.limit } : {}),
    },
    ...(signal ? { signal } : {}),
  })
}

/* --- saved views ----------------------------------------------------------- */

/** A named filter set on one page, private to the person who saved it. The
 *  filters are the page's own query string: every page filters by something
 *  different, and a typed shape would need a migration each time one grew a
 *  control. */
export interface SavedView {
  id: number
  name: string
  route: string
  /** The query string, without its leading '?'. */
  query: string
  created_at: string
  updated_at: string
}

export function getSavedViews(route?: string, signal?: AbortSignal): Promise<{ views: SavedView[] | null }> {
  return apiGet('/views', {
    ...(route ? { params: { route } } : {}),
    ...(signal ? { signal } : {}),
  })
}

export function saveView(view: { name: string; route: string; query: string }): Promise<SavedView> {
  return apiPost<SavedView>('/views', view)
}

export function deleteSavedView(id: number): Promise<void> {
  return apiDelete<void>(`/views/${id}`)
}

/* --- dashboards ------------------------------------------------------------ */

/** A panel's source. The set is closed and defined by the API: a panel that
 *  cannot be expressed as an endpoint that already exists does not go in, so
 *  there is no query language and no second charting path. */
export type PanelKind = 'red' | 'slo_burndown' | 'log_patterns' | 'metric' | 'heatmap' | 'incident_counts'

export interface DashboardPanel {
  id: number
  /** Place in the list. The API renumbers to 0..n-1 on write, so what comes
   *  back is the order it will be drawn in. */
  position: number
  title: string
  kind: PanelKind
  /** The source's parameters. Flat strings: they differ per kind and all end
   *  up in a query string. */
  params: Record<string, string>
  chart: string
  /** Width in columns out of twelve. */
  span: number
}

export interface Dashboard {
  id: number
  /** Set when the dashboard is shared with a team: readable by its members,
   *  still writable only by the owner. */
  team_id?: number
  name: string
  description: string
  /** The stored default window, e.g. '1h'. The shell's picker overrides it for
   *  the current visit. */
  window: string
  panels: DashboardPanel[]
  created_at: string
  updated_at: string
}

/** What one source accepts, as the API describes it. The panel form is built
 *  from this rather than from a copy in the console: two copies of a closed set
 *  drift, and the one that drifts produces a 400 nobody can explain. */
export interface PanelSource {
  kind: PanelKind
  required: string[]
  optional: string[]
  charts: string[]
}

export type PanelInput = Omit<DashboardPanel, 'id' | 'position'> & { position?: number }

export interface DashboardInput {
  name: string
  description?: string
  window?: string
  team_id?: number
  panels: PanelInput[]
}

/** A patch leaves absent fields alone. Sending `panels` replaces the whole
 *  list, which is how a reorder is saved. */
export interface DashboardPatch {
  name?: string
  description?: string
  window?: string
  /** 0 unshares the dashboard; there is no separate "clear" flag. */
  team_id?: number
  panels?: PanelInput[]
}

export function getDashboards(signal?: AbortSignal): Promise<{ dashboards: Dashboard[] | null }> {
  return apiGet('/dashboards', signal ? { signal } : {})
}

export function getDashboard(id: number, signal?: AbortSignal): Promise<Dashboard> {
  return apiGet<Dashboard>(`/dashboards/${id}`, signal ? { signal } : {})
}

export function getPanelSources(signal?: AbortSignal): Promise<{ sources: PanelSource[] }> {
  return apiGet('/panel-sources', signal ? { signal } : {})
}

export function createDashboard(dashboard: DashboardInput): Promise<Dashboard> {
  return apiPost<Dashboard>('/dashboards', dashboard)
}

export function updateDashboard(id: number, patch: DashboardPatch): Promise<Dashboard> {
  return apiPatch<Dashboard>(`/dashboards/${id}`, patch)
}

export function deleteDashboard(id: number): Promise<void> {
  return apiDelete<void>(`/dashboards/${id}`)
}
