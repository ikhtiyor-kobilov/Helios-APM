import { useCallback } from 'react'
import { useSearchParams } from 'react-router'

import { useT } from '../i18n/I18nProvider'
import { isPageParam } from './Pager'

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

/** Case-insensitive substring match on any of a row's names. */
export function matchesName(query: string, ...names: readonly string[]): boolean {
  const needle = query.trim().toLowerCase()
  if (!needle) return true
  return names.some((name) => name.toLowerCase().includes(needle))
}

export function NameSearch({ label }: { label?: string }) {
  const t = useT()
  const [query, setQuery] = useNameQuery()
  const text = label ?? t('list.filter.search')
  return (
    <input
      type="search"
      className="name-search"
      value={query}
      placeholder={text}
      aria-label={text}
      onChange={(event) => setQuery(event.target.value)}
    />
  )
}
