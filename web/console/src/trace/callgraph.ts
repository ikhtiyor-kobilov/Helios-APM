import type { CallGraphNode } from '../lib/api'

/*
 * The call tree as rows.
 *
 * The server builds the tree (a 5 000-span trace folds to at most 2 000
 * rows there); this decides which rows are on screen. A row's key is its
 * path of child indexes — a folded "other" row has no span of its own — and
 * the tree opens along the hot path: the reader lands on the heaviest work
 * without clicking, and every other branch waits closed.
 */

export interface CallGraphRow {
  key: string
  node: CallGraphNode
  depth: number
  hasChildren: boolean
  open: boolean
}

/** The keys of the rows on the hot path: the tree's default open set. */
export function hotPathKeys(roots: readonly CallGraphNode[]): Set<string> {
  const keys = new Set<string>()
  const walk = (nodes: readonly CallGraphNode[], prefix: string) => {
    nodes.forEach((node, index) => {
      const key = prefix ? `${prefix}.${index}` : String(index)
      if (node.hot_path) {
        keys.add(key)
        walk(node.children ?? [], key)
      }
    })
  }
  walk(roots, '')
  return keys
}

/** The rows a reader sees: every root, and the children of each open row. */
export function visibleCallRows(roots: readonly CallGraphNode[], open: ReadonlySet<string>): CallGraphRow[] {
  const rows: CallGraphRow[] = []
  const walk = (nodes: readonly CallGraphNode[], prefix: string, depth: number) => {
    nodes.forEach((node, index) => {
      const key = prefix ? `${prefix}.${index}` : String(index)
      const hasChildren = (node.children?.length ?? 0) > 0
      const isOpen = hasChildren && open.has(key)
      rows.push({ key, node, depth, hasChildren, open: isOpen })
      if (isOpen) walk(node.children ?? [], key, depth + 1)
    })
  }
  walk(roots, '', 0)
  return rows
}

/** The share of trace time past which a service's unexplained time is worth a
 *  hint: below it, what the instrumentation measures already tells the story. */
export const UNEXPLAINED_HINT_SHARE = 0.3
