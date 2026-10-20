import type { BusinessTransaction } from '../lib/api'
import { matchesName } from '../ui/NameSearch'

/*
 * What the business transaction list narrows by.
 *
 * Each filter reads a number the API already graded rather than a threshold
 * of its own: "slow" is a call the request grading called slow, very slow or
 * stalled, and "regressed" is a reason the transaction status rules gave. A
 * filter that re-derived either would be a second opinion that disagrees with
 * the row it is filtering.
 */

export type TxProblem = 'failed' | 'slow' | 'regressed'

export const TX_PROBLEMS: TxProblem[] = ['failed', 'slow', 'regressed']

export interface TxFilter {
  query?: string
  problem?: string
  entry?: string
  method?: string
}

// The verbs a normalized HTTP name can start with, in the order they are
// offered. Anything else (an RPC method, a job name) has no verb to filter by.
const METHODS = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS']

export function methodOf(name: string): string {
  const first = name.split(' ', 1)[0] ?? ''
  return METHODS.includes(first) ? first : ''
}

export function methodsOf(rows: readonly BusinessTransaction[]): string[] {
  const present = new Set(rows.map((tx) => methodOf(tx.name)))
  return METHODS.filter((method) => present.has(method))
}

function hasProblem(tx: BusinessTransaction, problem: string): boolean {
  switch (problem) {
    case 'failed':
      return tx.errors > 0
    case 'slow': {
      const h = tx.health
      return !!h && h.slow + h.very_slow + h.stalled > 0
    }
    case 'regressed':
      return (tx.status?.reasons ?? []).some((r) => r.code === 'latency_regression' || r.code === 'error_regression')
    default:
      return true
  }
}

export function filterTransactions(rows: readonly BusinessTransaction[], filter: TxFilter): BusinessTransaction[] {
  return rows.filter(
    (tx) =>
      (!filter.entry || tx.service === filter.entry) &&
      (!filter.method || methodOf(tx.name) === filter.method) &&
      (!filter.problem || hasProblem(tx, filter.problem)) &&
      matchesName(filter.query ?? '', tx.name, tx.service),
  )
}
