/*
 * The command palette's matching, kept away from React so the ranking can be
 * argued with in a test.
 *
 * Ranking is deliberate and small: a prefix beats a word start, a word start
 * beats a substring, and nothing else is scored. Fuzzy subsequence matching —
 * "chkt" finding "checkout" — looks clever in a screenshot and puts the wrong
 * service first at three in the morning, which is the only hour this control
 * matters.
 */

export type PaletteGroup = 'recent' | 'pages' | 'settings' | 'services' | 'actions'

export interface PaletteItem {
  id: string
  group: PaletteGroup
  label: string
  /** Extra words the item can be found by without showing them: the route
   *  path, an alias, the term a page is about. */
  keywords?: string[]
  to?: string
  action?: () => void
}

export interface RankedItem extends PaletteItem {
  score: number
}

const PREFIX = 3
const WORD_START = 2
const SUBSTRING = 1

function scoreText(text: string, query: string): number {
  const haystack = text.toLowerCase()
  if (haystack.startsWith(query)) return PREFIX
  if (new RegExp(`\\b${escape(query)}`).test(haystack)) return WORD_START
  return haystack.includes(query) ? SUBSTRING : 0
}

function escape(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

/*
 * An empty query returns everything, in the order the caller supplied.
 *
 * That order is meaningful — pages first, then the services this window
 * actually saw — and re-sorting it by an empty score would shuffle a list the
 * user has just learned the shape of.
 */
export function rankPalette(items: readonly PaletteItem[], query: string): RankedItem[] {
  const needle = query.trim().toLowerCase()
  if (!needle) return items.map((item) => ({ ...item, score: 0 }))

  const ranked: RankedItem[] = []
  for (const item of items) {
    let score = scoreText(item.label, needle)
    for (const keyword of item.keywords ?? []) {
      // A keyword match is worth less than a label match at the same strength,
      // so "logs" finds the Logs page before a service that merely mentions it.
      score = Math.max(score, scoreText(keyword, needle) - 0.5)
    }
    if (score > 0) ranked.push({ ...item, score })
  }
  // Equal strength is broken by length: among two prefix matches for "log",
  // "Logs" is a closer answer than "log-shipper", because the query covers
  // more of it. Length before alphabet, alphabet only to keep the order stable.
  return ranked.sort(
    (a, b) => b.score - a.score || a.label.length - b.label.length || a.label.localeCompare(b.label),
  )
}

/** Groups ranked results while keeping their order inside each group. */
export function groupPalette(items: readonly RankedItem[]): { group: PaletteGroup; items: RankedItem[] }[] {
  const order: PaletteGroup[] = ['recent', 'pages', 'services', 'settings', 'actions']
  return order
    .map((group) => ({ group, items: items.filter((item) => item.group === group) }))
    .filter((section) => section.items.length > 0)
}

/** Moves the highlight, wrapping at both ends: a list that stops at the bottom
 *  makes the last item harder to reach than the first for no reason. */
export function moveHighlight(current: number, delta: number, length: number): number {
  if (length === 0) return 0
  return (current + delta + length) % length
}
