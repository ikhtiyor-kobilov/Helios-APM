import type { Phrase } from '../../i18n/phrase'
import type { TransactionHealth } from './services'
import type { FailureLogs } from './telemetry'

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
  /** On an application's map only: the service's own application (or
   *  `~unassigned`), and whether it is drawn because it talks to the
   *  application without being part of it. */
  application?: string
  boundary?: boolean
  /** On an application's map only: the database names the application calls
   *  on this engine-named node, at most three. */
  databases?: string[]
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

/** How many of a service's instances — its nodes — are in each state over the
 *  window (GET /topology/nodes). The ring around a tier on the map. */
export interface TierNodes {
  total: number
  ok: number
  warn: number
  error: number
  critical: number
  idle: number
}

export interface TierNodesResponse {
  range: TimeRangeJSON
  services: Record<string, TierNodes>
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
  /** Spans in other traces this one continues: the message a consumer
   *  processed. Absent when it continues none. */
  links?: SpanLink[] | null
  /** On a failed span only: what failed and where, read the way the errors
   *  page reads it, with the key of that page's row. */
  failure?: SpanFailure
}

export interface SpanFailure {
  type?: string
  /** Where the code failed, `app.py:48 · product`. Absent without a stack or
   *  code attributes. */
  location?: string
  file?: string
  line?: number
  in_library?: boolean
  /** The failure in words when the runtime reported a network code. */
  plain?: Phrase
  /** The ERROR line the request wrote to its log, for a span with no
   *  exception and no message: as the errors row's. */
  log_message?: string
  /** Why such a span has no line, as the errors row's `logs`. */
  logs?: FailureLogs
  /** The errors row this failure is counted in: its problem card. */
  problem: { operation: string; type: string; message: string }
}

export interface SpanLink {
  trace_id: string
  span_id: string
}

/** A span in another trace that links to one of this trace's spans. */
export interface LinkedSpan extends SpanLink {
  service: string
  operation: string
  start: string
  target_span_id: string
}

export interface Trace extends TraceSummary {
  spans: TraceSpan[]
  /** Spans elsewhere that link here, found near the trace's own time. Absent
   *  from an older API. */
  linked_from?: LinkedSpan[] | null
  /** The search for linked_from failed: empty means "could not look". */
  linked_from_unavailable?: boolean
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
  /** One edge's calls graded against its own median over the week before;
   *  only an edge's series with a named caller carries it. */
  grades?: TransactionHealth
}

export interface Health {
  status: string
  version: string
  /** Which pillars this instance stores. Absent from an older API, which is
   *  read as "all of them" rather than "none": hiding a working view is worse
   *  than offering one that turns out to be empty. */
  pillars?: { traces: boolean; logs: boolean; metrics: boolean }
  /** The collector's tail sampling. When on, raw-span views are a sample. */
  sampling?: { enabled: boolean; probability?: number }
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
  /** How a deploy went, once the deploy watcher has judged it. */
  verdict?: DeployVerdict | null
}

/** One operation of a deploy verdict: both builds' numbers behind its word. */
export interface DeployVerdictOperation {
  name: string
  verdict: string
  reasons?: string[] | null
}

/** A deploy, judged a fixed time after it shipped. `method` is `version`
 *  (new build against the one it replaced) or `time` (the minutes after
 *  against the half hour before, for a service that sends no version). */
export interface DeployVerdict {
  change_id: number
  service: string
  environment: string
  verdict: 'regressed' | 'improved' | 'unchanged' | 'insufficient' | string
  method: 'version' | 'time' | string
  base: string
  target: string
  operations?: DeployVerdictOperation[] | null
  judged_at: string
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
  /** `summary` in catalogue form, for the reader's language. */
  summary_phrase?: Phrase | null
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
  /** 'insufficient': too little of the symptom in the window to rank. */
  status?: 'insufficient'
  symptom: { service: string; operation?: string; metric: MetricKind }
  range: TimeRangeJSON
  step_seconds: number
  environment?: string
  change_point?: ChangePoint
  symptom_series?: SeriesPoint[] | null
  weights: RCAWeights
  causes: RCACause[]
  narrative: string
  /** `narrative` in catalogue form. Absent from an older API. */
  narrative_phrase?: Phrase | null
  /** Why an answer is thin: no change log, no downstream, nothing to explain. */
  notes?: string[] | null
  /** `notes` in catalogue form, one for one. */
  note_phrases?: (Phrase | null)[] | null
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
  /** The parts of the console this account is not shown. Absent from an older API. */
  denied_sections?: string[]
  /** False when the server is running with SIRIUS_AUTH_ENABLED=false. */
  auth_enabled: boolean
  /** True while the account signs in with the password the deployment's
   *  settings created it with. Absent from an older API. */
  first_password?: boolean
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
  denied_sections?: string[]
}

/** One account's grant, and what it comes to. */
export interface UserAccess {
  user: AdminUser
  scope_mode: 'all' | 'teams'
  applications: string[]
  denied_sections: string[]
  teams: string[]
  /** An administrator or an owner: never narrowed, whatever is stored. */
  exempt: boolean
  /** What the grant comes to today. Null is everything. */
  visible_services: string[] | null
  permissions: string[]
  sessions: number
}

/** What the access screens are drawn from. */
export interface AccessModel {
  roles: { role: Role; permissions: string[] }[]
  permissions: string[]
  sections: string[]
  applications: string[]
}

/** How one person likes the console. Empty is the console's own default. */
export interface UserPreferences {
  language?: string
  theme?: string
  time_range?: string
  refresh?: string
  environment?: string
  home_application?: string
  density?: string
  /** Starred services, by name. */
  watchlist?: string[]
  motion?: string
  /** "show" puts the Table button under every chart; hidden otherwise. */
  chart_tables?: string
  hour_cycle?: string
  time_zone?: string
  notify_min_severity?: string
  /** "HH:MM", both or neither. */
  quiet_from?: string
  quiet_to?: string
  /** Named filters on the logs and traces pages. */
  saved_searches?: SavedSearch[]
}

/** A page and its query string (no "?", no absolute window). */
export interface SavedSearch {
  name: string
  path: '/logs' | '/traces'
  query: string
}
