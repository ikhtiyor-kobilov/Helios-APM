import type { LogLine } from '../lib/api'
import { lineKey } from './selection'

/*
 * Live tail, paused.
 *
 * A stream that never stops cannot be read: the line somebody is reading
 * scrolls away under them. Pausing freezes what is shown while the stream
 * keeps arriving underneath, so resuming loses nothing — the button says how
 * many lines are waiting.
 */

/** What to show and how many arrived since the pause. `frozen` is the tail as
 *  it was when paused, null while running. */
export function tailView(tailed: readonly LogLine[], frozen: readonly LogLine[] | null): { shown: readonly LogLine[]; waiting: number } {
  if (frozen === null) return { shown: tailed, waiting: 0 }
  const held = new Set(frozen.map(lineKey))
  return { shown: frozen, waiting: tailed.filter((line) => !held.has(lineKey(line))).length }
}

/** Lines a second over the last `windowMs`, from the arrival of each batch. */
export function tailRate(arrivals: readonly { at: number; count: number }[], now: number, windowMs = 10_000): number {
  const recent = arrivals.filter((arrival) => now - arrival.at <= windowMs)
  return recent.reduce((sum, arrival) => sum + arrival.count, 0) / (windowMs / 1000)
}
