import type { AuditEntry } from '../../lib/api'
import { zonedDay } from '../../lib/clock'

/*
 * The audit list as somebody reads it: what kind of change each row was,
 * which day it belongs to, and the same rows as a CSV for a ticket or an
 * auditor's spreadsheet.
 *
 * Actions are "METHOD /api/v1/path" from the middleware, or a word for the
 * security events handlers record themselves (a login, a lockout).
 */

export type ActionKind = 'signin' | 'create' | 'change' | 'delete' | 'other'

/** The server-side filter each kind asks for: part of the action. The page
 *  narrows again by actionKind, since "POST " also matches a sign-in. */
export const KIND_FILTER: Record<ActionKind, string> = {
  signin: '/auth/',
  create: 'POST ',
  change: '',
  delete: 'DELETE ',
  other: '',
}

export function actionKind(action: string): ActionKind {
  if (action.includes('/api/v1/auth/')) return 'signin'
  if (action.startsWith('POST ')) return 'create'
  if (action.startsWith('PUT ') || action.startsWith('PATCH ')) return 'change'
  if (action.startsWith('DELETE ')) return 'delete'
  return 'other'
}

/** The path without the method and the /api/v1 everyone shares. */
export function actionPath(action: string): string {
  const space = action.indexOf(' ')
  const path = space > 0 ? action.slice(space + 1) : action
  return path.replace(/^\/api\/v1\//, '/')
}

export interface DayGroup {
  key: string
  first: Date
  entries: AuditEntry[]
}

/** Consecutive rows of the same calendar day (newest first, as listed). */
export function groupByDay(entries: readonly AuditEntry[]): DayGroup[] {
  const groups: DayGroup[] = []
  for (const entry of entries) {
    const at = new Date(entry.occurred_at)
    const day = zonedDay(at)
    const key = `${day.year}-${day.month}-${day.day}`
    const last = groups.at(-1)
    if (last?.key === key) last.entries.push(entry)
    else groups.push({ key, first: at, entries: [entry] })
  }
  return groups
}

function cell(value: unknown): string {
  const text = value === undefined || value === null ? '' : typeof value === 'object' ? JSON.stringify(value) : String(value)
  // Quoted when it has to be (RFC 4180); a leading =, +, - or @ is prefixed
  // so a spreadsheet does not run a cell somebody typed as a formula.
  const safe = /^[=+\-@]/.test(text) ? `'${text}` : text
  return /[",\n\r]/.test(safe) ? `"${safe.replace(/"/g, '""')}"` : safe
}

export function auditCSV(entries: readonly AuditEntry[]): string {
  const header = ['occurred_at', 'actor', 'action', 'target_kind', 'target_id', 'status_code', 'ip', 'user_agent', 'metadata']
  const rows = entries.map((entry) =>
    [entry.occurred_at, entry.actor, entry.action, entry.target_kind, entry.target_id, entry.status_code, entry.ip, entry.user_agent, entry.metadata].map(cell).join(','),
  )
  return [header.join(','), ...rows].join('\r\n') + '\r\n'
}
