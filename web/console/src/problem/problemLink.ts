import type { ErrorClass } from '../lib/api'
import { ABSOLUTE_RANGE_ID } from '../lib/timeRange'

/** The address of one error's problem card. */
export function problemHref(row: Pick<ErrorClass, 'service' | 'operation' | 'type' | 'message'>, search: string): { pathname: string; search: string } {
  const next = new URLSearchParams(search)
  next.delete('w')
  next.set('service', row.service)
  next.set('operation', row.operation)
  next.set('type', row.type ?? '')
  next.set('message', row.message ?? '')
  return { pathname: '/problem', search: `?${next.toString()}` }
}

/** The widest window the API answers, and the margin before a failure's
 *  moment that a card opened from it starts at. */
const MAX_WINDOW_MS = 7 * 24 * 60 * 60 * 1000
const BEFORE_MS = 5 * 60 * 1000

/**
 * The query a card opened from one failure is read with. The page's own window
 * when the failure is inside it; otherwise from just before the failure to now,
 * so the card counts the failure it was opened from instead of saying it is
 * gone. No application filter: a trace crosses applications.
 */
export function failureSearch(search: string, at: string, windowFrom: string, now: number): string {
  const next = new URLSearchParams(search)
  next.delete('app')
  const when = Date.parse(at)
  if (Number.isFinite(when) && when < Date.parse(windowFrom)) {
    const from = Math.max(when - BEFORE_MS, now - MAX_WINDOW_MS)
    next.set('range', ABSOLUTE_RANGE_ID)
    next.set('from', new Date(from).toISOString())
    next.set('to', new Date(now).toISOString())
  }
  return `?${next.toString()}`
}

/** What a problem card is addressed by. */
export interface ProblemAddress {
  service: string
  operation: string
  type: string
  message: string
}

/**
 * The errors row a card shows. A row is matched by its whole key, or, for a
 * client span the errors page folded into its server span's row (the same
 * failure, recorded twice), by the operation listed in that row's also_on.
 */
export function findProblemRow(rows: ErrorClass[], at: ProblemAddress): ErrorClass | undefined {
  const same = (c: ErrorClass) => c.service === at.service && (c.type ?? '') === at.type && (c.message ?? '') === at.message
  return rows.find((c) => same(c) && c.operation === at.operation) ?? rows.find((c) => same(c) && (c.also_on ?? []).includes(at.operation))
}

/** An all-zero id is a failure the store kept no trace for: sampled away, or
 *  aged out. A link to it would be a link to a 404. */
export function hasTrace(row: Pick<ErrorClass, 'sample_trace'>): boolean {
  return !!row.sample_trace && !/^0+$/.test(row.sample_trace)
}
