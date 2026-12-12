/*
 * Blast radius: everything a service's failure can reach.
 *
 * Its direct neighbours answer "who talks to it"; an incident asks the next
 * question — "if this goes down, who notices?" — and that is every caller of
 * a caller, up to the edge of the system. Downstream is the other half: the
 * places a fault in this service may really have come from.
 */

interface Link {
  client: string
  server: string
}

export interface Reach {
  /** Transitive callers — who is hit when it fails — with hops from it. */
  up: Map<string, number>
  /** Transitive dependencies — where its fault may come from — with hops. */
  down: Map<string, number>
}

export function blastRadius(edges: readonly Link[], name: string): Reach {
  return { up: walk(edges, name, (e) => [e.server, e.client]), down: walk(edges, name, (e) => [e.client, e.server]) }
}

/** Breadth first, so a service reached two ways keeps its nearest hop. */
function walk(edges: readonly Link[], start: string, dir: (e: Link) => [string, string]): Map<string, number> {
  const next = new Map<string, string[]>()
  for (const e of edges) {
    const [from, to] = dir(e)
    next.set(from, [...(next.get(from) ?? []), to])
  }
  const hops = new Map<string, number>()
  let frontier = [start]
  for (let hop = 1; frontier.length > 0; hop++) {
    const reached: string[] = []
    for (const name of frontier)
      for (const to of next.get(name) ?? []) {
        if (to === start || hops.has(to)) continue
        hops.set(to, hop)
        reached.push(to)
      }
    frontier = reached
  }
  return hops
}
