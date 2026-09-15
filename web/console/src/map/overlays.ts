/*
 * What the telemetry cannot say about a node.
 *
 * A rollup knows a service is failing. It does not know that somebody was
 * already paged about it, that the promise it makes is nearly spent, or that
 * it was deployed four minutes before it started failing — and those three are
 * most of what an operator does with the map. They live in Postgres, not in
 * ClickHouse, so they arrive as their own requests and are joined here rather
 * than widened into the topology response: an alert store that is down must
 * leave the map drawn rather than take it with it.
 *
 * Each of the three endpoints answers for the whole instance in one request,
 * so this is three requests for a map of any size, not three per node.
 */

import type { Alert, ChangeEvent, SLO, Severity } from '../lib/api'

/** Deploys and rollbacks. A config change is a change, but a marker that reads
 *  as "somebody deployed" must not fire for one. */
export const DEPLOY_KINDS = new Set(['deploy', 'rollback'])

const SEVERITY_ORDER: Record<Severity, number> = { critical: 3, warning: 2, info: 1 }

export interface ServiceOverlay {
  alerts: Alert[]
  /** The worst severity among them, which is what a single mark on a node can
   *  carry. */
  severity: Severity | null
  /** The objective closest to being spent, or undefined when the service makes
   *  no promise the console can measure yet. */
  slo?: SLO
  deploys: number
  lastDeploy?: ChangeEvent
}

export interface OverlayInput {
  alerts: Alert[]
  slos: SLO[]
  changes: ChangeEvent[]
  /** The environment the map is filtered to, or '' for all of them. */
  env: string
}

export function indexOverlays({ alerts, slos, changes, env }: OverlayInput): Map<string, ServiceOverlay> {
  const index = new Map<string, ServiceOverlay>()
  const entry = (service: string): ServiceOverlay => {
    const existing = index.get(service)
    if (existing) return existing
    const fresh: ServiceOverlay = { alerts: [], severity: null, deploys: 0 }
    index.set(service, fresh)
    return fresh
  }
  // An environment the row does not name is not an environment it excludes:
  // an alert rule written without one watches all of them.
  const inScope = (rowEnv: string | undefined) => !env || !rowEnv || rowEnv === env

  for (const alert of alerts) {
    // Resolved is history, and history belongs on the alerts page. Pending is
    // not: a rule part-way through its `for` is the thing about to page
    // somebody, which is worth knowing before it does.
    if (alert.phase !== 'firing' && alert.phase !== 'pending') continue
    if (!inScope(alert.environment)) continue

    const overlay = entry(alert.service)
    overlay.alerts.push(alert)
    if (!overlay.severity || SEVERITY_ORDER[alert.severity] > SEVERITY_ORDER[overlay.severity]) {
      overlay.severity = alert.severity
    }
  }

  for (const slo of slos) {
    if (!slo.enabled || !slo.budget || !inScope(slo.environment)) continue
    const overlay = entry(slo.service)
    // Lowest remaining budget wins, and it is not clamped: how far past the
    // budget a service is matters, so −0.2 must beat 0.01.
    if (!overlay.slo?.budget || slo.budget.remaining_fraction < overlay.slo.budget.remaining_fraction) {
      overlay.slo = slo
    }
  }

  for (const change of changes) {
    if (!DEPLOY_KINDS.has(change.kind) || !inScope(change.environment)) continue
    const overlay = entry(change.service)
    overlay.deploys += 1
    if (!overlay.lastDeploy || change.occurred_at > overlay.lastDeploy.occurred_at) {
      overlay.lastDeploy = change
    }
  }

  return index
}
