import type { TierNodes, TopologyEdge, TopologyNode } from '../lib/api'
import { formatDurationNs, formatPercent, formatPerMinute } from '../lib/format'
import { edgeHealthOf, healthOf } from '../lib/health'
import type { Health } from '../lib/health'

/*
 * What both painters of the flow map say about a node and a line, so the SVG
 * map and the WebGL map can never disagree about a number or a colour.
 */

export function nodeHealth(node: TopologyNode): Health {
  return node.calls > 0 ? healthOf(node) : 'idle'
}

export function edgeHealth(edge: TopologyEdge): Health {
  return edge.calls > 0 ? edgeHealthOf(edge) : 'idle'
}

/** A line's stroke width: thicker with traffic, on a square-root scale so
 *  the busiest line does not drown the rest. */
export function edgeWidth(edge: TopologyEdge, maxCalls: number): number {
  return 1.2 + 3.8 * Math.sqrt(edge.calls / Math.max(1, maxCalls))
}

/** Cut from the middle: in an estate the names share a prefix
 *  (app-004-gateway, app-004-orders) and the end is what tells them apart. */
export function middleName(name: string, max: number): string {
  if (name.length <= max) return name
  const tail = Math.ceil((max - 1) * 0.6)
  const head = max - 1 - tail
  return `${name.slice(0, head)}…${name.slice(name.length - tail)}`
}

/** A call nobody waits on the far end of: a message onto a queue or a topic.
 *  Drawn dashed, as a classic APM draws an asynchronous exit. */
export function isAsync(edge: Pick<TopologyEdge, 'connection_type'>): boolean {
  return edge.connection_type === 'messaging'
}

/** The health ring's shares, 0..1, of a tier's nodes: fine, warning, failing,
 *  critical. Null when the tier's instances are unknown, and the ring is then
 *  one arc in the tier's own health. */
export function ringOf(tier: TierNodes | undefined): [number, number, number, number] | null {
  if (!tier || tier.total <= 0) return null
  const share = (n: number) => n / tier.total
  return [share(tier.ok), share(tier.warn), share(tier.error), share(tier.critical)]
}

/** A line's numbers, each formatted the way its label says it, as a classic APM
 *  prints them: calls a minute, the typical response time, and the share that
 *  failed (only when some did). */
export function edgeFigures(edge: TopologyEdge): { calls: string; time: string; errors: string | null } {
  return {
    calls: formatPerMinute(edge.calls_per_sec * 60),
    time: formatDurationNs(edge.latency.p50_ns),
    errors: edge.error_rate > 0 ? formatPercent(edge.error_rate) : null,
  }
}
