import type { Incident, ServiceSummary, TopologyEdge } from '../lib/api'

/*
 * One tier's row: the service's own rollup, joined with what the console
 * already reads elsewhere — its neighbours on the map, its
 * open incidents.
 *
 * Joined here rather than in the API because each part has its own permission:
 * rather than the page refused.
 */

export interface TierRow extends ServiceSummary {
  /** Distinct services and backends it calls or is called by. */
  dependencies: number
  /** Incidents on it that are not resolved; null when they could not be read. */
  incidents: number | null
}

export function tierRows(
  services: readonly ServiceSummary[],
  edges: readonly TopologyEdge[] | null,
  incidents: readonly Incident[] | null,
): TierRow[] {
  const neighbours = new Map<string, Set<string>>()
  const link = (from: string, to: string) => {
    if (from === to) return
    let set = neighbours.get(from)
    if (!set) neighbours.set(from, (set = new Set()))
    set.add(to)
  }
  for (const edge of edges ?? []) {
    link(edge.client, edge.server)
    link(edge.server, edge.client)
  }

  return services.map((service) => {
    return {
      ...service,
      dependencies: neighbours.get(service.name)?.size ?? 0,
      incidents:
        incidents === null ? null : incidents.filter((i) => i.service === service.name && i.status !== 'resolved').length,
    }
  })
}
