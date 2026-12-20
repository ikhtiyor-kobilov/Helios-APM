import type { Application, ChangeEvent, Incident, ServiceSummary } from '../lib/api'

/*
 * What an application card says beyond its own rollup: its
 * its open incidents, its last deploy and how fresh its data is.
 *
 * Each is joined from a list the console already reads, by membership: an
 * objective, an incident or a deploy belongs to the application whose service
 * it names. Each source is optional and its field null when it could not be
 * read — "no objective" and "could not read objectives" are different, and a
 * card must not say the first when it means the second.
 */

export interface AppExtras {
  incidents: number | null
  lastDeploy: ChangeEvent | null
  lastSeen: string | null
}

const DEPLOY_KINDS = new Set(['deploy', 'rollback'])

/** Silent this long and the card says so in colour: telemetry is exported
 *  every few seconds, so ten quiet minutes is an application that stopped,
 *  not a slow one, and a faint "data 12 min ago" was all a card said. */
const STALE_MS = 10 * 60_000

export function isStale(lastSeen: string | null, now = Date.now()): boolean {
  return lastSeen !== null && now - Date.parse(lastSeen) > STALE_MS
}

export function appExtras(
  apps: readonly Application[],
  sources: {
    services?: readonly ServiceSummary[] | null
    incidents?: readonly Incident[] | null
    changes?: readonly ChangeEvent[] | null
  },
): Map<string, AppExtras> {
  const owner = new Map<string, string>()
  for (const app of apps) for (const service of app.services) owner.set(service, app.name)

  const out = new Map<string, AppExtras>()
  for (const app of apps) {
    out.set(app.name, {
      incidents: sources.incidents ? 0 : null,
      lastDeploy: null,
      lastSeen: null,
    })
  }
  const of = (service: string | undefined) => (service ? out.get(owner.get(service) ?? '') : undefined)

  for (const incident of sources.incidents ?? []) {
    const extras = of(incident.service)
    if (extras && incident.status !== 'resolved') extras.incidents = (extras.incidents ?? 0) + 1
  }
  for (const change of sources.changes ?? []) {
    const extras = of(change.service)
    if (!extras || !DEPLOY_KINDS.has(change.kind)) continue
    if (!extras.lastDeploy || Date.parse(change.occurred_at) > Date.parse(extras.lastDeploy.occurred_at)) extras.lastDeploy = change
  }
  for (const service of sources.services ?? []) {
    const extras = of(service.name)
    if (!extras || !service.last_seen || service.last_seen.startsWith('0001')) continue
    if (!extras.lastSeen || Date.parse(service.last_seen) > Date.parse(extras.lastSeen)) extras.lastSeen = service.last_seen
  }
  return out
}
