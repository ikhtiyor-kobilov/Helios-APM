import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'

import {
  ApiError,
  SESSION_ENDED_EVENT,
  getPrincipal,
  login as loginRequest,
  logout as logoutRequest,
} from '../lib/api'
import type { Principal } from '../lib/api'

/*
 * Who is looking at this console.
 *
 * The principal is fetched once at boot and held here. Everything that asks
 * "may I show this" asks `can`, which reads the permission list the API sent,
 * so the console never keeps its own copy of the role matrix — a second copy
 * of a rule is a copy that drifts.
 */

interface AuthState {
  principal: Principal | null
  loading: boolean
  /** True until the first /auth/me has settled, so nothing renders a login
   *  screen at somebody who is in fact logged in. */
  ready: boolean
  /** The API could not answer who this is — a 500, a dead ClickHouse, a
   *  network blip. It is not the same as being signed out, and treating it as
   *  such would sign the building out every time the API restarts. */
  unreachable: boolean
  can: (permission: string) => boolean
  /** Whether this account is shown a section. The API refuses on its own. */
  canSee: (section: string | undefined) => boolean
  /** code is the second step, sent only once the first answer asked for it. */
  login: (email: string, password: string, code?: string) => Promise<void>
  logout: () => Promise<void>
  refresh: () => Promise<void>
}

const AuthContext = createContext<AuthState | null>(null)

export function AuthProvider({ children }: { children: ReactNode }) {
  const [principal, setPrincipal] = useState<Principal | null>(null)
  const [ready, setReady] = useState(false)
  const [loading, setLoading] = useState(true)
  const [unreachable, setUnreachable] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      setPrincipal(await getPrincipal())
      setUnreachable(false)
    } catch (error) {
      // A 401 is the ordinary answer for someone who has not logged in yet.
      // Anything else means the question could not be answered, which is a
      // different thing: the app is let through to show the failure its own
      // pages report, and the API refuses whatever it must on its own.
      const signedOut = error instanceof ApiError && error.status === 401
      setPrincipal(null)
      setUnreachable(!signedOut)
      if (!signedOut) {
        console.warn('sirius: could not read the current principal', error)
      }
    } finally {
      setLoading(false)
      setReady(true)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  // Any call can be the one that discovers the session ended, so the discovery
  // is listened for in one place rather than handled by every caller.
  useEffect(() => {
    const onEnded = () => {
      setPrincipal(null)
      setUnreachable(false)
    }
    window.addEventListener(SESSION_ENDED_EVENT, onEnded)
    return () => window.removeEventListener(SESSION_ENDED_EVENT, onEnded)
  }, [])

  const login = useCallback(async (email: string, password: string, code?: string) => {
    setPrincipal(await loginRequest(email, password, code))
    setUnreachable(false)
  }, [])

  const logout = useCallback(async () => {
    try {
      await logoutRequest()
    } finally {
      // Whatever the server said, this browser is done with the session.
      setPrincipal(null)
    }
  }, [])

  const value = useMemo<AuthState>(() => {
    const permissions = new Set(principal?.permissions ?? [])
    const denied = new Set(principal?.denied_sections ?? [])
    return {
      principal,
      loading,
      ready,
      unreachable,
      // With the principal unknown the console shows its controls and lets the
      // API answer. Hiding them would be guessing, and guessing "no" turns a
      // brief outage into a console that looks like a permissions problem.
      can: (permission: string) => (unreachable ? true : permissions.has(permission)),
      canSee: (section: string | undefined) => !section || !denied.has(section),
      login,
      logout,
      refresh: load,
    }
  }, [principal, loading, ready, unreachable, login, logout, load])

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>
}

/** The section check, for a component that is also drawn outside the signed-in
 *  console: there, nothing is denied. */
export function useCanSee(): (section: string | undefined) => boolean {
  return useContext(AuthContext)?.canSee ?? (() => true)
}

export function useAuth(): AuthState {
  const value = useContext(AuthContext)
  if (!value) throw new Error('useAuth must be used inside an AuthProvider')
  return value
}
