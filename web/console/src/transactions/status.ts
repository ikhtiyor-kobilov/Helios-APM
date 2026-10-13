import type { BusinessTransaction, TransactionLevel, TransactionReason } from '../lib/api'
import type { Health } from '../lib/health'
import { formatPercent } from '../lib/format'

/*
 * A transaction's verdict, as the console draws and says it.
 *
 * The API decides — the rules and their thresholds live in one place, beside
 * the numbers they read — and this file only turns the verdict into a colour,
 * a rank and a sentence. A console that re-derived "critical" from the error
 * rate would be a second opinion that disagrees with the first the moment a
 * threshold moves.
 */

export const TX_LEVELS: TransactionLevel[] = ['critical', 'warning', 'normal', 'unknown']

export const TX_LEVEL_RANK: Record<TransactionLevel, number> = {
  critical: 3,
  warning: 2,
  normal: 1,
  unknown: 0,
}

/** The health hue each verdict borrows, so a red row here and a red node on
 *  the map are the same red. */
export const TX_LEVEL_HEALTH: Record<TransactionLevel, Health> = {
  critical: 'critical',
  warning: 'warn',
  normal: 'ok',
  unknown: 'idle',
}

export function levelOf(tx: Pick<BusinessTransaction, 'status'>): TransactionLevel {
  return tx.status?.level ?? 'unknown'
}

/** Worst first, then busiest: the order a list is read in during an incident. */
export function byVerdict(a: BusinessTransaction, b: BusinessTransaction): number {
  return TX_LEVEL_RANK[levelOf(b)] - TX_LEVEL_RANK[levelOf(a)] || b.calls - a.calls
}

/** The values a reason's sentence is written with. Shares read as percentages,
 *  regressions as multiples, and the low-traffic rule as a count of calls. */
export function reasonParams(reason: TransactionReason): Record<string, string> {
  switch (reason.code) {
    case 'latency_regression':
    case 'error_regression':
      return { value: `${reason.value.toFixed(1)}×`, threshold: `${reason.threshold.toFixed(0)}×` }
    case 'low_traffic':
      return { value: String(reason.value), threshold: String(reason.threshold) }
    default:
      return { value: formatPercent(reason.value), threshold: formatPercent(reason.threshold) }
  }
}

/** The key of a transaction, as the map and this page both carry it. */
export function txKey(tx: Pick<BusinessTransaction, 'service' | 'name'>): string {
  return `${tx.service}|${tx.name}`
}

/** The backends page with one backend open. The page keeps its selection in
 *  the query rather than the path, beside the window. */
export function backendHref(name: string, search = ''): { pathname: string; search: string } {
  const params = new URLSearchParams(search)
  params.set('backend', name)
  return { pathname: '/databases', search: `?${params.toString()}` }
}

/** The page a transaction is opened on. Query parameters rather than path
 *  segments: a transaction's name is a path itself, with slashes and braces. */
export function txHref(tx: Pick<BusinessTransaction, 'service' | 'name'>, search = ''): string {
  const params = new URLSearchParams(search)
  params.set('service', tx.service)
  params.set('name', tx.name)
  return `/transactions/view?${params.toString()}`
}
