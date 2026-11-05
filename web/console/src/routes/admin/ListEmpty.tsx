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
}: {
  loaded: boolean
  failed: boolean
  children: ReactNode
}) {
  if (failed) return null
  if (!loaded) return <Spinner />
  return <p className="admin-empty">{children}</p>
}
