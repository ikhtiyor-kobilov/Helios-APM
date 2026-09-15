/*
 * Force-directed placement for the service map.
 *
 * Deterministic by construction: the starting positions come from a hash of
 * the node names, not from Math.random. A map that reshuffles itself on every
 * thirty-second poll is unreadable — the shape of the graph is the thing an
 * operator learns, and it has to survive a refresh.
 *
 * The simulation is O(n^2) per step. The graphs this draws are tens of
 * services, occasionally a few hundred with infrastructure nodes included, and
 * a quadtree would be more code than the frame budget asks for.
 */

export interface ForceNode {
  id: string
  /** Drawn radius in world units. Bigger nodes push harder and sit further
   *  apart, so a busy service is not buried under its neighbours. */
  radius: number
}

export interface ForceEdge {
  source: string
  target: string
  /** 0..1. Heavier edges pull their ends closer together. */
  weight?: number
}

export interface PositionedNode {
  id: string
  x: number
  y: number
  vx: number
  vy: number
  radius: number
  /** Set while a pointer is dragging the node; forces still apply to others. */
  fixed: boolean
}

export interface LayoutOptions {
  repulsion?: number
  springStrength?: number
  idealEdgeLength?: number
  gravity?: number
  damping?: number
  /** Simulation steps run before the first frame, so the map opens laid out
   *  rather than as an expanding ball. */
  warmupSteps?: number
}

/*
 * Tuned for cards rather than for circles.
 *
 * A node used to be at most 42 world units across and is now around 160. The
 * old numbers laid those out on top of each other: the ideal edge length was
 * shorter than one card was wide, so every pair of connected services
 * overlapped and the repulsion — quadratic in a gap measured from the centres —
 * could not push them apart again.
 */
const DEFAULTS: Required<LayoutOptions> = {
  repulsion: 160_000,
  springStrength: 0.055,
  idealEdgeLength: 330,
  // Weaker than before in proportion to the distances: the same pull that kept
  // a 42-unit graph together folds a 330-unit one into a pile.
  gravity: 0.009,
  damping: 0.84,
  warmupSteps: 420,
}

/** Below this total kinetic energy the layout is treated as settled and the
 *  renderer can stop stepping it. */
export const SETTLED_ENERGY = 0.05

export class ForceLayout {
  readonly nodes: PositionedNode[]
  private readonly byId = new Map<string, PositionedNode>()
  private readonly links: { a: PositionedNode; b: PositionedNode; strength: number }[] = []
  private readonly options: Required<LayoutOptions>
  private alpha = 1

  constructor(nodes: ForceNode[], edges: ForceEdge[], options: LayoutOptions = {}) {
    this.options = { ...DEFAULTS, ...options }

    // A golden-angle spiral seeded by the node's own name: stable across
    // reloads, and spread out enough that the first steps untangle rather
    // than explode.
    const golden = Math.PI * (3 - Math.sqrt(5))
    this.nodes = nodes.map((node, index) => {
      const jitter = hash01(node.id)
      const angle = index * golden + jitter * 0.7
      const radius = 180 + Math.sqrt(index + 1) * 165 + jitter * 60
      const placed: PositionedNode = {
        id: node.id,
        x: Math.cos(angle) * radius,
        y: Math.sin(angle) * radius,
        vx: 0,
        vy: 0,
        radius: node.radius,
        fixed: false,
      }
      this.byId.set(node.id, placed)
      return placed
    })

    for (const edge of edges) {
      const a = this.byId.get(edge.source)
      const b = this.byId.get(edge.target)
      // An edge to a node the topology did not list is dropped rather than
      // invented: the map must not show a service the API never reported.
      if (!a || !b || a === b) continue
      this.links.push({ a, b, strength: 0.4 + 0.6 * clamp01(edge.weight ?? 0.5) })
    }

    for (let i = 0; i < this.options.warmupSteps; i++) this.step()
  }

  get(id: string): PositionedNode | undefined {
    return this.byId.get(id)
  }

  /** True once movement has fallen below the settled threshold. */
  get settled(): boolean {
    return this.energy() < SETTLED_ENERGY
  }

