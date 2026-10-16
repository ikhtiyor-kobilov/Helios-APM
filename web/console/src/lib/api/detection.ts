import { apiDelete, apiGet, apiPost, apiPut } from './client'

/* --- transaction detection -------------------------------------------------- */

/** A rule that takes transactions out of the business-transaction list and out
 *  of what transaction health rules judge. The telemetry is untouched: an
 *  excluded transaction is still stored, and its own page still answers. */
export interface TransactionRule {
  id: number
  /** Empty applies the rule to every service. */
  service: string
  /** Matched against the normalized name; `*` is any run of characters. */
  pattern: string
  note: string
  created_by?: number
  created_at: string
}

export function getTransactionRules(signal?: AbortSignal): Promise<{ rules: TransactionRule[] | null }> {
  return apiGet('/transaction-rules', signal ? { signal } : {})
}

export function createTransactionRule(rule: { service: string; pattern: string; note?: string }): Promise<TransactionRule> {
  return apiPost<TransactionRule>('/transaction-rules', rule)
}

export function deleteTransactionRule(id: number): Promise<void> {
  return apiDelete<void>(`/transaction-rules/${id}`)
}

/* --- static thresholds ----------------------------------------------------- */

/** Slow, very slow and stall thresholds an operator set for one transaction,
 *  in place of the multiples of its baseline. */
export interface TransactionThresholds {
  service: string
  name: string
  slow_ms: number
  very_slow_ms: number
  stalled_ms: number
  updated_at?: string
}

export function setTransactionThresholds(thresholds: Omit<TransactionThresholds, 'updated_at'>): Promise<TransactionThresholds> {
  return apiPut<TransactionThresholds>('/transaction-thresholds', thresholds)
}

export function deleteTransactionThresholds(service: string, name: string): Promise<void> {
  const query = new URLSearchParams({ service, name })
  return apiDelete<void>(`/transaction-thresholds?${query.toString()}`)
}

/* --- error detection ------------------------------------------------------- */

/** A failure that is not an error: an HTTP status or class, or an exception
 *  type. The collector applies it to spans as they arrive — the matching ones
 *  are stored as not failed, marked with the rule's id — so it works forward
 *  only; what is already stored keeps its status. */
export interface ErrorRule {
  id: number
  /** Empty applies the rule to every service. */
  service: string
  kind: ErrorRuleKind
  /** `404` or `4xx` for a status; an exception type, `*` for any run of
   *  characters, for an exception. */
  match: string
  note: string
  created_by?: number
  created_at: string
}

export type ErrorRuleKind = 'http_status' | 'exception'

export function getErrorRules(signal?: AbortSignal): Promise<{ rules: ErrorRule[] | null }> {
  return apiGet('/error-rules', signal ? { signal } : {})
}

export function createErrorRule(rule: { service: string; kind: ErrorRuleKind; match: string; note?: string }): Promise<ErrorRule> {
  return apiPost<ErrorRule>('/error-rules', rule)
}

export function deleteErrorRule(id: number): Promise<void> {
  return apiDelete<void>(`/error-rules/${id}`)
}

/* --- diagnostic sessions --------------------------------------------------- */

/** Every trace of one transaction, kept by the tail sampler until `ends_at`
 *  whatever its budget says. */
export interface DiagnosticSession {
  id: number
  service: string
  /** The normalized name the transaction list shows. */
  transaction: string
  note: string
  starts_at: string
  ends_at: string
  created_by?: number
}

/** `sampling` is false when the collector keeps every trace anyway, and a
 *  session would change nothing. */
export function getDiagnosticSessions(signal?: AbortSignal): Promise<{ sessions: DiagnosticSession[] | null; sampling: boolean }> {
  return apiGet('/diagnostic-sessions', signal ? { signal } : {})
}

export function startDiagnosticSession(session: { service: string; transaction: string; minutes: number }): Promise<DiagnosticSession> {
  return apiPost<DiagnosticSession>('/diagnostic-sessions', session)
}

export function stopDiagnosticSession(id: number): Promise<void> {
  return apiDelete<void>(`/diagnostic-sessions/${id}`)
}
