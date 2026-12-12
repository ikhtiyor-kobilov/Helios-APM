/*
 * The starred services, as plain list operations.
 *
 * Kept apart from the provider so the rules — order, the cap, what a bad
 * stored value turns into — are tested without rendering anything.
 */

/** Matches auth.MaxWatchlist on the server: past it the save is refused. */
export const MAX_WATCHLIST = 50

const STORAGE_KEY = 'helios.watchlist'

/** Adds the name, or takes it away when it is already there. A new star goes
 *  last: the list reads in the order things were starred, so it does not
 *  reshuffle under somebody who just clicked. */
export function toggled(list: readonly string[], name: string): string[] {
  if (list.includes(name)) return list.filter((item) => item !== name)
  if (list.length >= MAX_WATCHLIST) return [...list]
  return [...list, name]
}

/** What this browser last knew. A signed-in account's server copy replaces it
 *  once read; this is what draws the stars before that answer is in, and all
 *  there is for a console without accounts. */
export function readLocal(storage: Storage | undefined = globalThis.localStorage): string[] {
  try {
    const parsed: unknown = JSON.parse(storage?.getItem(STORAGE_KEY) ?? '[]')
    return Array.isArray(parsed) ? parsed.filter((item): item is string => typeof item === 'string' && item !== '').slice(0, MAX_WATCHLIST) : []
  } catch {
    // A hand-edited or truncated value is an empty list, not a broken console.
    return []
  }
}

export function writeLocal(list: readonly string[], storage: Storage | undefined = globalThis.localStorage) {
  try {
    storage?.setItem(STORAGE_KEY, JSON.stringify(list))
  } catch {
    // Private mode, a full quota: the star still works for this visit.
  }
}
