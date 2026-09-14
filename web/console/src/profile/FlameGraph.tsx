import { useMemo, useState } from 'react'

import { formatPercent } from '../lib/format'
import type { FlameNode } from './flame'
import { ROOT_FRAME, flatten, formatProfileValue, shareOf, splitFrame } from './flame'
import './flame.css'
import { useT } from '../i18n/I18nProvider'

/*
 * The flamegraph.
 *
 * Drawn as positioned DOM nodes rather than SVG: every frame is a button, so
 * focus, hover, keyboard navigation and text truncation are the browser's job
 * and not ours. At a few thousand frames the difference in rendering cost is
 * not measurable, and the difference in accessibility is the whole thing.
 *
 * Clicking a frame zooms into it. Zooming is a re-scale of the extents the
 * tree already carries, so it costs no rebuild and cannot disagree with the
 * numbers beside it.
 */

const ROW_HEIGHT = 20

export interface FlameGraphProps {
  root: FlameNode
  /** The profile's own total, which may exceed the root when the API cut the
   *  tail: percentages are computed against it so they do not inflate. */
  total: number
  unit: string
}

export function FlameGraph({ root, total, unit }: FlameGraphProps) {
  const t = useT()
  const [focus, setFocus] = useState<FlameNode>(root)

  // A refetch replaces the tree, and a focus pointing into the old one would
  // silently freeze the picture.
  const current = useMemo(() => findByPath(root, pathOf(focus)) ?? root, [root, focus])
  const nodes = useMemo(() => flatten(current), [current])
  const span = current.end - current.start || 1
  const trail = useMemo(() => ancestorsOf(root, current), [root, current])

  if (root.value <= 0) return null

  return (
    <div className="flame">
      <nav className="flame-trail" aria-label={t('flame.zoom')}>
        {trail.map((node, index) => (
          <button
            type="button"
            key={`${node.name}-${node.depth}`}
            className="flame-crumb"
            disabled={index === trail.length - 1}
            onClick={() => setFocus(node)}
          >
            {node.name === ROOT_FRAME ? t('flame.wholeProfile') : splitFrame(node.name).name}
          </button>
        ))}
      </nav>

      <div
        className="flame-canvas"
        style={{ height: `${depthOf(current) * ROW_HEIGHT}px` }}
        role="tree"
        aria-label={t('flame.label')}
      >
        {nodes.map((node) => {
          const { name, location } = splitFrame(node.name)
          const width = ((node.end - node.start) / span) * 100
          return (
            <button
              type="button"
              key={`${node.depth}-${node.start}-${node.name}`}
              className="flame-frame"
              role="treeitem"
              aria-level={node.depth - current.depth + 1}
              style={{
                left: `${((node.start - current.start) / span) * 100}%`,
                width: `${width}%`,
                top: `${(node.depth - current.depth) * ROW_HEIGHT}px`,
                // The hue carries depth, not identity: a flamegraph coloured
                // by function name invites the reader to compare two frames
                // that merely hash alike.
                background: `hsl(${(28 + node.depth * 9) % 360} 70% 46% / 0.55)`,
              }}
              title={`${node.name}\n${formatProfileValue(node.value, unit)} total, ${formatProfileValue(
                node.self,
                unit,
              )} self (${formatPercent(shareOf(node.value, total))})`}
              onClick={() => setFocus(node)}
            >
              {/* Below a few percent there is no room for text, and a clipped
                  label reads as a different function. */}
              {width > 4 && <span className="flame-label">{name}</span>}
              <span className="sr-only">
                {name} {location} {formatProfileValue(node.value, unit)}
              </span>
            </button>
          )
        })}
      </div>
    </div>
  )
}

function depthOf(node: FlameNode): number {
  let deepest = 1
  for (const child of node.children) deepest = Math.max(deepest, 1 + depthOf(child))
  return deepest
}

/** The frame names from the root down to a node, which is how a focus survives
 *  a refetch: the object identity does not, the path does. */
function pathOf(node: FlameNode): string[] {
  return node.name === ROOT_FRAME ? [] : [node.name]
}

function findByPath(root: FlameNode, path: string[]): FlameNode | null {
  if (path.length === 0) return root
  for (const node of flatten(root)) {
    if (node.name === path[0]) return node
  }
  return null
}

function ancestorsOf(root: FlameNode, target: FlameNode): FlameNode[] {
  const trail: FlameNode[] = []

  const walk = (node: FlameNode): boolean => {
    trail.push(node)
    if (node === target) return true
    for (const child of node.children) {
      if (walk(child)) return true
    }
    trail.pop()
    return false
  }

  return walk(root) ? trail : [root]
}
