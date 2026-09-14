/*
 * Turning a topology response into something drawable.
 *
 * Sizes are square-rooted against the busiest node rather than scaled
 * linearly: a service handling a thousand times the traffic of another is
 * common, and a linear map of that turns every small service into a dot too
 * small to hit.
 */

import type { Topology, TopologyEdge, TopologyNode } from '../lib/api'
import { HEALTH_RGB, healthOf } from '../lib/health'
import type { Health } from '../lib/health'
import { changeHealthOf } from './filters'
import { ForceLayout } from './layout'
import type { ForceEdge, ForceNode } from './layout'

export const MIN_NODE_RADIUS = 16
export const MAX_NODE_RADIUS = 42

/** What the node's colour is saying. `health` is how it is; `change` is how
 *  much worse it is than the window before, which is what finds the service
 *  that has just started failing rather than the one that always does. */
export type ColorMode = 'health' | 'change'

export interface MapNode {
  node: TopologyNode
  /** Always the real health, whatever the colour is showing: the badge in the
   *  detail panel must not change meaning with a dropdown on the map. */
  health: Health
  radius: number
  color: [number, number, number]
}

export interface MapModel {
  layout: ForceLayout
  nodes: Map<string, MapNode>
  order: string[]
  edges: TopologyEdge[]
  /** Neighbours of each node, for the focus dimming and the detail panel. */
  neighbours: Map<string, Set<string>>
  maxEdgeCalls: number
}

export function buildModel(topology: Topology, mode: ColorMode = 'health'): MapModel {
  const maxCalls = Math.max(1, ...topology.nodes.map((node) => node.calls))
  const maxEdgeCalls = Math.max(1, ...topology.edges.map((edge) => edge.calls))

  const nodes = new Map<string, MapNode>()
  const forceNodes: ForceNode[] = []

  for (const node of topology.nodes) {
    const health = healthOf(node)
    const radius = radiusFor(node.calls, maxCalls, node.kind)
    const shown = mode === 'change' ? changeHealthOf(node) : health
    nodes.set(node.name, { node, health, radius, color: HEALTH_RGB[shown] })
    forceNodes.push({ id: node.name, radius })
  }

  const neighbours = new Map<string, Set<string>>()
  const forceEdges: ForceEdge[] = []

  for (const edge of topology.edges) {
    forceEdges.push({
      source: edge.client,
      target: edge.server,
      weight: edge.calls / maxEdgeCalls,
    })
    link(neighbours, edge.client, edge.server)
    link(neighbours, edge.server, edge.client)
  }

  return {
    layout: new ForceLayout(forceNodes, forceEdges),
    nodes,
    order: topology.nodes.map((node) => node.name),
    edges: topology.edges,
    neighbours,
    maxEdgeCalls,
  }
}

/** World radius for a node. Infrastructure sits a size below services: a
 *  database is context for the call, not the thing being diagnosed. */
export function radiusFor(calls: number, maxCalls: number, kind: string): number {
  const share = Math.sqrt(Math.max(calls, 0) / Math.max(maxCalls, 1))
  const radius = MIN_NODE_RADIUS + (MAX_NODE_RADIUS - MIN_NODE_RADIUS) * share
  return kind === 'infrastructure' ? radius * 0.72 : radius
}

/** Screen-space width for an edge, in CSS pixels. */
export function edgeWidthFor(calls: number, maxEdgeCalls: number): number {
  const share = Math.sqrt(Math.max(calls, 0) / Math.max(maxEdgeCalls, 1))
  return 1.1 + share * 5
}

function link(map: Map<string, Set<string>>, from: string, to: string): void {
  const existing = map.get(from)
  if (existing) existing.add(to)
  else map.set(from, new Set([to]))
}
