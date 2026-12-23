import { apiGet } from './client'
import type { Phrase } from '../../i18n/phrase'
import type { WindowParams } from './services'
import type { FailureLogs } from './telemetry'
import type { ChangeEvent, TimeRangeJSON } from './types'

/* --- the causal engine: issues, anomalies, predictions --------------------- */

export type AnomalySeverity = 'none' | 'low' | 'medium' | 'high' | 'critical'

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
  /** `message` as a phrase where the engine wrote it (an anomaly). */
  message_phrase?: Phrase
  /** Set on the one event the engine judged to be where it started. */
  first_bad?: boolean
  /** Already happening before the incident started, at the same rate: shown,
   *  and left out of the ranking. */
  chronic?: boolean
  attributes?: Record<string, string> | null
}

export type { Phrase }

export interface Issue {
  fingerprint: string
  service: string
  environment?: string
  exception?: string
  /** The identity's shape, every number and id made `?`: groups, not for reading. */
  message?: string
  /** One real message, secrets removed, when the shape hid part of it. */
  sample_message?: string
  /** The issue in words when it names a network code. */
  plain?: Phrase
  /** Where the code threw: `app.py:48 · product`. Absent when no stack or code.* attribute said. */
  location?: string
  file?: string
  line?: number
  /** The only frame known is a library's. */
  in_library?: boolean
  endpoint?: string
  dependency?: string
  http_status?: number
  /** ErrorClass's: the line a sampled request logged when its spans recorded
   *  no exception and no message, or why there is none. */
  log_message?: string
  logs?: FailureLogs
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
  summary_phrase?: Phrase
}

export interface Prediction {
  subject: string
  service?: string
  metric: string
  current: number
  ceiling: number
  /** Where the fitted points start: the rise is from first at since to current. */
  first: number
  since?: string
  slope_per_second: number
  /** How well the line fits. A low r² is why a prediction is not shown. */
  r_squared: number
  seconds_to_ceiling?: number
  reaches_at?: string
  severity: AnomalySeverity
  summary: string
  summary_phrase?: Phrase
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
  summary_phrase?: Phrase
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
  why_phrase?: Phrase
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
  summary_phrase?: Phrase
}

export interface Explanation {
  subject: string
  reasons: string[]
  candidate?: RootCauseCandidate
  evidence?: Evidence[]
  summary: string
  /** The same sentences for the reader's language, index for index. */
  summary_phrase?: Phrase
  reason_phrases?: Phrase[] | null
  /** The dominant error, with where in the code it was thrown. */
  issue?: Issue
  /** The subject's nodes and requests that stand out. */
  hotspots?: Hotspot[] | null
}

/** A node slower or failing more than its peers, or a request worse than its
 *  own history. */
export interface Hotspot {
  kind: 'instance' | 'transaction'
  service: string
  name: string
  level: 'warning' | 'critical'
  calls: number
  error_rate: number
  p95_ns: number
  reference_p95_ns?: number
  reference_error_rate?: number
  cpu_peak?: number
  summary: string
  summary_phrase?: Phrase
}

export interface PlaybookStep {
  order: number
  action: string
  why?: string
  /** On a remediation step only: what taking it can cost. */
  risk?: 'low' | 'medium' | 'high'
  /** What it can break, and how to take it back: with any risk above low. */
  caution?: string
  undo?: string
}

export interface Playbook {
  id: string
  title: string
  condition: string
  confidence: number
  matched: string[]
  /** How many conditions could be judged. 1 of 1 is little evidence. */
  checked?: number
  diagnostics: PlaybookStep[]
  remediation: PlaybookStep[]
  /** The measurement that says the fix worked. Absent on an investigation
   *  stored before playbooks said it. */
  verify?: string
  related_metrics?: string[] | null
  related_logs?: string[] | null
  related_traces?: string[] | null
}


/** Why a service looks the way it does over the window: the reasons, the
 *  most likely cause and the evidence behind it. */
export function getServiceExplanation(
  service: string,
  query: { env?: string } & Partial<WindowParams> = {},
  signal?: AbortSignal,
): Promise<Explanation> {
  return apiGet<Explanation>(`/services/${encodeURIComponent(service)}/explain`, {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}

/** The playbooks whose conditions the service matches now, best first. */
export function getServicePlaybooks(
  service: string,
  query: { env?: string } & Partial<WindowParams> = {},
  signal?: AbortSignal,
): Promise<{ service: string; playbooks: Playbook[] | null }> {
  return apiGet<{ service: string; playbooks: Playbook[] | null }>(`/services/${encodeURIComponent(service)}/playbook`, {
    params: { ...query },
    ...(signal ? { signal } : {}),
  })
}
