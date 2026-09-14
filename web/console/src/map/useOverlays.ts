import { useMemo } from 'react'

import { getAlerts, getChanges, getSLOs } from '../lib/api'
import type { Alert, ChangeEvent, SLO } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { indexOverlays } from './overlays'
import type { ServiceOverlay } from './overlays'

/*
 * The three side requests the map makes, and what happens when one of them
 * fails.
 *
 * They are settled rather than awaited together: a viewer without permission
 * to read alerts, or an alert store that is down, must cost the map its
 * badges and nothing else. A map that refuses to draw because the SLO list
 * 403'd is worse than a map with no burn rates on it.
 */

export function useOverlays(refreshMs: number): Map<string, ServiceOverlay> {
  const resolveWindow = useWindowResolver()
  const { env } = useQueryState()

  const loaded = useResource(
    async (signal) => {
      const window = resolveWindow()
      const [alerts, slos, changes] = await Promise.allSettled([
        getAlerts(false, signal),
        getSLOs(signal),
        getChanges({ ...window, kind: 'deploy,rollback', limit: 200 }, signal),
      ])
      return {
        alerts: alerts.status === 'fulfilled' ? (alerts.value.alerts ?? []) : ([] as Alert[]),
        slos: slos.status === 'fulfilled' ? (slos.value.slos ?? []) : ([] as SLO[]),
        changes: changes.status === 'fulfilled' ? (changes.value.changes ?? []) : ([] as ChangeEvent[]),
      }
    },
    [resolveWindow],
    refreshMs,
  )

  return useMemo(
    () =>
      indexOverlays({
        alerts: loaded.data?.alerts ?? [],
        slos: loaded.data?.slos ?? [],
        changes: loaded.data?.changes ?? [],
        env,
      }),
    [loaded.data, env],
  )
}
