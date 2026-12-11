import { useSyncExternalStore } from 'react'

/*
 * The moment the pointer is over on one chart, shared with every other chart
 * on the page, so "did errors rise when latency did?" is read straight down
 * the page instead of by eye. It is a time, not a bucket index: two charts on
 * one page can bucket the same window differently.
 */

export interface Cursor {
  /** Epoch milliseconds of the hovered bucket. */
  at: number
  /** The chart the pointer is over: it draws the tooltip, the rest only echo. */
  owner: string
}

let current: Cursor | null = null
const listeners = new Set<() => void>()

function publish(next: Cursor | null) {
  if (next?.at === current?.at && next?.owner === current?.owner) return
  current = next
  listeners.forEach((listener) => listener())
}

export function setCursor(at: number, owner: string) {
  publish({ at, owner })
}

/** Lets go only of a cursor this chart set: another may have taken it since. */
export function clearCursor(owner: string) {
  if (current?.owner === owner) publish(null)
}

function subscribe(listener: () => void) {
  listeners.add(listener)
  return () => listeners.delete(listener)
}

export function useCursor(): Cursor | null {
  return useSyncExternalStore(subscribe, () => current)
}

/** The bucket that holds `at`, or null when it falls outside this window. */
export function bucketAt(timestamps: readonly string[], at: number): number | null {
  const count = timestamps.length
  if (count === 0) return null
  const first = Date.parse(timestamps[0]!)
  const last = Date.parse(timestamps[count - 1]!)
  const step = count > 1 ? (last - first) / (count - 1) : 60_000
  if (at < first || at >= last + step) return null
  // Bucket starts ascend: the last one at or before `at` holds it.
  let index = 0
  while (index + 1 < count && Date.parse(timestamps[index + 1]!) <= at) index++
  return index
}
