/*
 * The two windows a deploy is read across: the half hour before it, and as
 * much of the half hour after it as has happened.
 */

export const SIDE_MS = 30 * 60_000

/** Below this the "after" is too short to say anything: a few minutes of a
 *  new build is mostly its warm-up. */
export const MIN_AFTER_MS = 5 * 60_000

export interface DeployWindows {
  before: { from: string; to: string }
  after: { from: string; to: string }
  /** Both, for the chart that spans the deploy. */
  around: { from: string; to: string }
  /** How long the after window is, ms. */
  afterMs: number
  /** False while the after window is shorter than MIN_AFTER_MS. */
  ready: boolean
}

export function deployWindows(occurredAt: string, now: Date = new Date()): DeployWindows {
  const at = Date.parse(occurredAt)
  const end = Math.min(at + SIDE_MS, now.getTime())
  const iso = (ms: number) => new Date(ms).toISOString()
  const afterMs = Math.max(0, end - at)
  return {
    before: { from: iso(at - SIDE_MS), to: iso(at) },
    after: { from: iso(at), to: iso(Math.max(end, at)) },
    around: { from: iso(at - SIDE_MS), to: iso(Math.max(end, at + 60_000)) },
    afterMs,
    ready: afterMs >= MIN_AFTER_MS,
  }
}
