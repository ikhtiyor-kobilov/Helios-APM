import { createContext, useCallback, useContext, useMemo } from 'react'
import type { ReactNode } from 'react'
import { useSearchParams } from 'react-router'

import { getServices, getHealth } from '../lib/api'
import type { ServicesResponse, Health } from '../lib/api'
import { useResource } from '../hooks/useResource'
import type { Resource } from '../hooks/useResource'
import {
  DEFAULT_REFRESH_ID,
  rangeById,
  refreshById,
  resolveRange,
} from '../lib/timeRange'
import type { RangePreset, RefreshOption } from '../lib/timeRange'

/*
 * The window, the environment and the refresh rate live in the URL.
 *
 * That is not a routing nicety: the first thing anyone does with a screen that
 * shows a problem is paste its address into a channel, and a console whose
 * state is in React would send them a link to the default view instead.
 */

interface QueryContextValue {
  range: RangePreset
  env: string
  refresh: RefreshOption
  setRangeId: (id: string) => void
  setEnv: (env: string) => void
  setRefreshId: (id: string) => void

  /** The service rollup, loaded once for the whole shell: the overview table,
   *  the environment picker and the header counts all read the same answer. */
  services: Resource<ServicesResponse>
  environments: string[]
  health: Resource<Health>
}

const QueryContext = createContext<QueryContextValue | null>(null)

export function QueryProvider({ children }: { children: ReactNode }) {
  const [params, setParams] = useSearchParams()

  const range = rangeById(params.get('range'))
  const env = params.get('env') ?? ''
  const refresh = refreshById(params.get('refresh') ?? DEFAULT_REFRESH_ID)

  const setParam = useCallback(
    (key: string, value: string) => {
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (value) next.set(key, value)
          else next.delete(key)
          return next
        },
        { replace: true },
      )
    },
    [setParams],
  )

  const services = useResource<ServicesResponse>(
    (signal) => getServices({ ...resolveRange(range), env }, signal),
    [range.id, env],
    refresh.ms,
  )

  // The build version changes only on deploy, so it is fetched once and never
  // polled.
  const health = useResource<Health>((signal) => getHealth(signal), [])

  const environments = useMemo(() => {
    const seen = new Set<string>()
    for (const service of services.data?.services ?? []) {
      for (const name of service.environments ?? []) if (name) seen.add(name)
    }
    return [...seen].sort()
  }, [services.data])

  const value = useMemo<QueryContextValue>(
    () => ({
      range,
      env,
      refresh,
      setRangeId: (id) => setParam('range', id),
      setEnv: (next) => setParam('env', next),
      setRefreshId: (id) => setParam('refresh', id),
      services,
      environments,
      health,
    }),
    [range, env, refresh, setParam, services, environments, health],
  )

  return <QueryContext.Provider value={value}>{children}</QueryContext.Provider>
}

export function useQueryState(): QueryContextValue {
  const value = useContext(QueryContext)
  if (!value) throw new Error('useQueryState must be used inside a QueryProvider')
  return value
}

/** Returns a resolver rather than a window.
 *
 * A poll re-runs the fetcher without re-rendering the component that owns it,
 * so a window captured at render time would keep asking about the same
 * minutes while the clock moved on. Resolving inside the request is what makes
 * "last 15 minutes" mean the last fifteen minutes at each refresh. */
export function useWindowResolver(): () => { from: string; to: string; env?: string } {
  const { range, env } = useQueryState()
  return useCallback(() => ({ ...resolveRange(range), ...(env ? { env } : {}) }), [range, env])
}
