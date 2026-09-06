/*
 * Turning flat stacks into a flamegraph.
 *
 * The API sends one row per distinct stack with its value; the tree is built
 * here rather than server-side because the same rows are what the
 * top-functions table needs, and building both from one fetch is what lets the
 * two views switch without a round trip.
 *
 * Everything here is pure. The component draws rectangles from what these
 * functions return and holds no arithmetic of its own.
 */

import type { FlameRow } from '../lib/api'
import { formatCount, formatDurationNs } from '../lib/format'

export interface FlameNode {
  name: string
  /** The value of this frame and everything it called. */
  value: number
  /** The value attributed to this frame itself — the leaf samples. */
  self: number
  depth: number
  /** Where the frame sits under the root, as fractions of the root's value.
   *  A zoom is a re-scale of these, not a rebuild of the tree. */
  start: number
  end: number
  children: FlameNode[]
}

export interface FunctionStat {
  name: string
  self: number
  total: number
}

export const ROOT_FRAME = 'all'

interface Builder {
  name: string
  value: number
  self: number
  children: Map<string, Builder>
}

function emptyBuilder(name: string): Builder {
  return { name, value: 0, self: 0, children: new Map() }
}

/** Builds the tree. Rows with a non-positive value are ignored: a zero-weight
 *  stack draws a rectangle of no width and pushes its siblings sideways. */
export function buildFlameTree(rows: readonly FlameRow[] | null): FlameNode {
  const root = emptyBuilder(ROOT_FRAME)

  for (const row of rows ?? []) {
    if (!row || row.value <= 0 || !row.stack?.length) continue

    root.value += row.value
    let node = root
    for (const frame of row.stack) {
      let child = node.children.get(frame)
      if (!child) {
        child = emptyBuilder(frame)
        node.children.set(frame, child)
      }
      child.value += row.value
      node = child
    }
    // The last frame is where the samples were actually taken.
    node.self += row.value
  }

  return position(root, 0, 0, root.value)
}

/** Assigns depth and horizontal extents, widest child first.
 *
 *  Sorting by value rather than by name means the eye lands on the expensive
 *  subtree first; ties break on the name so a refetch of identical data cannot
 *  reshuffle the picture. */
function position(node: Builder, depth: number, start: number, rootValue: number): FlameNode {
  const width = rootValue > 0 ? node.value / rootValue : 0
  const out: FlameNode = {
    name: node.name,
    value: node.value,
    self: node.self,
    depth,
    start,
    end: start + width,
    children: [],
  }

  const children = [...node.children.values()].sort(
    (a, b) => b.value - a.value || a.name.localeCompare(b.name),
  )

  let cursor = start
  for (const child of children) {
    out.children.push(position(child, depth + 1, cursor, rootValue))
    cursor += rootValue > 0 ? child.value / rootValue : 0
  }
  return out
}

/** Every node in draw order: parents before children, left to right. */
export function flatten(node: FlameNode): FlameNode[] {
  const out: FlameNode[] = [node]
  for (const child of node.children) out.push(...flatten(child))
  return out
}

/** Ranks frames by the time spent in them.
 *
 *  `self` is what the frame did; `total` is what it and its callees did, and a
 *  frame appearing twice in one stack — recursion — counts once toward its own
 *  total, or a recursive call would look like it took several times the whole
 *  profile. */
export function topFunctions(rows: readonly FlameRow[] | null, limit = 25): FunctionStat[] {
  const stats = new Map<string, FunctionStat>()

  const statFor = (name: string): FunctionStat => {
    let stat = stats.get(name)
    if (!stat) {
      stat = { name, self: 0, total: 0 }
      stats.set(name, stat)
    }
    return stat
  }

  for (const row of rows ?? []) {
    if (!row || row.value <= 0 || !row.stack?.length) continue

    for (const frame of new Set(row.stack)) statFor(frame).total += row.value
    statFor(row.stack[row.stack.length - 1]).self += row.value
  }

  return [...stats.values()]
    .sort((a, b) => b.self - a.self || b.total - a.total || a.name.localeCompare(b.name))
    .slice(0, limit)
}

/** The share of the profile one value accounts for, against the API's own
 *  total rather than the rows it sent: the rows are truncated by design. */
export function shareOf(value: number, total: number): number {
  if (!Number.isFinite(value) || !Number.isFinite(total) || total <= 0) return 0
  return value / total
}

/** Splits a frame into the function and the source location the decoder packed
 *  into it, so the picture can show the short name and the tooltip the rest. */
export function splitFrame(frame: string): { name: string; location: string } {
  const open = frame.lastIndexOf(' (')
  if (open < 0 || !frame.endsWith(')')) return { name: frame, location: '' }
  return { name: frame.slice(0, open), location: frame.slice(open + 2, -1) }
}

/** Renders a sample value in its own unit.
 *
 *  pprof units are the profiler's, not ours: "nanoseconds" is time,
 *  "bytes" is memory, and everything else is a count of something the runtime
 *  named. An unknown unit is shown as a plain number with its unit beside it
 *  rather than converted by a guess. */
export function formatProfileValue(value: number, unit: string): string {
  if (!Number.isFinite(value)) return '—'

  switch (unit) {
    case 'nanoseconds':
      return formatDurationNs(value)
    case 'bytes':
      return formatBytes(value)
    case 'count':
    case '':
      return formatCount(value)
    default:
      return `${formatCount(value)} ${unit}`
  }
}

const BYTE_UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB'] as const

function formatBytes(value: number): string {
  let scaled = value
  let unit = 0
  while (Math.abs(scaled) >= 1024 && unit < BYTE_UNITS.length - 1) {
    scaled /= 1024
    unit += 1
  }
  return unit === 0 ? `${scaled} B` : `${scaled.toFixed(1)} ${BYTE_UNITS[unit]}`
}
