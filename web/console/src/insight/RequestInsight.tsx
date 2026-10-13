import { createContext, useCallback, useContext, useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { useSearchParams } from 'react-router'

import { getRequestSummary, requestParams } from '../lib/api'
import type { RequestCategory, RequestScope, RequestSummary } from '../lib/api'
import { shiftRange } from '../lib/timeRange'
import { useResource } from '../hooks/useResource'
import type { Resource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { RequestDrawer } from './RequestDrawer'
import './insight.css'

/*
 * One set of requests, and every view of it kept in step.
 *
 * The scorecard, the charts, the problem list and the drawer of requests all
 * describe the same requests — one service's, one application's, the whole
 * system's — over the same window. They read one summary through this
 * provider rather than each fetching its own, so a number on the scorecard
 * and the bar under it cannot disagree, and a click anywhere opens the one
 * drawer with the requests behind it.
 *
 * The comparison (none, the window before, the same window yesterday or last
 * week) is a query parameter, so the line a reader compared against survives
 * a pasted link like the window does.
 */

export type Compare = 'none' | 'previous' | 'day' | 'week'

export const COMPARES: readonly Compare[] = ['previous', 'day', 'week', 'none']

export interface Drill {
  category: RequestCategory | ''
  /** A bucket picked off a chart; absent is the whole window. */
  from?: string
  to?: string
}

interface InsightValue {
  scope: RequestScope
  summary: Resource<RequestSummary>
  /** The same summary over the comparison window, or null when off. */
  baseline: Resource<RequestSummary | null>
  compare: Compare
  setCompare: (next: Compare) => void
  /** Seconds per bucket of the summary's series. */
  stepSeconds: number
  drill: Drill | null
  open: (drill: Drill) => void
  close: () => void
}

const InsightContext = createContext<InsightValue | null>(null)

export function useInsight(): InsightValue {
  const value = useContext(InsightContext)
  if (!value) throw new Error('useInsight must be used inside a RequestInsight')
  return value
}

export function compareOffsetSeconds(compare: Compare, windowSeconds: number): number {
  switch (compare) {
    case 'previous':
      return windowSeconds
    case 'day':
      return 86_400
    case 'week':
      return 7 * 86_400
    default:
      return 0
  }
}

/** Go's duration strings as the API returns and takes them, to seconds. */
export function stepSeconds(step: string): number {
  const match = /^(\d+)(s|m|h)$/.exec(step)
  if (!match) return 60
  const n = Number(match[1])
  return match[2] === 'h' ? n * 3600 : match[2] === 'm' ? n * 60 : n
}

export function RequestInsight({
  scope,
  title,
  children,
}: {
  scope: RequestScope
  /** What the drawer's heading names: a service, an application, "all". */
  title: string
  children: ReactNode
}) {
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()
  const [params, setParams] = useSearchParams()
  const [drill, setDrill] = useState<Drill | null>(null)

  const raw = params.get('compare')
  const compare: Compare = raw === 'none' || raw === 'day' || raw === 'week' ? raw : 'previous'
  const setCompare = useCallback(
    (next: Compare) =>
      setParams(
        (previous) => {
          const out = new URLSearchParams(previous)
          if (next === 'previous') out.delete('compare')
          else out.set('compare', next)
          return out
        },
        { replace: true },
      ),
    [setParams],
  )

  // The scope as a string, so a new array with the same members is not a
  // new query.
  const key = `${scope.services?.join(',') ?? ''}|${scope.operation ?? ''}|${scope.entry ? 1 : 0}`

  const summary = useResource<RequestSummary>(
    (signal) => getRequestSummary({ ...resolveWindow(), ...requestParams(scope), step: range.step }, signal),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [key, range.id, env],
    refresh.ms,
  )

  const offset = compareOffsetSeconds(compare, range.seconds)
  const baseline = useResource<RequestSummary | null>(
    (signal) =>
      offset === 0
        ? Promise.resolve(null)
        : getRequestSummary(
            { ...shiftRange(resolveWindow(), offset), ...(env ? { env } : {}), ...requestParams(scope), step: range.step },
            signal,
          ),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [key, range.id, env, offset],
    // The past does not change; there is nothing to poll for.
    0,
  )

  const value = useMemo<InsightValue>(
    () => ({
      scope,
      summary,
      baseline,
      compare,
      setCompare,
      stepSeconds: stepSeconds(range.step),
      drill,
      open: setDrill,
      close: () => setDrill(null),
    }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [key, summary, baseline, compare, setCompare, range.step, drill],
  )

  return (
    <InsightContext.Provider value={value}>
      {children}
      {drill && <RequestDrawer drill={drill} scope={scope} title={title} onClose={() => setDrill(null)} onDrill={setDrill} />}
    </InsightContext.Provider>
  )
}
