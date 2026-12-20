import type { TopologyNode } from '../lib/api'
import { UNASSIGNED_APP } from '../lib/app'

/*
 * What an application's map says about the nodes at its edge.
 *
 * A service of another application is drawn because the application talks to
 * it, so it carries that application's name and is dimmed: it is where this
 * application ends, not part of it. A database without peer.service is named
 * after its engine, and "postgresql" alone does not say which one — the names
 * of the databases the application calls on it do.
 *
 * Labels only: a node's name stays what selection, links and the URL use.
 */

type Translate = (key: string, vars?: Record<string, string | number>) => string

/** How many database names a label lists before it counts them instead. */
const shownDatabases = 2

export function appDecor(
  nodes: readonly TopologyNode[],
  t: Translate,
  /** Retired services that still send: drawn dimmed and named as retired,
   *  since retiring one is saying it should not be part of the picture. */
  retired?: ReadonlySet<string>,
): { labels: Map<string, string>; lit: string[]; muted: string[] } {
  const labels = new Map<string, string>()
  const lit: string[] = []
  const muted: string[] = []
  for (const node of nodes) {
    if (retired?.has(node.name)) {
      muted.push(node.name)
      labels.set(node.name, `${node.name} · ${t('map.retired')}`)
      continue
    }
    if (node.boundary) {
      muted.push(node.name)
      const owner = node.application === UNASSIGNED_APP ? t('map.unassigned') : node.application
      if (owner) labels.set(node.name, `${node.name} · ${owner}`)
      continue
    }
    lit.push(node.name)
    const databases = node.databases ?? []
    if (databases.length > shownDatabases) {
      labels.set(node.name, `${node.name} · ${t('map.dbCount', { count: databases.length })}`)
    } else if (databases.length > 0) {
      labels.set(node.name, `${node.name} · ${databases.join(', ')}`)
    }
  }
  return { labels, lit, muted }
}
