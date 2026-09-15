import { useMemo } from 'react'

import { getAlerts, getChanges, getSLOs } from '../lib/api'
import type { Alert, ChangeEvent, SLO } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { DEPLOY_KINDS, indexOverlays } from './overlays'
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

export interface Overlays {
  byService: Map<string, ServiceOverlay>
  /** Every deploy and rollback in the window, in the order the API returned
   *  them. The map marks nodes from `byService`; the chart under it draws one
   *  line per event, and that needs the events rather than a count. */
  deploys: ChangeEvent[]
}

export function useOverlays(refreshMs: number): Overlays {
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

  return useMemo(() => {
    const changes = loaded.data?.changes ?? []
    return {
      byService: indexOverlays({
        alerts: loaded.data?.alerts ?? [],
        slos: loaded.data?.slos ?? [],
        changes,
        env,
      }),
      // The same environment rule the index applies: a change with no
      // environment on it belongs to every environment, not to none.
      deploys: changes.filter(
        (change) =>
          DEPLOY_KINDS.has(change.kind) && (!env || !change.environment || change.environment === env),
      ),
    }
  }, [loaded.data, env])
}
