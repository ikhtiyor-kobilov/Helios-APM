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
