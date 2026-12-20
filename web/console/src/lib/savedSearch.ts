import type { SavedSearch } from './api'

/*
 * What a saved search keeps of the address: every filter, and a relative
 * window ("1h") if one was chosen, but not an absolute one — "checkout errors"
 * saved at 14:00 should open on the last hour tomorrow, not on yesterday's.
 */

/** The query string to save from `location.search`, without its "?". */
export function savedQuery(search: string): string {
  const params = new URLSearchParams(search)
  if (params.has('from') || params.has('to')) {
    params.delete('from')
    params.delete('to')
    params.delete('range')
  }
  return params.toString()
}

/** The list with `entry` in it: a search of the same name on the same page
 *  is replaced, so saving again is how one is updated. Newest last. */
export function withSaved(list: readonly SavedSearch[], entry: SavedSearch): SavedSearch[] {
  return [...list.filter((s) => !(s.path === entry.path && s.name === entry.name)), entry]
}

export function savedHref(entry: SavedSearch): string {
  return entry.query ? `${entry.path}?${entry.query}` : entry.path
}
