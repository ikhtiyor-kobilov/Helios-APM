import { createContext, useCallback, useContext, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { useSearchParams } from 'react-router'

import { getServices, getHealth } from '../lib/api'
import type { ChangeEvent, ServicesResponse, Health } from '../lib/api'
import { useResource } from '../hooks/useResource'
import type { Resource } from '../hooks/useResource'
import { useEventStream } from '../hooks/useEventStream'
import { useT } from '../i18n/I18nProvider'
import type { StreamState } from '../hooks/useEventStream'
import {
  ABSOLUTE_RANGE_ID,
  DEFAULT_REFRESH_ID,
  absoluteRange,
  rangeById,
  refreshById,
  resolveRange,
} from '../lib/timeRange'
import type { RangePreset, RefreshOption } from '../lib/timeRange'

/*
 * The window, the environment, the selected application and the refresh rate
 * live in the URL.
 *
 * That is not a routing nicety: the first thing anyone does with a screen that
 * shows a problem is paste its address into a channel, and a console whose
 * state is in React would send them a link to the default view instead.
 */

interface QueryContextValue {
  range: RangePreset
  env: string
  /** The selected application (?app=), or empty for the whole estate. Every
   *  list a page fetches through useWindowResolver narrows to it. */
  app: string
  refresh: RefreshOption
  setRangeId: (id: string) => void
  /** Fixes the window to two instants: a custom range picked in the top bar,
   *  or a stretch dragged across on any chart. Every page follows it. */
  setAbsolute: (from: string, to: string) => void
  setEnv: (env: string) => void
  setApp: (app: string) => void
  setRefreshId: (id: string) => void

  /** The service rollup, loaded once for the whole shell: the overview table,
   *  the environment picker and the header counts all read the same answer. */
  services: Resource<ServicesResponse>
  environments: string[]
  health: Resource<Health>

  /** The live channel: whether it is connected, and when it last said
   *  anything. A console on a wall is only trustworthy if it can say it has
   *  stopped being live. */
  live: StreamState
  /** Change events that arrived on the stream since the page was opened,
   *  newest first. */
  liveChanges: ChangeEvent[]
}

/** maxLiveChanges bounds what a console left open for a week accumulates. The
 *  timeline endpoint is the record; this is only what arrived since. */
const maxLiveChanges = 50

/** Merges arriving changes into what is held, newest first and without
 *  duplicates: a reconnect can redeliver an event the console already has. */
function mergeChanges(held: ChangeEvent[], arriving: ChangeEvent[]): ChangeEvent[] {
  const byId = new Map(held.map((change) => [change.id, change]))
  for (const change of arriving) byId.set(change.id, change)

  return [...byId.values()]
    .sort((a, b) => Date.parse(b.occurred_at) - Date.parse(a.occurred_at) || b.id - a.id)
    .slice(0, maxLiveChanges)
}

const QueryContext = createContext<QueryContextValue | null>(null)

export function QueryProvider({ children }: { children: ReactNode }) {
  const [params, setParams] = useSearchParams()

  const t = useT()
  const rangeParam = params.get('range')
  const fromParam = params.get('from')
  const toParam = params.get('to')
  // The preset's label is English; every page prints it, so it is translated
  // once here rather than at each of them. Memoised on the id, so the context
  // value stays the same object while the window does. An absolute range is
  // labelled by its own instants.
  const range = useMemo(() => {
    const absolute = rangeParam === ABSOLUTE_RANGE_ID ? absoluteRange(fromParam, toParam) : null
    if (absolute) return absolute
    const preset = rangeById(rangeParam)
    return { ...preset, label: t(`range.${preset.id}`) }
  }, [rangeParam, fromParam, toParam, t])
  const env = params.get('env') ?? ''
  const app = params.get('app') ?? ''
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

  const [liveChanges, setLiveChanges] = useState<ChangeEvent[]>([])

  // The reload is reached through a ref because the stream is subscribed
  // before the resource exists: the resource's poll interval depends on
  // whether the stream is connected, and the two cannot both be first.
  const reloadServices = useRef<() => void>(() => {})
  const live = useEventStream(
    {
      onServices: () => reloadServices.current(),
      onChanges: (arriving) => setLiveChanges((held) => mergeChanges(held, arriving)),
    },
    env,
  )

  // While the stream is connected it says when the rollup moved, so polling
  // would only ask the same question again on a timer.
  const services = useResource<ServicesResponse>(
    (signal) => getServices({ ...resolveRange(range), env }, signal),
    [range.id, env],
    live.connected ? 0 : refresh.ms,
  )
  reloadServices.current = services.reload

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
      app,
      refresh,
      setRangeId: (id) =>
        setParams(
          (previous) => {
            const next = new URLSearchParams(previous)
            next.set('range', id)
            next.delete('from')
            next.delete('to')
            return next
          },
          { replace: true },
        ),
      // A push, not a replace: zooming into a spike is a step somebody wants
      // the back button to undo.
      setAbsolute: (from, to) =>
        setParams((previous) => {
          const next = new URLSearchParams(previous)
          next.set('range', ABSOLUTE_RANGE_ID)
          next.set('from', from)
          next.set('to', to)
          return next
        }),
      setEnv: (next) => setParam('env', next),
      setApp: (next) => setParam('app', next),
      setRefreshId: (id) => setParam('refresh', id),
      services,
      environments,
      health,
      live,
      liveChanges,
    }),
    [range, env, app, refresh, setParam, setParams, services, environments, health, live, liveChanges],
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

/**
 * The window plus the selected application, for the lists of an application's
 * own sections — its map, its traces, logs, metrics, databases, changes.
 *
 * Opt-in on purpose. A service page, a dashboard or the event log opened while
 * an application is selected asks about what it names; carrying ?app= into
 * those would empty them for any service outside the selection.
 */
export function useAppWindowResolver(): () => { from: string; to: string; env?: string; app?: string } {
  const { app } = useQueryState()
  const resolveWindow = useWindowResolver()
  return useCallback(() => ({ ...resolveWindow(), ...(app ? { app } : {}) }), [resolveWindow, app])
}

/** The query state when there is one: a chart drawn outside the shell (a test,
 *  an embedded panel) still draws, it just cannot zoom the console. */
export function useOptionalQueryState(): QueryContextValue | null {
  return useContext(QueryContext)
}
