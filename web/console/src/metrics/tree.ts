/*
 * The metric browser's tree: metric names folded at their dots, the way
 * a classic APM's Metric Browser folds its paths.
 *
 * OpenTelemetry names are namespaces — http.server.request.duration,
 * jvm.memory.used — and five hundred of them in one flat column is a list
 * only the person who named them can use. Folded, the first screen is a dozen
 * namespaces, and the way to a metric is the way its name reads.
 *
 * A chain of folders with one folder each is one row ("http.server", not
 * "http" then "server"), and a folder with one metric in it is that metric
 * ("pool3.used"): a click that only opens another single row is a click that
 * answered nothing.
 */

export interface MetricFolder {
  kind: 'folder'
  /** The path to here, dot-joined: the folder's identity for open/closed. */
  path: string
  label: string
  children: MetricNode[]
  /** Metrics anywhere below. */
  count: number
}

export interface MetricLeaf {
  kind: 'leaf'
  /** The full metric name, what is charted. */
  name: string
  label: string
}

export type MetricNode = MetricFolder | MetricLeaf

interface Trie {
  children: Map<string, Trie>
  /** The full name when a metric ends here. */
  metric?: string
}

export function metricTree(names: readonly string[]): MetricNode[] {
  const root: Trie = { children: new Map() }
  for (const name of names) {
    let node = root
    for (const segment of name.split('.')) {
      let next = node.children.get(segment)
      if (!next) {
        next = { children: new Map() }
        node.children.set(segment, next)
      }
      node = next
    }
    node.metric = name
  }
  return build(root, '')
}

function build(trie: Trie, prefix: string): MetricNode[] {
  const folders: MetricFolder[] = []
  const leaves: MetricLeaf[] = []
  for (const [segment, child] of trie.children) {
    const path = prefix ? `${prefix}.${segment}` : segment
    if (child.children.size === 0) {
      leaves.push({ kind: 'leaf', name: child.metric!, label: segment })
      continue
    }
    let label = segment
    let node = child
    let at = path
    // Fold a chain of single folders into one row.
    while (node.metric === undefined && node.children.size === 1) {
      const [nextSegment, next] = [...node.children][0]!
      if (next.children.size === 0) break
      label = `${label}.${nextSegment}`
      at = `${at}.${nextSegment}`
      node = next
    }
    const children = build(node, at)
    // A folder holding one metric and nothing else is that metric: a click
    // that opens a folder to show a single row answered nothing.
    if (node.metric === undefined && children.length === 1 && children[0]!.kind === 'leaf') {
      leaves.push({ ...children[0]!, label: `${label}.${children[0]!.label}` })
      continue
    }
    // A name that is also a namespace (http.server and http.server.duration)
    // is a leaf inside its own folder, first.
    if (node.metric !== undefined) children.unshift({ kind: 'leaf', name: node.metric, label: at.split('.').pop()! })
    folders.push({ kind: 'folder', path: at, label, children, count: countLeaves(children) })
  }
  folders.sort((a, b) => a.label.localeCompare(b.label))
  leaves.sort((a, b) => a.label.localeCompare(b.label))
  return [...folders, ...leaves]
}

function countLeaves(nodes: readonly MetricNode[]): number {
  return nodes.reduce((sum, node) => sum + (node.kind === 'leaf' ? 1 : node.count), 0)
}

/** The folders a metric sits in, so the tree opens on the one being shown. */
export function ancestorsOf(nodes: readonly MetricNode[], name: string): string[] {
  for (const node of nodes) {
    if (node.kind === 'leaf') {
      if (node.name === name) return []
      continue
    }
    const below = ancestorsOf(node.children, name)
    if (below.length > 0 || node.children.some((child) => child.kind === 'leaf' && child.name === name)) {
      return [node.path, ...below]
    }
  }
  return []
}

/** Every folder's path, for a search that should show all it matched. */
export function allFolders(nodes: readonly MetricNode[]): string[] {
  return nodes.flatMap((node) => (node.kind === 'folder' ? [node.path, ...allFolders(node.children)] : []))
}
