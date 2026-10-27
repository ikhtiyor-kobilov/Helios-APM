import { useMemo, useState } from 'react'

import { allFolders, ancestorsOf, metricTree } from './tree'
import type { MetricNode } from './tree'

/*
 * The metric browser: names folded at their dots (tree.ts). A folder opens in
 * place; the metric on screen keeps its folders open, and a search opens every
 * folder it matched in — a search that hides its own results behind closed
 * folders has found nothing.
 */
/** Up to this many metrics the tree starts open: folding is for the list
 *  too long to read, and a short one behind closed folders is just hidden. */
const OPEN_BELOW = 40

export function MetricTree({
  names,
  selected,
  searching,
  onPick,
}: {
  names: readonly string[]
  selected: string
  /** A filter is typed: everything it matched is shown open. */
  searching: boolean
  onPick: (name: string) => void
}) {
  const tree = useMemo(() => metricTree(names), [names])
  // What the reader opened or closed, by path; the rest follow `starts`.
  const [toggled, setToggled] = useState<Record<string, boolean>>({})
  const starts = useMemo(
    () => new Set(searching || names.length <= OPEN_BELOW ? allFolders(tree) : ancestorsOf(tree, selected)),
    [tree, names.length, searching, selected],
  )
  const isOpen = (path: string) => toggled[path] ?? starts.has(path)
  const toggle = (path: string) => setToggled((previous) => ({ ...previous, [path]: !isOpen(path) }))

  return (
    <ul className="metric-tree" role="tree">
      {tree.map((node) => (
        <Node key={key(node)} node={node} depth={0} selected={selected} isOpen={isOpen} onToggle={toggle} onPick={onPick} />
      ))}
    </ul>
  )
}

function key(node: MetricNode): string {
  return node.kind === 'folder' ? `f:${node.path}` : `m:${node.name}`
}

function Node({
  node,
  depth,
  selected,
  isOpen,
  onToggle,
  onPick,
}: {
  node: MetricNode
  depth: number
  selected: string
  isOpen: (path: string) => boolean
  onToggle: (path: string) => void
  onPick: (name: string) => void
}) {
  const indent = { paddingInlineStart: `${depth * 14}px` }
  if (node.kind === 'leaf') {
    const active = node.name === selected
    return (
      <li role="treeitem" aria-selected={active}>
        <button
          type="button"
          className={active ? 'metric-name metric-name-active' : 'metric-name'}
          style={indent}
          aria-label={node.name}
          title={node.name}
          onClick={() => onPick(node.name)}
        >
          {node.label}
        </button>
      </li>
    )
  }

  const open = isOpen(node.path)
  return (
    <li role="treeitem" aria-expanded={open}>
      <button type="button" className="metric-folder" style={indent} title={node.path} onClick={() => onToggle(node.path)}>
        <span className="metric-folder-caret" aria-hidden="true">
          {open ? '▾' : '▸'}
        </span>
        <span className="metric-folder-label">{node.label}</span>
        <span className="metric-folder-count">{node.count}</span>
      </button>
      {open && (
        <ul role="group">
          {node.children.map((child) => (
            <Node
              key={key(child)}
              node={child}
              depth={depth + 1}
              selected={selected}
              isOpen={isOpen}
              onToggle={onToggle}
              onPick={onPick}
            />
          ))}
        </ul>
      )}
    </li>
  )
}
