import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'

import { useAuth } from '../auth/AuthProvider'
import { getPreferences, setPreferences } from '../lib/api'
import { readLocal, toggled, writeLocal } from './watchlist'

/*
 * The services this person starred.
 *
 * On the account, so the wall display and the laptop watch the same things;
 * mirrored in this browser, so the stars are drawn before the account answers
 * and a console without accounts still has them.
 *
 * A save reads the preferences again and writes them back with only the list
 * changed. The account menu and the preferences page write the same object,
 * and a save from a copy read at startup would put back whatever they had
 * changed since.
 */

interface WatchlistValue {
  watched: readonly string[]
  isWatched: (name: string) => boolean
  toggle: (name: string) => void
}

const WatchlistContext = createContext<WatchlistValue | null>(null)

export function WatchlistProvider({ children }: { children: ReactNode }) {
  const { principal } = useAuth()
  const person = principal?.auth_enabled === true && principal.user.kind === 'user'
  const [watched, setWatched] = useState<string[]>(() => readLocal())

  useEffect(() => {
    if (!person) return
    const controller = new AbortController()
    void getPreferences(controller.signal)
      .then((prefs) => {
        // An account that never starred anything keeps what this browser has:
        // the stars made before signing in are not thrown away.
        if (!prefs.watchlist) return
        setWatched(prefs.watchlist)
        writeLocal(prefs.watchlist)
      })
      .catch(() => {})
    return () => controller.abort()
  }, [person])

  const toggle = useCallback(
    (name: string) => {
      // From the list as drawn, not in a state updater: an updater runs twice
      // under StrictMode, and so would the save.
      const next = toggled(watched, name)
      setWatched(next)
      writeLocal(next)
      if (person) {
        void getPreferences()
          .then((prefs) => setPreferences({ ...prefs, watchlist: next }))
          .catch(() => {})
      }
    },
    [person, watched],
  )

  const value = useMemo<WatchlistValue>(
    () => ({ watched, isWatched: (name) => watched.includes(name), toggle }),
    [watched, toggle],
  )

  return <WatchlistContext.Provider value={value}>{children}</WatchlistContext.Provider>
}

const NOBODY: WatchlistValue = { watched: [], isWatched: () => false, toggle: () => {} }

/** Outside the shell (a test, a window drawn alone) there is nothing starred
 *  and a star does nothing, rather than a thrown error. */
export function useWatchlist(): WatchlistValue {
  return useContext(WatchlistContext) ?? NOBODY
}
