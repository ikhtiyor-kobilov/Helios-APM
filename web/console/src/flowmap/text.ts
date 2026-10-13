import type { TopologyEdge, TopologyNode } from '../lib/api'
import { formatCount, formatDurationNs, formatPercent } from '../lib/format'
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

export function edgeText(edge: TopologyEdge): string {
  const perMin = edge.calls_per_sec * 60
  return `${formatCount(perMin)}/min · ${formatDurationNs(edge.latency.p50_ns)}${edge.error_rate > 0 ? ` · ${formatPercent(edge.error_rate)}` : ''}`
}

export function shortName(name: string, max = 24): string {
  return name.length > max ? `${name.slice(0, max - 1)}…` : name
}
