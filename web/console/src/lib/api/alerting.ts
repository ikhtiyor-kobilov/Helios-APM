import type { Phrase } from '../../i18n/phrase'
import { apiDelete, apiGet, apiPost, apiPut } from './client'
import type { RCAResult } from './types'

/* --- alerting ------------------------------------------------------------- */

export type AlertPhase = 'ok' | 'pending' | 'firing' | 'resolved'
export type Severity = 'info' | 'warning' | 'critical'
export type RuleKind = 'threshold' | 'baseline_deviation' | 'heartbeat' | 'health' | 'log_match' | 'synthetic'
export type AlertMetric = 'latency_p99' | 'latency_p50' | 'error_rate' | 'rate'

export interface Alert {
  fingerprint: string
  rule_id: number
  rule: string
  severity: Severity
  service: string
  environment?: string
  operation?: string
  /** A health rule's scope; for `database`, `service` names a database. */
  scope?: HealthScope
  phase: AlertPhase
  summary: string
  /** `summary` in catalogue form, for the reader's language. Absent where the
   *  sentence has none, and from an older API. */
  summary_phrase?: Phrase | null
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
  /* The health rule half: what it applies to, and its two levels. */
  scope?: HealthScope
  application?: string
  min_calls?: number
  critical?: HealthCriteria
  warning?: HealthCriteria
  /* The log rule half: what a line contains, its lowest level, the attributes
     it carries. `threshold` is then a count of lines. */
  search?: string
  level?: string
  attributes?: Record<string, string>
  /** The synthetic check a `synthetic` rule watches; `threshold` is then the
   *  lowest share of passing runs, 0..1. */
  check_id?: number
}

export type HealthScope = 'service' | 'transaction' | 'database'
export type HealthMetric = 'latency_p50' | 'latency_p95' | 'latency_p99' | 'error_rate' | 'rate' | 'slow_share' | 'stalled_share'

/** One comparison. With `relative`, the threshold is a multiple of the same
 *  metric over the hour before the evaluation window. */
export interface HealthCondition {
  metric: HealthMetric
  comparator: '>' | '<'
  threshold: number
  relative?: boolean
}

export interface HealthCriteria {
  match: 'all' | 'any'
  conditions: HealthCondition[]
}

export interface AlertRule {
  id: number
  name: string
  kind: RuleKind
  service: string
  environment: string
  operation?: string
  severity: Severity
  enabled: boolean
  for_seconds: number
  escalate_after_seconds: number
  /** How long the condition must stay clear before the alert resolves. */
  resolve_after_seconds: number
  /** Re-send an unacknowledged firing alert this often; 0 says it once. */
  repeat_every_seconds: number
  definition: AlertRuleDefinition
  channel_ids: number[]
  escalation_channel_ids: number[]
  /** `automatic` when SIRIUS provisioned this rule on discovering the service.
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
  /** 0 = Sunday. With daily_start/daily_end, a weekly window. */
  weekdays?: number[]
  daily_start?: string
  daily_end?: string
  /** IANA zone the daily times are in. */
  time_zone?: string
  /** A planned outage: no incident opens while it is in force. */
  maintenance?: boolean
}

