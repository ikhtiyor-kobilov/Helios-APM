/*
 * The pages this browser opened last, for the command palette's first
 * group: during an incident the page to go back to is usually one of the
 * last four.
 *
 * Kept per browser in localStorage, which can be missing or refuse (a private
 * window); the palette then has no recent group, and nothing else changes.
 * Only the path and the label are kept — never the query string, which can
 * carry a search somebody typed.
 */

export interface RecentPage {
  path: string
  label: string
  literal: boolean
}

const KEY = 'helios.recent'
const KEEP = 6

export function readRecent(): RecentPage[] {
  try {
    const raw = window.localStorage.getItem(KEY)
    const parsed: unknown = raw ? JSON.parse(raw) : []
    return Array.isArray(parsed)
      ? parsed.filter((p): p is RecentPage => typeof p?.path === 'string' && typeof p?.label === 'string').slice(0, KEEP)
      : []
  } catch {
    return []
  }
}

/** Puts a page first, dropping its older visit and anything past the cap. */
export function rememberRecent(page: RecentPage, list: readonly RecentPage[] = readRecent()): RecentPage[] {
  const next = [page, ...list.filter((p) => p.path !== page.path)].slice(0, KEEP)
  try {
    window.localStorage.setItem(KEY, JSON.stringify(next))
  } catch {
    // Remembering is a convenience; the palette works without it.
  }
  return next
}