  /** Advances the simulation one step and returns its kinetic energy. */
  step(): number {
    const { repulsion, springStrength, idealEdgeLength, gravity, damping } = this.options
    const nodes = this.nodes

    for (let i = 0; i < nodes.length; i++) {
      const a = nodes[i]!
      for (let j = i + 1; j < nodes.length; j++) {
        const b = nodes[j]!
        let dx = b.x - a.x
        let dy = b.y - a.y
        let distanceSq = dx * dx + dy * dy

        // Coincident nodes have no direction to separate along; nudge them
        // apart deterministically instead of dividing by zero.
        if (distanceSq < 1e-6) {
          dx = (hash01(a.id + b.id) - 0.5) * 0.1 || 0.05
          dy = (hash01(b.id + a.id) - 0.5) * 0.1 || 0.05
          distanceSq = dx * dx + dy * dy
        }

        const distance = Math.sqrt(distanceSq)
        // Radii enter the denominator so two large nodes repel as if they were
        // already touching at their edges rather than at their centres.
        const gap = Math.max(distance - (a.radius + b.radius) * 0.5, 6)
        const force = repulsion / (gap * gap)
        const fx = (dx / distance) * force
        const fy = (dy / distance) * force

        a.vx -= fx
        a.vy -= fy
        b.vx += fx
        b.vy += fy
      }
    }

    for (const link of this.links) {
      const { a, b } = link
      const dx = b.x - a.x
      const dy = b.y - a.y
      const distance = Math.sqrt(dx * dx + dy * dy) || 1e-3
      const displacement = distance - idealEdgeLength
      const force = displacement * springStrength * link.strength
      const fx = (dx / distance) * force
      const fy = (dy / distance) * force

      a.vx += fx
      a.vy += fy
      b.vx -= fx
      b.vy -= fy
    }

    let energy = 0
    for (const node of nodes) {
      if (node.fixed) {
        node.vx = 0
        node.vy = 0
        continue
      }

      // Pull toward the origin, so a disconnected component drifts back into
      // the viewport instead of leaving on its own.
      node.vx -= node.x * gravity
      node.vy -= node.y * gravity

      node.vx *= damping
      node.vy *= damping

      const step = Math.hypot(node.vx, node.vy) * this.alpha
      if (step > MAX_STEP) {
        const scale = MAX_STEP / step
        node.vx *= scale
        node.vy *= scale
      }

      node.x += node.vx * this.alpha
      node.y += node.vy * this.alpha
      energy += node.vx * node.vx + node.vy * node.vy
    }

    this.alpha = Math.max(this.alpha * ALPHA_DECAY, ALPHA_MIN)
    return energy
  }

  energy(): number {
    let energy = 0
    for (const node of this.nodes) energy += node.vx * node.vx + node.vy * node.vy
    return energy
  }

  /** Puts movement back into a settled layout, after a drag or a resize. */
  reheat(alpha = 0.55): void {
    this.alpha = Math.max(this.alpha, alpha)
  }

  /** The world-space box the nodes occupy, including their radii. */
  bounds(padding = 40): { minX: number; minY: number; maxX: number; maxY: number } {
    if (this.nodes.length === 0) {
      return { minX: -padding, minY: -padding, maxX: padding, maxY: padding }
    }
    let minX = Infinity
    let minY = Infinity
    let maxX = -Infinity
    let maxY = -Infinity
    for (const node of this.nodes) {
      minX = Math.min(minX, node.x - node.radius)
      minY = Math.min(minY, node.y - node.radius)
      maxX = Math.max(maxX, node.x + node.radius)
      maxY = Math.max(maxY, node.y + node.radius)
    }
    return { minX: minX - padding, minY: minY - padding, maxX: maxX + padding, maxY: maxY + padding }
  }

  /** The node under a world-space point, or null. Nearest wins where discs
   *  overlap. */
  hit(x: number, y: number, slack = 6): PositionedNode | null {
    let best: PositionedNode | null = null
    let bestDistance = Infinity
    for (const node of this.nodes) {
      const distance = Math.hypot(node.x - x, node.y - y)
      if (distance <= node.radius + slack && distance < bestDistance) {
        best = node
        bestDistance = distance
      }
    }
    return best
  }
}

const ALPHA_DECAY = 0.994
const ALPHA_MIN = 0.06
// In proportion to the new distances. A step cap tuned for a 42-unit node is a
// speed limit of a sixth of a card per frame, which turns settling into a
// visible crawl on any graph big enough to need it.
const MAX_STEP = 60

function clamp01(value: number): number {
  return value < 0 ? 0 : value > 1 ? 1 : value
}

/** A stable 0..1 from a string — FNV-1a, which is short, has no dependencies
 *  and spreads short names like "auth" and "api" well enough to break the
 *  symmetry of the initial spiral. */
export function hash01(text: string): number {
  let hash = 0x811c9dc5
  for (let i = 0; i < text.length; i++) {
    hash ^= text.charCodeAt(i)
    hash = Math.imul(hash, 0x01000193) >>> 0
  }
  return hash / 0xffffffff
}
