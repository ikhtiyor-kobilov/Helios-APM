/*
 * Narrowing the map, and a second thing for its colour to mean.
 *
 * Both are answers to the same problem: past about fifty nodes, "find the
 * broken one by looking" stops working. Filtering removes what is not being
 * asked about, and the change palette re-colours what is left by how much
 * worse it is than it was, which finds the service that has just started
 * failing rather than the one that fails a little all the time.
 */

import type { Topology, TopologyNode } from '../lib/api'
import { healthOf } from '../lib/health'
import type { Health } from '../lib/health'

export interface MapFilters {
  /** A substring of the node's name, case-insensitive. */
  query: string
  /** Hide everything the health rules call ok. Idle is hidden too: a node with
   *  no traffic is not what anyone is looking for during an incident. */
  unhealthyOnly: boolean
  /** A node that survives whatever the rest of the filters say. Filtering the
   *  selection off the map would leave the panel describing a node that is not
   *  drawn. */
  keep?: string | null
  /** Names left off the map whatever else is asked: retired services that
   *  still send, until the reader asks to see them. */
  hide?: ReadonlySet<string>
}

export function applyFilters(topology: Topology, filters: MapFilters): Topology {
  const query = filters.query.trim().toLowerCase()
  if (!query && !filters.unhealthyOnly && !filters.hide?.size) return topology

  const shown = new Set<string>()
  for (const node of topology.nodes) {
    if (node.name === filters.keep) {
      shown.add(node.name)
      continue
    }
    if (filters.hide?.has(node.name)) continue
    if (query && !node.name.toLowerCase().includes(query)) continue
    if (filters.unhealthyOnly && healthOf(node) === 'ok') continue
    if (filters.unhealthyOnly && healthOf(node) === 'idle') continue
    shown.add(node.name)
  }

  return {
    range: topology.range,
    nodes: topology.nodes.filter((node) => shown.has(node.name)),
    // An edge to a node that is no longer drawn is a line into empty space.
    edges: topology.edges.filter((edge) => shown.has(edge.client) && shown.has(edge.server)),
  }
}

/*
 * How much worse than the window before, on the same five-level scale the
 * health colours already use.
 *
 * The boundaries are stated here rather than scattered through the components,
 * for the same reason HEALTH_THRESHOLDS are. Error rates are compared in
 * percentage points and the tail as a ratio: a service going from 1% to 4%
 * errors is three points worse, and calling that "four times worse" would rank
 * it above a service that went from 20% to 60%.
 */
const CHANGE_THRESHOLDS = {
  /** Rise in the error rate, in fractions — 0.05 is five points. */
  points: { warn: 0.005, error: 0.02, critical: 0.05 },
  /** Rise in p99, as a fraction of what it was. */
  ratio: { warn: 0.2, error: 0.5, critical: 1 },
} as const

/** A tier or a line: both carry the window before as `previous`. */
type Compared = Pick<TopologyNode, 'previous' | 'error_rate' | 'latency'>

export function changeHealthOf(node: Compared): Health {
  const was = node.previous
  // No baseline is not "unchanged": a service that first reported in this
  // window has nothing to be worse than, and colouring it green would claim
  // something the data does not say.
  if (!was) return 'idle'

  const points = node.error_rate - was.error_rate
  const ratio = was.latency.p99_ns > 0 ? (node.latency.p99_ns - was.latency.p99_ns) / was.latency.p99_ns : 0

  // The worse of the two. A service that got slower and a service that started
  // failing are both regressions, and the map has room for one verdict.
  return worst(grade(points, CHANGE_THRESHOLDS.points), grade(ratio, CHANGE_THRESHOLDS.ratio))
}

function grade(rise: number, at: { warn: number; error: number; critical: number }): Health {
  if (rise >= at.critical) return 'critical'
  if (rise >= at.error) return 'error'
  if (rise >= at.warn) return 'warn'
  // An improvement is ok, not a colour of its own. The map has one scale and
  // it reads as severity; a green meaning "recovering" beside a green meaning
  // "fine" is a scale nobody can read.
  return 'ok'
}

const ORDER: Health[] = ['idle', 'ok', 'warn', 'error', 'critical']

function worst(a: Health, b: Health): Health {
  return ORDER.indexOf(a) >= ORDER.indexOf(b) ? a : b
}
