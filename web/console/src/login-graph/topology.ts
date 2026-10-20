/*
 * The service graph drawn behind the login form, as data.
 *
 * It is an illustration, and it is generated, not loaded: the page is shown
 * to somebody who is not signed in, so it can know nothing about their
 * estate. What it can do is look like one — a couple of gateways in front,
 * a handful of core services each with its own cluster of smaller services
 * and replicas, shared databases between the clusters, and third parties far
 * behind — rather than a uniform ball of dots.
 *
 * Seeded, so the same picture comes back on every visit and a test can pin
 * its shape. No WebGL here: the scene copies these arrays into buffers.
 */

export type Vec3 = [number, number, number]

/** Ordered by how much they matter in the picture; the number is what the
 *  shaders branch on, so the order is part of the contract with scene.ts. */
export const KIND = {
  instance: 0,
  service: 1,
  core: 2,
  gateway: 3,
  database: 4,
  external: 5,
} as const

export type NodeKind = keyof typeof KIND

export interface GraphNode {
  name: string
  kind: NodeKind
  position: Vec3
  /** Sprite size in world units, halo included. */
  size: number
  /** Breathing: radians per second and starting angle, so no two nodes pulse
   *  in step. */
  rate: number
  phase: number
  /** Seconds after the scene opens at which this node lights. Nearest the
   *  gateways first, so the graph switches on the way traffic enters it. */
  born: number
}

export interface GraphEdge {
  /** The caller. Traffic runs from → to; a failure runs back to → from. */
  from: number
  to: number
  /** 0..1: how busy the connection is — its brightness and particle count. */
  weight: number
  /** The quadratic control point's offset from the midpoint: a slight curve
   *  so the lines read as connections, not as a wireframe. */
  bend: Vec3
}

/** The services the page names. The labels hang off these, and the golden
 *  routes run through them, so they are placed on purpose. */
export interface Named {
  gateway: number
  edge: number
  auth: number
  orders: number
  payment: number
  catalog: number
  search: number
  postgres: number
  redis: number
}

export interface Topology {
  nodes: GraphNode[]
  edges: GraphEdge[]
  named: Named
  /** Golden routes: the nodes in calling order, and the edges between them. */
  routes: { path: number[]; edges: number[] }[]
  /** Nodes a failure may start at: services, never a replica or a third
   *  party — an outage there has no dependents worth drawing. */
  failable: number[]
}

/** mulberry32: small, fast, and identical in every browser — Math.random()
 *  cannot be seeded and would give every visitor a different picture. */
