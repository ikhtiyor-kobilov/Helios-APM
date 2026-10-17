import { useEffect } from 'react'
import type { ReactNode } from 'react'
import { Navigate, useLocation, useParams } from 'react-router'

import { appTarget, withoutApp } from '../lib/app'
import { useQueryState } from '../state/query'

/*
 * Where the selected application sends a visitor.
 *
 * The console opens on an application: its overview when one is picked, the
 * list of them when none is. And the map is always one application's — an old
 * link to the estate-wide map lands on the list instead of drawing every
 * application into one picture again.
 */

/** The front door: the picked application's overview, or the applications. */
export function Home() {
  const { app } = useQueryState()
  const { search } = useLocation()
  return <Navigate replace to={appTarget(app, search)} />
}

/** Draws its children only inside an application. */
export function MapGate({ children }: { children: ReactNode }) {
  const { app } = useQueryState()
  const { search } = useLocation()
  if (!app) return <Navigate replace to={{ pathname: '/applications', search: withoutApp(search) }} />
  return <>{children}</>
}

/**
 * Keeps ?app= in step with an overview opened by its path. The path wins: it
 * is what the page draws, and a picker naming another application above it
 * would make every list on the next page answer for the wrong one.
 */
export function AppPathSync() {
  const { name = '' } = useParams()
  const { app, setApp } = useQueryState()
  useEffect(() => {
    if (name && app !== name) setApp(name)
  }, [name, app, setApp])
  return null
}
