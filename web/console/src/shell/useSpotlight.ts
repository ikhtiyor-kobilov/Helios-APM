import { useEffect } from 'react'
import type { RefObject } from 'react'

/*
 * A panel's edge lights up under the pointer.
 *
 * One listener for the whole page rather than one per panel: it finds the
 * panel under the pointer and writes the pointer's position into two custom
 * properties on it, which a gradient in primitives.css reads. Throttled to one
 * write per frame, and skipped entirely for touch, where there is no hover to
 * light anything.
 */
export function useSpotlight(root: RefObject<HTMLElement | null>, selector = '.panel, .stat') {
  useEffect(() => {
    const host = root.current
    if (!host || typeof window.matchMedia !== 'function' || !window.matchMedia('(hover: hover)').matches) return

    let pending: PointerEvent | null = null
    let frame = 0

    const flush = () => {
      frame = 0
      const event = pending
      pending = null
      if (!event) return
      const target = (event.target as Element | null)?.closest<HTMLElement>(selector)
      if (!target) return
      const box = target.getBoundingClientRect()
      target.style.setProperty('--mx', `${event.clientX - box.left}px`)
      target.style.setProperty('--my', `${event.clientY - box.top}px`)
    }

    const onMove = (event: PointerEvent) => {
      if (event.pointerType !== 'mouse') return
      pending = event
      if (!frame) frame = requestAnimationFrame(flush)
    }

    host.addEventListener('pointermove', onMove, { passive: true })
    return () => {
      host.removeEventListener('pointermove', onMove)
      cancelAnimationFrame(frame)
    }
  }, [root, selector])
}
