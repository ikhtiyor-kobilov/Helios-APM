import type { Quantiles, RED, Topology, TopologyEdge, TopologyNode } from '../lib/api'

/*
 * A thousand services do not fit on a map; a hundred applications do.
 *
 * Above CLUSTER_AT nodes the map is drawn at the level an operator reasons
 * about an estate — applications, and the kinds of backend they share — and
 * any group can be opened in place to show its members. This is how the
 * AppDynamics flow map stays readable at scale: an application is a node,
 * and its tiers appear when you go into it.
 *
 * A service goes into its application (service.namespace, or the operator's
 * override, as /applications reports it). A service filed under none goes
 * into the group named by the first word of its name — `payments-api` and
 * `payments-worker` are "payments" — because that is how estates without a
 * namespace are named in practice. A backend goes into the group of its
 * technology: one "postgresql" node for a hundred databases. A group of one is
 * not a group, and is drawn as the node it holds.
 *
 * Calls inside a group are not drawn while it is closed: they are the group's
 * own business, and a loop on a node says nothing a reader can act on.
 *
 * Pure, so it is tested without a DOM.
 */

export const CLUSTER_AT = 120
export const GROUP_PREFIX = 'group:'

export interface ClusterGroup {
  /** The node name the group is drawn as. */
  id: string
  /** What the reader sees: the application, the name stem or the technology. */
  label: string
  kind: 'application' | 'stem' | 'backend'
  members: string[]
}

export interface Clustered {
  topology: Pick<Topology, 'nodes' | 'edges'>
  /** Closed groups only, by node name. */
  groups: Map<string, ClusterGroup>
}

export function isGroup(name: string): boolean {
  return name.startsWith(GROUP_PREFIX)
}

/** The first word of a service name, the stem its siblings share. */
export function nameStem(name: string): string {
  const stem = name.split(/[-_.:/]/)[0]
  return stem || name
}

function groupKeyOf(node: TopologyNode, appOf: ReadonlyMap<string, string>): { key: string; label: string; kind: ClusterGroup['kind'] } {
  if (node.kind !== 'service') {
    const tech = node.facet?.technology || node.connection_type || 'backend'
    return { key: `backend:${tech}`, label: tech, kind: 'backend' }
  }
  const app = appOf.get(node.name)
  if (app) return { key: `app:${app}`, label: app, kind: 'application' }
  const stem = nameStem(node.name)
  return { key: `stem:${stem}`, label: stem, kind: 'stem' }
}

/**
 * Collapses a topology into groups when it is too big to draw node by node.
 *
 * `open` names groups (by id) the reader has opened; `keep` names nodes that
 * must stay visible on their own — the selected node, so a selection made in
 * the side panel or carried in a link is never swallowed by its group.
 */
export function clusterTopology(
  topology: Pick<Topology, 'nodes' | 'edges'>,
  appOf: ReadonlyMap<string, string>,
  { open = new Set<string>(), keep = [], threshold = CLUSTER_AT }: { open?: ReadonlySet<string>; keep?: readonly string[]; threshold?: number } = {},
): Clustered {
  if (topology.nodes.length <= threshold) return { topology, groups: new Map() }

  const buckets = new Map<string, { label: string; kind: ClusterGroup['kind']; nodes: TopologyNode[] }>()
  for (const node of topology.nodes) {
    const { key, label, kind } = groupKeyOf(node, appOf)
    let bucket = buckets.get(key)
    if (!bucket) buckets.set(key, (bucket = { label, kind, nodes: [] }))
    bucket.nodes.push(node)
  }

  const kept = new Set(keep)
  const drawnAs = new Map<string, string>()
  const groups = new Map<string, ClusterGroup>()
  const nodes: TopologyNode[] = []

  for (const [key, bucket] of buckets) {
    const id = GROUP_PREFIX + key
    // A group with a kept member opens on its own: the selected node is
    // shown among its siblings rather than as a stray beside a closed group.
    const opened = bucket.nodes.length < 2 || open.has(id) || bucket.nodes.some((n) => kept.has(n.name))
    if (opened) {
      for (const node of bucket.nodes) {
        drawnAs.set(node.name, node.name)
        nodes.push(node)
      }
      continue
    }
    const members = bucket.nodes.map((n) => n.name).sort()
    for (const name of members) drawnAs.set(name, id)
    groups.set(id, { id, label: bucket.label, kind: bucket.kind, members })
    nodes.push(groupNode(id, bucket.nodes))
  }

  const merged = new Map<string, TopologyEdge[]>()
  for (const edge of topology.edges) {
    const client = drawnAs.get(edge.client)
    const server = drawnAs.get(edge.server)
    if (!client || !server || client === server) continue
    const key = `${client}>${server}`
    const list = merged.get(key)
    if (list) list.push(edge)
    else merged.set(key, [edge])
  }
  const edges = [...merged.entries()].map(([key, list]) => {
    if (list.length === 1 && `${list[0]!.client}>${list[0]!.server}` === key) return list[0]!
    const [client, server] = key.split('>') as [string, string]
    return groupEdge(client, server, list)
  })

  return { topology: { nodes, edges }, groups }
}

function groupNode(id: string, members: TopologyNode[]): TopologyNode {
  const first = members[0]!
  const previous = members.every((m) => m.previous) ? sumRED(members.map((m) => m.previous!)) : undefined
  return {
    ...sumRED(members),
    name: id,
    kind: first.kind,
    environments: unique(members.flatMap((m) => m.environments ?? [])),
    versions: null,
    last_seen: members.reduce((latest, m) => (m.last_seen > latest ? m.last_seen : latest), first.last_seen),
    connection_type: first.connection_type,
    facet: members.every((m) => m.facet?.technology === first.facet?.technology) ? first.facet : undefined,
    previous,
  }
}

function groupEdge(client: string, server: string, list: TopologyEdge[]): TopologyEdge {
  const red = sumRED(list)
  const timeouts = list.reduce((sum, e) => sum + e.timeout_rate * e.calls, 0)
  const types = unique(list.map((e) => e.connection_type))
  const previous = list.every((e) => e.previous) ? sumRED(list.map((e) => e.previous!)) : undefined
  return {
    ...red,
    client,
    server,
    connection_type: types.length === 1 ? types[0]! : 'mixed',
    timeout_rate: red.calls > 0 ? timeouts / red.calls : 0,
    previous,
  }
}

/**
 * The RED of several series at once. Counts add. Latency cannot be added and
 * a percentile of percentiles is not a percentile, so the median is the
 * call-weighted mean of the medians and the tail is the worst member's tail —
 * a group is as slow at p95 as the slowest thing in it, which is the honest
 * reading for a node that stands for all of them.
 */
export function sumRED(list: readonly RED[]): RED {
  let calls = 0
  let errors = 0
  let cps = 0
  let p50 = 0
  const latency: Quantiles = { p50_ns: 0, p95_ns: 0, p99_ns: 0 }
  for (const r of list) {
    calls += r.calls
    errors += r.errors
    cps += r.calls_per_sec
    p50 += r.latency.p50_ns * r.calls
    latency.p95_ns = Math.max(latency.p95_ns, r.latency.p95_ns)
    latency.p99_ns = Math.max(latency.p99_ns, r.latency.p99_ns)
  }
  latency.p50_ns = calls > 0 ? p50 / calls : 0
  return { calls, errors, error_rate: calls > 0 ? errors / calls : 0, calls_per_sec: cps, latency }
}

function unique<T>(list: readonly T[]): T[] {
  return [...new Set(list)]
}
