import { MOTION_EVENT, prefersReducedMotion } from '../lib/motion'
import { useCallback, useEffect, useRef, useState } from 'react'

import { relink } from './layout'
import type { FlowLayout, PlacedNode } from './layout'

/*
 * Where the reader put tiers by hand, and how the map moves between
 * arrangements.
 *
 * A classic APM keeps a flow map the way it was left: a tier dragged somewhere
 * stays there on the next visit, until the reader asks for auto-arrange. Here
 * that memory is per browser, one entry per map (the page names it, e.g. the
 * environment and application), holding layout coordinates by tier name. A
 * tier that is no longer on the map is ignored, not forgotten: it may come
 * back.
 */

export type Places = ReadonlyMap<string, { x: number; y: number }>

const PREFIX = 'sirius.map.places:'

function loadPlaces(key: string | undefined): Map<string, { x: number; y: number }> {
  if (!key) return new Map()
  try {
    const raw = window.localStorage.getItem(PREFIX + key)
    if (!raw) return new Map()
    const parsed = JSON.parse(raw) as Record<string, unknown>
    const out = new Map<string, { x: number; y: number }>()
    for (const [name, at] of Object.entries(parsed)) {
      if (Array.isArray(at) && at.length === 2 && at.every((v) => typeof v === 'number' && Number.isFinite(v))) {
        out.set(name, { x: at[0] as number, y: at[1] as number })
      }
    }
    return out
  } catch {
    // Private window, storage off, or an entry from another version: the
    // automatic arrangement is a fine fallback.
    return new Map()
  }
}

function savePlaces(key: string | undefined, places: Places): void {
  if (!key) return
  try {
    if (places.size === 0) window.localStorage.removeItem(PREFIX + key)
    else window.localStorage.setItem(PREFIX + key, JSON.stringify(Object.fromEntries([...places].map(([name, at]) => [name, [at.x, at.y]]))))
  } catch {
    // Not remembered, still applied for this visit.
  }
}

/** The places for one map, read when the map changes and written on every
 *  change. Without a key they last as long as the page. */
export function usePlaces(key: string | undefined) {
  const [places, setPlacesState] = useState(() => loadPlaces(key))
  const current = useRef(key)
  useEffect(() => {
    if (current.current === key) return
    current.current = key
    setPlacesState(loadPlaces(key))
  }, [key])
  const setPlaces = useCallback(
    (next: Map<string, { x: number; y: number }>) => {
      setPlacesState(next)
      savePlaces(key, next)
    },
    [key],
  )
  return [places, setPlaces] as const
}

/** How long a tier takes to glide to a new place. */
const GLIDE_MS = 450

function positions(layout: Pick<FlowLayout, 'nodes'>): Map<string, { x: number; y: number }> {
  return new Map(layout.nodes.map((p) => [p.node.name, { x: p.x, y: p.y }]))
}

/**
 * The layout to draw: `target`, reached by gliding. When tiers change place —
 * auto-arrange, a tier dropped, a service appearing that pushes others aside —
 * each one moves from where it was drawn to its new place over GLIDE_MS,
 * easing out, and the lines follow. Fresh numbers on the same places do not
 * glide. Off (a jump) when `motion` is false.
 */
export function useGlide(target: FlowLayout, motion: boolean): FlowLayout {
  const [frame, setFrame] = useState<FlowLayout | null>(null)
  const drawn = useRef<Map<string, { x: number; y: number }>>(positions(target))

  useEffect(() => {
    const from = drawn.current
    const moves = target.nodes.some((p) => {
      const was = from.get(p.node.name)
      return was !== undefined && (Math.abs(was.x - p.x) > 0.5 || Math.abs(was.y - p.y) > 0.5)
    })
    if (!motion || !moves || typeof requestAnimationFrame === 'undefined') {
      drawn.current = positions(target)
      setFrame(null)
      return
    }
    let raf = 0
    const start = performance.now()
    const tick = (now: number) => {
      const t = Math.min(1, (now - start) / GLIDE_MS)
      const e = 1 - (1 - t) ** 3
      const nodes: PlacedNode[] = target.nodes.map((p) => {
        const was = from.get(p.node.name)
        return was ? { ...p, x: was.x + (p.x - was.x) * e, y: was.y + (p.y - was.y) * e } : p
      })
      const between = relink(target, nodes)
      // A glide cut short by the next change starts the next one from here.
      drawn.current = positions(between)
      if (t < 1) {
        setFrame(between)
        raf = requestAnimationFrame(tick)
      } else {
        drawn.current = positions(target)
        setFrame(null)
      }
    }
    raf = requestAnimationFrame(tick)
    return () => cancelAnimationFrame(raf)
  }, [target, motion])

  return frame ?? target
}

/** Whether the reader asked for less motion. */
export function useReducedMotion(): boolean {
  const [reduced, setReduced] = useState(prefersReducedMotion)
  useEffect(() => {
    const query = window.matchMedia?.('(prefers-reduced-motion: reduce)')
    const onChange = () => setReduced(prefersReducedMotion())
    query?.addEventListener?.('change', onChange)
    window.addEventListener(MOTION_EVENT, onChange)
    return () => {
      query?.removeEventListener?.('change', onChange)
      window.removeEventListener(MOTION_EVENT, onChange)
    }
  }, [])
  return reduced
}
