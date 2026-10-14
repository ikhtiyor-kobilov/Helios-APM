import { useMemo } from 'react'

import { getTierNodes } from '../lib/api'
import type { TierNodes } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'

/*
 * Every tier's nodes by state, for the rings on the flow map.
 *
 * A side request like the overlays: when it fails — an older server without
 * the endpoint, a store without the instance rollup — the map loses its
 * segmented rings and draws each as one arc in the tier's own health. Never a
 * reason not to draw the map.
 */
export function useTierNodes(refreshMs: number): Map<string, TierNodes> {
  const resolveWindow = useWindowResolver()
  const { range, env } = useQueryState()
  const loaded = useResource(
    (signal) => getTierNodes(resolveWindow(), signal).catch(() => null),
    [range.id, env],
    refreshMs,
  )
  return useMemo(() => new Map(Object.entries(loaded.data?.services ?? {})), [loaded.data])
}
