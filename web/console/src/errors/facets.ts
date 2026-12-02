import type { ErrorClass } from '../lib/api'

/*
 * What an errors row is, read off what it recorded: the chips that filter the
 * list, the side of the call it was on, and whether it is still happening.
 * Nothing here is inferred: a row is a 5xx only if a span recorded a 5xx.
 */

export type Facet = 'exception' | '5xx' | '4xx' | 'log'

export const FACETS: readonly Facet[] = ['exception', '5xx', '4xx', 'log']

export function hasFacet(row: ErrorClass, facet: Facet): boolean {
  const codes = row.http_statuses ?? []
  switch (facet) {
    case 'log':
      return row.source === 'log'
    case 'exception':
      return row.source !== 'log' && Boolean(row.type)
    case '5xx':
      return codes.some((code) => code >= 500)
    case '4xx':
      return codes.some((code) => code >= 400 && code < 500)
  }
}

/** Which side of the work the row was recorded on, as a key of `errx.kind.*`. */
export function sideOf(row: Pick<ErrorClass, 'source' | 'kind'>): string {
  if (row.source === 'log') return 'log'
  switch (row.kind) {
    case 'server':
    case 'client':
    case 'producer':
    case 'consumer':
      return row.kind
    default:
      return 'internal'
  }
}

/** The worst HTTP status a row recorded, or 0. */
export function worstStatus(row: Pick<ErrorClass, 'http_statuses'>): number {
  const codes = row.http_statuses ?? []
  return codes.length > 0 ? Math.max(...codes) : 0
}

/** The address a row was about: the URL its span recorded, else the address a
 *  client span called. Empty when it recorded neither. */
export function addressOf(row: Pick<ErrorClass, 'url' | 'target'>): string {
  return row.url || row.target || ''
}

/** Whether the row happened in the newest slice of its trend: it is still
 *  going on now, not only at some point in the window. */
export function isLive(row: Pick<ErrorClass, 'trend'>): boolean {
  const trend = row.trend ?? []
  return trend.length > 0 && (trend[trend.length - 1] ?? 0) > 0
}

/** The rows' trends added slice by slice. Rows without one add nothing. */
export function sumTrends(rows: readonly Pick<ErrorClass, 'trend'>[]): number[] {
  const width = Math.max(0, ...rows.map((row) => row.trend?.length ?? 0))
  const out = new Array<number>(width).fill(0)
  for (const row of rows) (row.trend ?? []).forEach((n, i) => (out[i] = (out[i] ?? 0) + n))
  return out
}

/** A transaction as read: its name, with the root's path when the name is
 *  the method alone (`GET` → `GET /orders`). */
export function transactionLabel(tx: { name: string; path?: string }): string {
  return tx.path && !tx.name.includes('/') ? `${tx.name} ${tx.path}` : tx.name
}

/** A row's identity in the list. */
export function errorKey(row: Pick<ErrorClass, 'service' | 'operation' | 'type' | 'message' | 'source'>): string {
  return `${row.source ?? ''}|${row.service}|${row.operation}|${row.type ?? ''}|${row.message ?? ''}`
}

/** The class an HTTP status is drawn with: red for 5xx, amber for 4xx. */
export function statusClass(code: number): string {
  return code >= 500 ? 'errx-code is-5xx' : code >= 400 ? 'errx-code is-4xx' : 'errx-code'
}
