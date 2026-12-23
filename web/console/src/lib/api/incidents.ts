import type {
  Anomaly,
  AnomalySeverity,
  Evidence,
  Explanation,
  Issue,
  Phrase,
  Playbook,
  Prediction,
  RootCauseCandidate,
  ServiceDNA,
  SignalEvent,
} from './causal'
import { apiGet, apiPatch, apiPost } from './client'
import type { WindowParams } from './services'
import type { OperationComparison } from './telemetry'
import type { ChangeEvent, RCAResult, TimeRangeJSON } from './types'

/* --- incidents, timelines and annotations ---------------------------------- */

const INCIDENT_STATUSES = ['open', 'acknowledged', 'mitigated', 'resolved'] as const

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
  /** `summary` in catalogue form, for the reader's language. Absent for a
   *  declared incident, whose summary is what its author wrote, and from an
   *  older API. */
  summary_phrase?: Phrase | null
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

/** Whether the incident's service came back after its fix: the hour before the
 *  incident against the minutes after the fix, request by request. */
export interface IncidentRecovery {
  state: 'open' | 'unscoped' | 'waiting' | 'recovered' | 'not_recovered' | 'insufficient'
  ready_at?: string
  before?: TimeRangeJSON
  after?: TimeRangeJSON
  operations: OperationComparison[] | null
}

export function getIncidentRecovery(id: number, signal?: AbortSignal): Promise<IncidentRecovery> {
  return apiGet<IncidentRecovery>(`/incidents/${id}/recovery`, signal ? { signal } : {})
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
  summary_phrase?: Phrase
}

export interface SeverityBreakdown {
  factor: string
  weight: number
  value: number
  earned: number
  why?: string
  why_phrase?: Phrase
}

/** The engine's own grade for an incident, which is not the declared
 *  `IncidentSeverity` beside it: one is what somebody typed when they opened
 *  the incident, this one is computed from the blast radius and the signal. */
export interface ComputedSeverity {
  level: AnomalySeverity
  score: number
  factors: SeverityBreakdown[]
  summary: string
  summary_phrase?: Phrase
}

export interface FirstBadEvent {
  event: SignalEvent
  reason: string
  reason_phrase?: Phrase
  /** Why the obvious candidates were not it. "Why is the gateway not the
   *  cause" is asked at every incident review. */
  rejected?: string[] | null
  /** `rejected` in catalogue form, index for index. Absent from an older API. */
  rejected_phrases?: Phrase[] | null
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
  /** How far the ranking can be trusted. Absent from investigations stored
   *  before engine phase19.2. */
  certainty?: { level: 'conclusive' | 'ambiguous' | 'insufficient'; reason: string; reason_phrase?: Phrase }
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
  note_phrases?: Phrase[] | null
}

export type StatementVerdict = 'slower' | 'amplified' | 'repeated' | 'failing' | 'new'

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
  summary_phrase?: Phrase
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
  /** The engine's sentences as phrases; absent beside what a person wrote. */
  what_happened_phrases?: Phrase[]
  root_cause_phrase?: Phrase
  first_bad_event_phrase?: Phrase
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
  /** The lists' phrases, index for index. A prevention step's is null: it
   *  is the playbook's own text, said from `prevention_playbook`. */
  prevention_playbook?: string
  prevention_phrases?: (Phrase | null)[] | null
  missing_alerts_phrases?: (Phrase | null)[] | null
  missing_slos_phrases?: (Phrase | null)[] | null
  missing_resilience_phrases?: (Phrase | null)[] | null
  markdown: string
}

/** An incident nothing has analysed yet is a 404, never an empty
 *  investigation: "nothing has looked at this" and "the analysis found
 *  nothing" are different facts, and only the first is fixed by asking. */
export function getInvestigation(id: number, signal?: AbortSignal): Promise<Investigation> {
  return apiGet<Investigation>(`/incidents/${id}/investigation`, signal ? { signal } : {})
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
