import { apiDelete, apiGet, apiPost } from './client'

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
