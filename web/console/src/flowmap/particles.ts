import type { TopologyEdge } from '../lib/api'
import type { Curve } from './layout'

/*
 * How the requests on a line are drawn moving.
 *
 * Each line carries a stream of dots from caller to callee. The stream is a
 * reading of the edge's numbers, not decoration, so every property of it is
 * one of them:
 *
 *   how many dots   — throughput, on a log scale against the busiest line,
 *                     so a hundred calls a second and ten thousand are both
 *                     visible and still told apart;
 *   how fast        — the median latency: a quick call crosses quickly, a
 *                     slow one crawls, which is where the eye goes;
 *   how many red    — the share that failed, timeouts counted twice as the
 *                     edge's health counts them.
 *
 * A thousand-service estate has thousands of lines, so the dots share one
 * budget: when the plan asks for more than PARTICLE_BUDGET, every line gives
 * up the same fraction and none disappears.
 */

const PARTICLE_BUDGET = 24000
const MAX_PER_EDGE = 16

export interface ParticlePlan {
  count: number
  /** Fraction of the curve travelled per second. */
  speed: number
  /** Fraction of the dots drawn as failures. */
  errorShare: number
}

export function particlePlan(edge: Pick<TopologyEdge, 'calls' | 'calls_per_sec' | 'error_rate' | 'timeout_rate' | 'latency'>, busiest: number): ParticlePlan {
  if (!edge.calls || edge.calls_per_sec <= 0) return { count: 0, speed: 0, errorShare: 0 }
  const share = Math.log10(1 + edge.calls_per_sec) / Math.log10(1 + Math.max(busiest, edge.calls_per_sec))
  const count = Math.max(1, Math.round(1 + share * (MAX_PER_EDGE - 1)))
  const p50ms = edge.latency.p50_ns / 1e6
  const speed = Math.min(0.55, Math.max(0.06, 0.5 / (1 + Math.log10(1 + p50ms))))
  const errorShare = Math.min(1, edge.error_rate + 2 * edge.timeout_rate)
  return { count, speed, errorShare }
}

/** Plans every line and scales them into the budget together. */
export function planAll(edges: readonly Pick<TopologyEdge, 'calls' | 'calls_per_sec' | 'error_rate' | 'timeout_rate' | 'latency'>[], budget = PARTICLE_BUDGET): ParticlePlan[] {
  const busiest = edges.reduce((max, e) => Math.max(max, e.calls_per_sec), 0)
  const plans = edges.map((e) => particlePlan(e, busiest))
  const total = plans.reduce((sum, p) => sum + p.count, 0)
  if (total <= budget) return plans
  const scale = budget / total
  return plans.map((p) => (p.count === 0 ? p : { ...p, count: Math.max(1, Math.floor(p.count * scale)) }))
}

/** A point on a cubic Bézier, the same evaluation the vertex shader does. */
export function bezier(c: Curve, t: number): [number, number] {
  const u = 1 - t
  const a = u * u * u
  const b = 3 * u * u * t
  const d = 3 * u * t * t
  const e = t * t * t
  return [a * c[0] + b * c[2] + d * c[4] + e * c[6], a * c[1] + b * c[3] + d * c[5] + e * c[7]]
}

/** The direction of travel at t, unnormalised. */
export function tangent(c: Curve, t: number): [number, number] {
  const u = 1 - t
  return [
    3 * u * u * (c[2] - c[0]) + 6 * u * t * (c[4] - c[2]) + 3 * t * t * (c[6] - c[4]),
    3 * u * u * (c[3] - c[1]) + 6 * u * t * (c[5] - c[3]) + 3 * t * t * (c[7] - c[5]),
  ]
}

/**
 * Deterministic spread for the i-th of n dots, so a line keeps the same
 * pattern across refreshes instead of reshuffling every poll. Evenly spaced
 * with a small golden-ratio jitter: even spacing alone reads as a dashed
 * line, not as traffic.
 */
export function phaseOf(i: number, n: number): number {
  const jitter = ((i * 0.618034) % 1) * 0.35
  return (i / n + jitter / n) % 1
}

/** Whether dot i of a stream is a failure, for a stream where `share` of
 *  them are. Spread through the stream rather than bunched: dot i is red when
 *  the running count of failures crosses an integer at it. A line whose share
 *  rounds to no dot at all is still drawn in its health colour, so a rare
 *  failure is not lost — it is just not exaggerated into a red dot in five. */
export function isErrorDot(i: number, share: number): boolean {
  if (share <= 0) return false
  if (share >= 1) return true
  return Math.floor((i + 1) * share) > Math.floor(i * share)
}
