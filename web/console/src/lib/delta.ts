import { formatDecimal } from './format'
/*
 * Comparing a window against the one before it.
 *
 * A rollup on its own answers "how is it". The question anyone opens the map
 * with during an incident is "what changed", and that needs both numbers and a
 * rule for turning the pair into something that can be shown in the width of a
 * table cell. The rule lives here rather than in each panel, so p99 and error
 * rate cannot disagree about what counts as a rise.
 */

/** Below this, two windows are the same window. Rollups wobble by a fraction
 *  of a percent between polls, and an arrow on that is noise wearing the
 *  clothes of a signal. */
const NOISE_FLOOR = 0.02

export type Direction = 'up' | 'down' | 'flat'

export interface Change {
  /** now − before, in the metric's own unit. */
  absolute: number
  /** The relative change, or null when there was nothing to be relative to. */
  ratio: number | null
  direction: Direction
}

/**
 * Compares one number against its value in the previous window.
 *
 * `undefined` before — the API omits `previous` rather than sending a zero —
 * returns null: a service that first reported in this window has no history to
 * be worse than, and inventing one would put a "+100%" on every new service.
 */
export function changeOf(now: number, before: number | undefined): Change | null {
  if (before === undefined || !Number.isFinite(now) || !Number.isFinite(before)) return null

  const absolute = now - before
  if (before === 0) {
    // A rise from nothing has no ratio. Reporting it as infinite, or as some
    // large number, would sort a service that went from 0 to 3 calls above
    // every real regression on the screen.
    return { absolute, ratio: null, direction: absolute > 0 ? 'up' : 'flat' }
  }

  const ratio = absolute / before
  return { absolute, ratio, direction: directionOf(ratio) }
}

function directionOf(ratio: number): Direction {
  if (Math.abs(ratio) < NOISE_FLOOR) return 'flat'
  return ratio > 0 ? 'up' : 'down'
}

/** How a metric's units should be compared. A rate against a rate is points;
 *  everything else is a ratio. */
export type ChangeUnit = 'ratio' | 'points'

/**
 * What a change should read as, without deciding in what language.
 *
 * `new` and `flat` are words, and words belong in the catalogue — returning
 * "new" from here would put an untranslatable English string in the middle of
 * three translated panels.
 */
export type RenderedChange =
  | { kind: 'none' }
  | { kind: 'new' }
  | { kind: 'flat' }
  | { kind: 'value'; text: string }

export function formatChange(change: Change | null, unit: ChangeUnit): RenderedChange {
  if (!change) return { kind: 'none' }
  if (change.direction === 'flat') return { kind: 'flat' }
  if (change.ratio === null) return { kind: 'new' }

  if (unit === 'points') {
    const points = change.absolute * 100
    const magnitude = Math.abs(points)
    return { kind: 'value', text: `${sign(points)}${formatDecimal(magnitude, magnitude < 1 ? 2 : 1)} pp` }
  }

  const pct = change.ratio * 100
  const magnitude = Math.abs(pct)
  const rendered = magnitude < 10 ? formatDecimal(magnitude, 1) : Math.round(magnitude).toString()
  return { kind: 'value', text: `${sign(pct)}${rendered}%` }
}

/* A true minus sign rather than a hyphen: these sit in a column of numbers,
   where a hyphen is a shade too short to read as the opposite of a plus. */
function sign(value: number): string {
  return value > 0 ? '+' : '−'
}

/** Which way is bad for a metric. Throughput has no bad way — a service
 *  handling twice the traffic is news, not a fault. */
export type Polarity = 'up-is-bad' | 'down-is-bad' | 'neutral'

export type Verdict = 'bad' | 'good' | 'neutral'

export function worseness(change: Change | null, polarity: Polarity): Verdict {
  if (!change || change.direction === 'flat' || polarity === 'neutral') return 'neutral'
  const bad = polarity === 'up-is-bad' ? 'up' : 'down'
  return change.direction === bad ? 'bad' : 'good'
}
