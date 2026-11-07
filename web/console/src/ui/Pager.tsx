import { useCallback } from 'react'
import { useSearchParams } from 'react-router'

import { useT } from '../i18n/I18nProvider'
import './Pager.css'

/*
 * Numbered pages for a list of cards.
 *
 * DataTable grows a table with "show more", which suits rows read top to
 * bottom; a grid of application cards is read as a screenful, and the reader
 * coming back from one application wants the same screenful, not the first
 * twelve again. So the page lives in the URL, beside the window and the
 * filter: back from /applications/shop lands on the page shop was on, and a
 * page link can be pasted into an incident channel.
 *
 * Page one carries no parameter, so a list's own URL stays unchanged until the
 * reader moves. A page past the end (the estate shrank, or a filter narrowed
 * it) is read as the last page rather than an empty one. Any change to the
 * name filter drops every page parameter — see useNameQuery — because page
 * three of a different list is nobody's page three.
 */

/** Page parameters are `page` or `page-<list>`; useNameQuery clears them all. */
export function isPageParam(key: string): boolean {
  return key === 'page' || key.startsWith('page-')
}

/** A query string without its page parameters: what a link to another list
 *  carries. Page three of this list is nobody's page three of that one. */
export function withoutPages(search: string): string {
  const next = new URLSearchParams(search)
  for (const key of [...next.keys()]) if (isPageParam(key)) next.delete(key)
  // Leaving a page leaves the windows open over it.
  next.delete('w')
  const out = next.toString()
  return out ? `?${out}` : ''
}

export interface Page {
  /** 1-based, already clamped to [1, pages]. */
  current: number
  pages: number
  total: number
  /** Slice bounds into the full list. */
  start: number
  end: number
  go: (page: number) => void
}

export function usePage(total: number, size: number, param = 'page'): Page {
  const [params, setParams] = useSearchParams()
  const pages = Math.max(1, Math.ceil(total / size))
  const asked = Number.parseInt(params.get(param) ?? '1', 10)
  const current = Math.min(pages, Math.max(1, Number.isFinite(asked) ? asked : 1))
  const go = useCallback(
    (page: number) =>
      setParams((previous) => {
        const next = new URLSearchParams(previous)
        if (page > 1) next.set(param, String(page))
        else next.delete(param)
        return next
      }),
    [setParams, param],
  )
  const start = (current - 1) * size
  return { current, pages, total, start, end: Math.min(total, start + size), go }
}

/**
 * The page numbers to draw: always the first, the last, and the current
 * page's neighbours; `null` is an ellipsis. A gap of exactly one page shows
 * that page instead — an ellipsis standing for one number is wider than it.
 */
export function pageNumbers(current: number, pages: number): (number | null)[] {
  if (pages <= 7) return Array.from({ length: pages }, (_, i) => i + 1)
  const kept = [...new Set([1, current - 1, current, current + 1, pages])]
    .filter((n) => n >= 1 && n <= pages)
    .sort((a, b) => a - b)
  const out: (number | null)[] = []
  for (const n of kept) {
    const last = out[out.length - 1]
    if (typeof last === 'number' && n - last === 2) out.push(last + 1)
    else if (typeof last === 'number' && n - last > 2) out.push(null)
    out.push(n)
  }
  return out
}

export function Pager({ page, label }: { page: Page; label?: string }) {
  const t = useT()
  if (page.pages <= 1) return null
  return (
    <nav className="pager" aria-label={label ?? t('pager.label')}>
      <span className="cell-sub pager-range">
        {t('pager.range', { from: page.start + 1, to: page.end, total: page.total })}
      </span>
      <button
        type="button"
        className="button"
        aria-label={t('pager.previous')}
        disabled={page.current === 1}
        onClick={() => page.go(page.current - 1)}
      >
        ‹
      </button>
      {pageNumbers(page.current, page.pages).map((n, i) =>
        n === null ? (
          <span key={`gap-${i}`} className="pager-gap" aria-hidden="true">
            …
          </span>
        ) : (
          <button
            key={n}
            type="button"
            className="button pager-number"
            aria-label={t('pager.page', { page: n })}
            aria-current={n === page.current ? 'page' : undefined}
            onClick={() => page.go(n)}
          >
            {n}
          </button>
        ),
      )}
      <button
        type="button"
        className="button"
        aria-label={t('pager.next')}
        disabled={page.current === page.pages}
        onClick={() => page.go(page.current + 1)}
      >
        ›
      </button>
    </nav>
  )
}
