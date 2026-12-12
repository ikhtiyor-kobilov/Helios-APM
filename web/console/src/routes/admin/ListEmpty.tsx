import type { ReactNode } from 'react'

import { Spinner } from '../../ui/primitives'

/*
 * What an admin list says when it has no rows, which is three different things.
 *
 * "No teams yet. Everyone sees everything" while the teams are still on their
 * way, or under a red line saying they could not be read, is the console stating
 * something it does not know. Only a list that was read and came back empty is
 * empty.
 */
export function ListEmpty({
  loaded,
  failed,
  children,
  action,
}: {
  loaded: boolean
  failed: boolean
  children: ReactNode
  /** The first row's way in — "Create a key" under "No keys yet" — so an
   *  empty list is a start rather than a dead end. */
  action?: ReactNode
}) {
  if (failed) return null
  if (!loaded) return <Spinner />
  if (!action) return <p className="admin-empty">{children}</p>
  return (
    <div className="admin-empty admin-empty-start">
      <p>{children}</p>
      {action}
    </div>
  )
}