export function rng(seed: number): () => number {
  let a = seed >>> 0
  return () => {
    a = (a + 0x6d2b79f5) >>> 0
    let t = a
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
}

const SIZE: Record<NodeKind, number> = {
  instance: 0.34,
  service: 0.72,
  core: 1.25,
  gateway: 1.6,
  database: 2.1,
  external: 0.62,
}

const SERVICE_NAMES = [
  'cart', 'checkout', 'ledger', 'pricing', 'shipping', 'billing', 'profile', 'session',
  'ratings', 'media', 'mailer', 'fraud', 'tax', 'quota', 'feed', 'geo', 'audit', 'invoice',
  'refunds', 'wallet', 'stock', 'reco', 'tokens', 'export', 'webhook', 'ingest', 'thumbs',
  'locale', 'promo', 'loyalty', 'reports', 'scheduler', 'indexer', 'presence', 'chat', 'kyc',
]
const EXTERNAL_NAMES = ['stripe', 'twilio', 'sendgrid', 's3', 'maps', 'okta', 'segment', 'slack']

export interface Density {
  /** Services per core cluster. */
  services: number
  /** Replicas per service. */
  instances: number
  externals: number
}

export function buildTopology(seed: number, density: Density): Topology {
  const random = rng(seed)
  const between = (lo: number, hi: number) => lo + (hi - lo) * random()
  const nodes: GraphNode[] = []
  const edges: GraphEdge[] = []
  const linked = new Set<string>()

  const add = (name: string, kind: NodeKind, position: Vec3): number => {
    nodes.push({
      name,
      kind,
      position,
      size: SIZE[kind] * between(0.85, 1.15),
      rate: between(0.6, 1.9),
      phase: between(0, Math.PI * 2),
      born: 0,
    })
    return nodes.length - 1
  }
  const link = (from: number, to: number, weight: number) => {
    const key = `${from}>${to}`
    if (from === to || linked.has(key) || linked.has(`${to}>${from}`)) return
    linked.add(key)
    const [a, b] = [nodes[from]!.position, nodes[to]!.position]
    const span = Math.hypot(b[0] - a[0], b[1] - a[1], b[2] - a[2])
    const lift = span * between(0.06, 0.16)
    edges.push({ from, to, weight, bend: [between(-0.5, 0.5) * lift, lift * (random() < 0.5 ? -1 : 1), between(-0.5, 0.5) * lift] })
  }
  const near = (c: Vec3, r: number, flat = 0.55): Vec3 => {
    // A point in a flattened shell round c: a cluster wider than it is tall
    // reads as a layer of a system, a sphere as a molecule.
    const th = between(0, Math.PI * 2)
    const ph = Math.acos(between(-1, 1))
    const d = r * Math.cbrt(between(0.35, 1))
    return [c[0] + d * Math.sin(ph) * Math.cos(th), c[1] + d * Math.cos(ph) * flat, c[2] + d * Math.sin(ph) * Math.sin(th)]
  }

  // The front: the two ways in. Placed, not drawn from the generator,
  // because the labels hang off them and must land in the open picture.
  const gateway = add('api-gateway', 'gateway', [-1.6, 0.6, 4.2])
  const edge = add('edge-gateway', 'gateway', [2.8, -2.4, 2.6])

  // Core services: the centres of the clusters, spread through the depth so
  // the graph has a foreground, a middle and a distance.
  const CORE: [keyof Named, Vec3][] = [
    ['auth', [-5.2, 2.6, 0.6]],
    ['orders', [1.4, 3.4, -1.8]],
    ['payment', [6.4, 1.2, -0.4]],
    ['catalog', [-3.0, -3.6, -2.4]],
    ['search', [3.8, -4.4, -5.6]],
  ]
  const extraCores = ['users', 'inventory', 'notify', 'analytics']
  const named: Partial<Named> = { gateway, edge }
  const cores: number[] = []
  for (const [name, at] of CORE) {
    const id = add(`${name}-service`, 'core', at)
    named[name] = id
    cores.push(id)
  }
  for (const name of extraCores) {
    // Further back and to the sides: the middle distance.
    let at: Vec3
    do at = [between(-13, 13), between(-6, 6), between(-15, -6)]
    while (cores.some((c) => dist(nodes[c]!.position, at) < 6))
    cores.push(add(`${name}-service`, 'core', at))
  }

  // Shared stores between the clusters.
  const postgres = add('postgresql', 'database', [3.6, -0.4, -3.4])
  const redis = add('redis', 'database', [-0.6, -1.6, -6.4])
  const dbs = [postgres, redis, add('kafka', 'database', [-8.6, -1.2, -9]), add('clickhouse', 'database', [9.6, 3.8, -10])]
  named.postgres = postgres
  named.redis = redis

  // Each core gets a cluster of services, and each service its replicas.
  let nameAt = 0
  const services: number[] = []
  for (const core of cores) {
    const centre = nodes[core]!.position
    for (let i = 0; i < density.services; i++) {
      const id = add(SERVICE_NAMES[nameAt++ % SERVICE_NAMES.length]!, 'service', near(centre, between(2.2, 3.6)))
      services.push(id)
      link(core, id, between(0.45, 0.8))
      for (let j = 0; j < density.instances; j++) {
        const pod = add(`${nodes[id]!.name}-${j + 1}`, 'instance', near(nodes[id]!.position, between(0.6, 1.2), 0.8))
        link(id, pod, between(0.12, 0.25))
      }
    }
  }

  // Calls between services of one cluster, and to the nearest store.
  for (const id of services) {
    if (random() < 0.35) {
      const peer = nearest(nodes, services, id)
      if (peer !== undefined) link(id, peer, between(0.3, 0.55))
    }
    if (random() < 0.4) link(id, nearest(nodes, dbs, id)!, between(0.35, 0.6))
  }

  // The front door fans out to the cores; the cores call each other.
  for (const core of cores) link(random() < 0.6 ? gateway : edge, core, between(0.7, 1))
  for (const core of cores) {
    const other = cores[Math.floor(random() * cores.length)]!
    link(core, other, between(0.5, 0.75))
  }

  // Third parties: small, dim and far behind everything.
  for (let i = 0; i < density.externals; i++) {
    const id = add(EXTERNAL_NAMES[i % EXTERNAL_NAMES.length]!, 'external', [between(-18, 18), between(-8, 8), between(-26, -18)])
    link(services[Math.floor(random() * services.length)] ?? cores[0]!, id, between(0.2, 0.35))
  }

  // The routes the golden requests take, and the edges that carry them.
  // Linked explicitly so they exist whatever the generator drew.
  const routeNodes = [
    [gateway, named.auth!, named.orders!, named.payment!, postgres],
    [edge, named.catalog!, named.search!, redis],
  ]
  const routes = routeNodes.map((path) => ({
    path,
    edges: path.slice(1).map((to, i) => {
      const from = path[i]!
      link(from, to, 0.9)
      return edges.findIndex((e) => (e.from === from && e.to === to) || (e.from === to && e.to === from))
    }),
  }))

  // Light the graph outwards from the gateways, by hops.
  const hops = distances(nodes.length, edges, [gateway, edge])
  const deepest = Math.max(1, ...hops.filter(Number.isFinite))
  nodes.forEach((node, i) => {
    const h = Number.isFinite(hops[i]!) ? hops[i]! : deepest
    node.born = 0.1 + (h / deepest) * 1.1 + random() * 0.15
  })

  return {
    nodes,
    edges,
    named: named as Named,
    routes,
    failable: nodes.flatMap((n, i) => (n.kind === 'service' || n.kind === 'core' ? [i] : [])),
  }
}

function dist(a: Vec3, b: Vec3): number {
  return Math.hypot(a[0] - b[0], a[1] - b[1], a[2] - b[2])
}

function nearest(nodes: GraphNode[], among: number[], to: number): number | undefined {
  let best: number | undefined
  let bestD = Infinity
  for (const i of among) {
    if (i === to) continue
    const d = dist(nodes[i]!.position, nodes[to]!.position)
    if (d < bestD) [best, bestD] = [i, d]
  }
  return best
}

/** Hop count from any of `from`, ignoring direction. */
function distances(count: number, edges: GraphEdge[], from: number[]): number[] {
  const out = new Array<number>(count).fill(Infinity)
  const next: number[][] = Array.from({ length: count }, () => [])
  for (const e of edges) {
    next[e.from]!.push(e.to)
    next[e.to]!.push(e.from)
  }
  let frontier = from
  for (const f of from) out[f] = 0
  for (let h = 1; frontier.length; h++) {
    const seen: number[] = []
    for (const n of frontier) for (const m of next[n]!) if (out[m] === Infinity) (out[m] = h), seen.push(m)
    frontier = seen
  }
  return out
}

export interface Cascade {
  origin: number
  /** Per node: how many hops from the failure it is reached, or -1. */
  nodeHops: Int8Array
  /** Per edge: the hop of the callee the wave leaves from, or -1. */
  edgeHops: Int8Array
  depth: number
}

/**
 * Who feels a failure at `origin`: its callers, then theirs — the direction a
 * real outage spreads, which is the one an RCA walks back along. A few
 * callers per hop rather than all of them, so the wave reads as a path
 * through the graph and not as the graph turning red.
 */
export function cascade(topology: Topology, origin: number, random: () => number, maxDepth = 3, perHop = 2): Cascade {
  const { nodes, edges } = topology
  const nodeHops = new Int8Array(nodes.length).fill(-1)
  const edgeHops = new Int8Array(edges.length).fill(-1)
  const callers: number[][] = Array.from({ length: nodes.length }, () => [])
  edges.forEach((e, i) => {
    if (nodes[e.from]!.kind !== 'instance' && nodes[e.from]!.kind !== 'external') callers[e.to]!.push(i)
  })
  nodeHops[origin] = 0
  let frontier = [origin]
  let depth = 0
  for (let hop = 1; hop <= maxDepth && frontier.length; hop++) {
    const reached: number[] = []
    for (const n of frontier) {
      const options = callers[n]!.filter((i) => nodeHops[edges[i]!.from] === -1)
      // A seeded shuffle, then the first few: varied routes, same every run.
      for (let i = options.length - 1; i > 0; i--) {
        const j = Math.floor(random() * (i + 1))
        ;[options[i], options[j]] = [options[j]!, options[i]!]
      }
      for (const i of options.slice(0, perHop)) {
        const caller = edges[i]!.from
        if (nodeHops[caller] !== -1) continue
        nodeHops[caller] = hop
        edgeHops[i] = hop - 1
        reached.push(caller)
      }
    }
    if (reached.length) depth = hop
    frontier = reached
  }
  return { origin, nodeHops, edgeHops, depth }
}
