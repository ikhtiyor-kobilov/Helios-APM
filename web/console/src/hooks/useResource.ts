import { useCallback, useEffect, useRef, useState } from 'react'

/*
 * One request, with the three things a console needs around it: the previous
 * answer stays on screen while the next one is in flight, an in-flight request
 * is aborted when the question changes, and polling stops while the tab is
 * hidden. A dashboard left open on a second monitor should not keep a
 * ClickHouse query running all night.
 */

export interface Resource<T> {
  data: T | null
  error: Error | null
  /** True only while there is nothing to show yet. A refresh over existing
   *  data reports `refreshing` so the table does not blink. */
  loading: boolean
  refreshing: boolean
  updatedAt: Date | null
  reload: () => void
}

export function useResource<T>(
  fetcher: (signal: AbortSignal) => Promise<T>,
  deps: readonly unknown[],
  refreshMs = 0,
): Resource<T> {
  const [data, setData] = useState<T | null>(null)
  const [error, setError] = useState<Error | null>(null)
  const [pending, setPending] = useState(true)
  const [updatedAt, setUpdatedAt] = useState<Date | null>(null)
  const [nonce, setNonce] = useState(0)

  // The fetcher closes over render-scope values and is a new function every
  // render; the deps array is the honest statement of what it depends on.
  const fetcherRef = useRef(fetcher)
  fetcherRef.current = fetcher

  const reload = useCallback(() => setNonce((n) => n + 1), [])

  // Whether a request is out. The poll reads it rather than `pending` so the
  // interval does not restart on every answer.
  const inFlight = useRef(false)

  useEffect(() => {
    const controller = new AbortController()
    let live = true
    inFlight.current = true
    setPending(true)

    fetcherRef.current(controller.signal).then(
      (next) => {
        if (!live) return
        inFlight.current = false
        setData(next)
        setError(null)
        setUpdatedAt(new Date())
        setPending(false)
      },
      (cause: unknown) => {
        // An abort is this effect being replaced, not a failure to report.
        if (!live || controller.signal.aborted) return
        inFlight.current = false
        setError(cause instanceof Error ? cause : new Error(String(cause)))
        setPending(false)
      },
    )

    return () => {
      live = false
      controller.abort()
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [...deps, nonce])

  useEffect(() => {
    if (!refreshMs) return
    // A tick that finds the last request still out is skipped. Reloading
    // would abort it, and a query slower than the interval would then be
    // replaced forever and never answer — under load, when it matters most.
    const id = window.setInterval(() => {
      if (document.visibilityState === 'visible' && !inFlight.current) reload()
    }, refreshMs)
    return () => window.clearInterval(id)
  }, [refreshMs, reload])

  return {
    data,
    error,
    loading: pending && data === null,
    refreshing: pending && data !== null,
    updatedAt,
    reload,
  }
}
