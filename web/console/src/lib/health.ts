/*
 * The one place a set of RED numbers becomes a colour.
 *
 * Thresholds are on the error rate rather than on latency: a slow service is a
 * question, a failing one is an answer, and the map has to be readable before
 * anyone has picked a baseline. Phase 6 replaces this with a comparison
 * against the learned baseline; until then these are stated constants rather
 * than magic numbers scattered through the components.
 */

export type Health = 'ok' | 'warn' | 'error' | 'critical' | 'idle'

/** Error-rate boundaries, as fractions. A service at or above a boundary takes
 *  that level. */
export const HEALTH_THRESHOLDS = {
  warn: 0.01,
  error: 0.05,
  critical: 0.2,
} as const

export interface HealthInput {
  calls: number
  error_rate: number
}

export function healthOf({ calls, error_rate }: HealthInput): Health {
  // No traffic is not health. Colouring an idle service green claims something
  // the window contains no evidence for.
  if (!calls) return 'idle'
  if (error_rate >= HEALTH_THRESHOLDS.critical) return 'critical'
  if (error_rate >= HEALTH_THRESHOLDS.error) return 'error'
  if (error_rate >= HEALTH_THRESHOLDS.warn) return 'warn'
  return 'ok'
}

/** How much more a timeout costs an edge's health than a plain error. Two: a
 *  call that failed immediately released its connection, and one that timed
 *  out held it for the caller's whole budget first, which is what exhausts a
 *  pool. The API grades edges the same way — see TopologyEdge.Health. */
export const TIMEOUT_WEIGHT = 2

export interface EdgeHealthInput extends HealthInput {
  timeout_rate: number
}

/** Grades one call relationship. Separate from healthOf because an edge has a
 *  failure mode a service rollup does not: the caller giving up. */
export function edgeHealthOf({ calls, error_rate, timeout_rate }: EdgeHealthInput): Health {
  if (!calls) return 'idle'
  return healthOf({ calls, error_rate: error_rate + TIMEOUT_WEIGHT * timeout_rate })
}

/** Rank used to sort the worst thing to the top of a list. */
export const HEALTH_RANK: Record<Health, number> = {
  critical: 4,
  error: 3,
  warn: 2,
  ok: 1,
  idle: 0,
}

/* Catalogue keys, not English. These five words are on every rollup in the
   console — the badge, the dot, the map legend, the map's live region — and
   an English constant here was five untranslatable strings sitting under
   everything else that had been translated. */
export const HEALTH_KEY: Record<Health, string> = {
  critical: 'health.critical',
  error: 'health.error',
  warn: 'health.warn',
  ok: 'health.ok',
  idle: 'health.idle',
}

/** The CSS custom property that carries each level's hue, so a component can
 *  hand the token straight to a style without a switch of its own. */
export const HEALTH_VAR: Record<Health, string> = {
  critical: 'var(--crit)',
  error: 'var(--error)',
  warn: 'var(--warn)',
  ok: 'var(--ok)',
  idle: 'var(--idle)',
}

/** The same hues as sRGB triples in 0..1, for the WebGL map, which cannot read
 *  custom properties. Keep in step with tokens.css. */
export const HEALTH_RGB: Record<Health, [number, number, number]> = {
  critical: [0.957, 0.247, 0.369],
  error: [0.984, 0.447, 0.522],
  warn: [0.984, 0.749, 0.141],
  ok: [0.204, 0.827, 0.6],
  idle: [0.392, 0.455, 0.545],
}
