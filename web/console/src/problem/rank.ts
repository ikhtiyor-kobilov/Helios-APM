import type { ChangeEvent, ErrorClass } from '../lib/api'

/** How long since the last occurrence before it reads as possibly fixed. */
export const QUIET_MS = 5 * 60 * 1000

export interface RankedProblem {
  /** The endpoint it happened on most: where its card opens. */
  row: ErrorClass
  /** Every endpoint the same failure happened on. */
  operations: string[]
  /** How many times, on all of them. */
  occurrences: number
  /** It happened within the last few minutes. */
  live: boolean
  /** Failures elsewhere that are this one again, seen from further up. */
  symptoms: number
  /** This failure and the ones it caused. */
  harm: number
}

function failureKey(service: string, type?: string, message?: string): string {
  return [service, type ?? '', message ?? ''].join('|')
}

/**
 * The problems behind a list of errors, the most harmful first.
 *
 * One failure thrown on three endpoints is one thing to fix, so it is one problem
 * here. A symptom is not a problem of its own: its count goes to the failure that
 * caused it, so fixing the top card removes what is under it too. What is still
 * happening outranks what has stopped, however large the old count.
 */
export function rankProblems(errors: readonly ErrorClass[], now: number): RankedProblem[] {
  const caused = new Map<string, number>()
  const failures = new Map<string, ErrorClass[]>()
  for (const row of errors) {
    if (row.caused_by) {
      const key = failureKey(row.caused_by.service, row.caused_by.type, row.caused_by.message)
      caused.set(key, (caused.get(key) ?? 0) + row.occurrences)
    } else {
      const key = failureKey(row.service, row.type, row.message)
      failures.set(key, [...(failures.get(key) ?? []), row])
    }
  }
  return [...failures.entries()]
    .map(([key, rows]) => {
      const byCount = [...rows].sort((a, b) => b.occurrences - a.occurrences)
      const occurrences = rows.reduce((sum, row) => sum + row.occurrences, 0)
      const symptoms = caused.get(key) ?? 0
      return {
        row: byCount[0]!,
        operations: byCount.map((row) => row.operation),
        occurrences,
        live: rows.some((row) => now - Date.parse(row.last_seen) <= QUIET_MS),
        symptoms,
        harm: occurrences + symptoms,
      }
    })
    .sort((a, b) => Number(b.live) - Number(a.live) || b.harm - a.harm)
}

export interface FixOutcome {
  state: 'held' | 'persisted' | 'watching'
  deploy: ChangeEvent
}

/**
 * Whether the last deploy since this problem began fixed it.
 *
 * "It stopped" says little on its own: traffic may have stopped too. A deploy
 * and the failure's last occurrence on one clock say what was asked: did it come
 * back after that build went out?
 */
export function fixOutcome(row: Pick<ErrorClass, 'first_seen' | 'last_seen'>, changes: readonly ChangeEvent[], now: number): FixOutcome | null {
  const began = Date.parse(row.first_seen)
  const deploy = changes
    .filter((change) => change.kind === 'deploy' && Date.parse(change.occurred_at) > began)
    .sort((a, b) => Date.parse(b.occurred_at) - Date.parse(a.occurred_at))[0]
  if (!deploy) return null
  const at = Date.parse(deploy.occurred_at)
  if (Date.parse(row.last_seen) > at) return { state: 'persisted', deploy }
  return { state: now - at > QUIET_MS ? 'held' : 'watching', deploy }
}
