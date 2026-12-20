import type { DashboardPanel } from '../lib/api'

/** The panels with the one at `index` moved `by` places, kept in bounds. */
export function movePanel(panels: readonly DashboardPanel[], index: number, by: -1 | 1): DashboardPanel[] {
  const to = index + by
  if (to < 0 || to >= panels.length) return [...panels]
  const next = [...panels]
  ;[next[index], next[to]] = [next[to]!, next[index]!]
  return next
}