export interface NotificationChannel {
  id: number
  name: string
  kind: 'telegram' | 'webhook' | 'slack' | 'email' | 'pagerduty' | 'opsgenie'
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
  app?: string,
): Promise<{ alerts: Alert[] | null }> {
  return apiGet<{ alerts: Alert[] | null }>('/alerts', {
    params: { ...(includeResolved ? { include: 'all' } : {}), ...(app ? { app } : {}) },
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

export type AlertRuleInput = Omit<AlertRule, 'id' | 'origin'>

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
  minutes?: number
  starts_at?: string
  ends_at?: string
  maintenance?: boolean
  recurrence?: 'none' | 'weekly'
  weekdays?: number[]
  daily_start?: string
  daily_end?: string
  time_zone?: string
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
/** The test message as it would read in a language, without sending it. */
export function getChannelPreview(lang: string, signal?: AbortSignal): Promise<{ lang: string; title: string; body: string }> {
  return apiGet('/channel-preview', { params: lang ? { lang } : {}, ...(signal ? { signal } : {}) })
}

export function testChannel(id: number): Promise<{ sent: boolean }> {
  return apiPost<{ sent: boolean }>(`/channels/${id}/test`, {})
}

export function getDeliveries(signal?: AbortSignal): Promise<{ deliveries: DeliveryReceipt[] | null }> {
  return apiGet<{ deliveries: DeliveryReceipt[] | null }>('/notifications', signal ? { signal } : {})
}

/** Routes alerts to channels by what they are, on top of each rule's own
 *  channels. Every list is a filter; an empty one matches anything. */
export interface AlertPolicy {
  id: number
  name: string
  enabled: boolean
  severities: Severity[] | null
  /** Glob patterns: `checkout`, `pay*`. */
  services: string[] | null
  environments: string[] | null
  kinds: RuleKind[] | null
  channel_ids: number[] | null
}

export type AlertPolicyInput = Omit<AlertPolicy, 'id'>

export function getPolicies(signal?: AbortSignal): Promise<{ policies: AlertPolicy[] | null }> {
  return apiGet<{ policies: AlertPolicy[] | null }>('/alert-policies', signal ? { signal } : {})
}

export function savePolicy(id: number | null, input: AlertPolicyInput): Promise<AlertPolicy> {
  return id === null ? apiPost<AlertPolicy>('/alert-policies', input) : apiPut<AlertPolicy>(`/alert-policies/${id}`, input)
}

export function deletePolicy(id: number): Promise<void> {
  return apiDelete<void>(`/alert-policies/${id}`)
}

/** A URL SIRIUS asks on a schedule, whether or not real traffic arrives. */
export interface SyntheticCheck {
  id: number
  name: string
  url: string
  method: 'GET' | 'HEAD'
  /** The one status that passes; 0 accepts any 2xx or 3xx. */
  expect_status: number
  contains: string
  interval_seconds: number
  timeout_ms: number
  enabled: boolean
  service: string
  environment: string
}

export interface SyntheticSummary {
  runs: number
  failures: number
  avg_ms: number
  last_at: string
  last_ok: boolean
  last_status?: number
  last_error?: string
  /** When the server's certificate stops being valid; absent over plain http. */
  cert_expires_at?: string
}

export interface SyntheticResult {
  check_id: number
  at: string
  ok: boolean
  status?: number
  duration_ms: number
  error?: string
  cert_expires_at?: string
}

export type SyntheticCheckInput = Omit<SyntheticCheck, 'id'>

export function getSyntheticChecks(
  signal?: AbortSignal,
): Promise<{ checks: (SyntheticCheck & { last_24h: SyntheticSummary | null })[] | null }> {
  return apiGet('/synthetic-checks', signal ? { signal } : {})
}

export function saveSyntheticCheck(id: number | null, input: SyntheticCheckInput): Promise<SyntheticCheck> {
  return id === null
    ? apiPost<SyntheticCheck>('/synthetic-checks', input)
    : apiPut<SyntheticCheck>(`/synthetic-checks/${id}`, input)
}

export function deleteSyntheticCheck(id: number): Promise<void> {
  return apiDelete<void>(`/synthetic-checks/${id}`)
}

/** A check's recorded runs, newest first; the API returns at most 1000. */
export function getSyntheticResults(id: number, limit: number, signal?: AbortSignal): Promise<{ results: SyntheticResult[] | null }> {
  return apiGet<{ results: SyntheticResult[] | null }>(`/synthetic-checks/${id}/results`, {
    params: { limit: String(limit) },
    ...(signal ? { signal } : {}),
  })
}

/** Runs the check now and records it like a scheduled run. */
export function runSyntheticCheck(id: number): Promise<SyntheticResult> {
  return apiPost<SyntheticResult>(`/synthetic-checks/${id}/run`, {})
}
