import { useCallback, useEffect, useRef, useState } from 'react'
import { useSearchParams } from 'react-router'

import { useT } from '../i18n/I18nProvider'
import { isPageParam, usePage } from './Pager'
import type { Page } from './Pager'

/*
 * The name filter every estate-sized list shares.
 *
 * One URL parameter, `q`, for the services list, the map, the applications
 * and the databases: a thousand services is a list nobody scrolls, and a
 * filter typed on one page carries to the next with the rest of the query
 * (window, environment), so "payments" on the map is still "payments" on the
 * service list. Replaced rather than pushed, so typing does not fill the
 * history with one entry per key. A new filter is a new list, so it starts on
 * its first page: every page parameter is dropped with the old query.
 */

export function useNameQuery(): [string, (value: string) => void] {
  const [params, setParams] = useSearchParams()
  const query = params.get('q') ?? ''
  const setQuery = useCallback(
    (value: string) =>
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (value) next.set('q', value)
          else next.delete('q')
          for (const key of [...next.keys()]) if (isPageParam(key)) next.delete(key)
          return next
        },
        { replace: true },
      ),
    [setParams],
  )
  return [query, setQuery]
}

/** Case-insensitive substring match on any of a row's names. A name the API left
 *  out matches nothing: a filter must not be what takes the page down. */
export function matchesName(query: string, ...names: readonly (string | null | undefined)[]): boolean {
  const needle = query.trim().toLowerCase()
  if (!needle) return true
  return names.some((name) => name?.toLowerCase().includes(needle))
}

/** A list narrowed by the name filter and cut to the page in the URL: what
 *  every list drawn without DataTable needs, in the one order that is right —
 *  the page is counted after the filter, so "1–25 of 3" cannot happen. */
export function useFilteredPage<T>(
  rows: readonly T[],
  namesOf: (row: T) => readonly (string | undefined)[],
  size: number,
  param?: string,
): { query: string; filtered: T[]; shown: T[]; page: Page } {
  const [query] = useNameQuery()
  const filtered = rows.filter((row) => matchesName(query, ...namesOf(row)))
  const page = usePage(filtered.length, size, param)
  return { query, filtered, shown: filtered.slice(page.start, page.end), page }
}

export function NameSearch({ label, className = 'name-search' }: { label?: string; className?: string }) {
  const t = useT()
  const [query, setQuery] = useNameQuery()
  const text = label ?? t('list.filter.search')
  const input = useRef<HTMLInputElement>(null)

  /*
   * What is typed is the input's own, and the URL follows it.
   *
   * The router applies a change of URL in a transition, so behind a list of any
   * size the URL arrives after the next key has already been pressed. An input
   * reading its value straight from the URL was put back to the old value between
   * keys, and "traefik" typed at speed came out as "k".
   */
  const [typed, setTyped] = useState(query)
  const sent = useRef<string[]>([])
  useEffect(() => {
    const own = sent.current.indexOf(query)
    if (own >= 0 && document.activeElement === input.current) {
      sent.current = sent.current.slice(own + 1)
      return
    }
    // Back, a link, a saved view: the URL moved and this was not typing.
    sent.current = []
    setTyped(query)
  }, [query])

  // `/` goes to the filter from anywhere on the page, as in most tools with a
  // list worth filtering — but never while typing somewhere else.
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== '/' || event.metaKey || event.ctrlKey || event.altKey) return
      const target = event.target
      if (target instanceof Element && target.closest('input, textarea, select, [contenteditable="true"], [role="combobox"], [role="dialog"]')) return
      event.preventDefault()
      input.current?.focus()
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])

  return (
    <input
      ref={input}
      type="search"
      className={className}
      value={typed}
      placeholder={text}
      aria-label={text}
      onChange={(event) => {
        const value = event.target.value
        setTyped(value)
        sent.current.push(value)
        setQuery(value)
      }}
    />
  )
}
