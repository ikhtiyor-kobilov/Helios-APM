import { useEffect, useLayoutEffect, useState } from 'react'
import type { RefObject } from 'react'

/*
 * Only the rows on screen, for a trace too long to draw whole.
 *
 * A ten-thousand-span trace is ten thousand rows of buttons and bars, and a
 * browser that lays all of them out is seconds of a frozen tab before the
 * first one can be read. The waterfall rows are one fixed height, so which of
 * them are on screen is arithmetic on where the list is: the rows above and
 * below are padding of the right height, the scrollbar stays honest, and the
 * page scrolls as if every row were there.
 */

/** The height of one waterfall row, as trace.css fixes it for a windowed list. */
export const ROW_HEIGHT = 26

/** Rows drawn beyond each edge of the screen, so a fast scroll does not
 *  show a blank band before the next frame. */
const OVERSCAN = 20

export interface RowWindow {
  start: number
  end: number
}

/**
 * Which rows are on screen: `listTop` is where the list's first row is
 * relative to the top of the viewport (negative once scrolled past).
 */
export function windowRange(listTop: number, viewport: number, count: number, rowHeight = ROW_HEIGHT, overscan = OVERSCAN): RowWindow {
  if (count === 0) return { start: 0, end: 0 }
  const first = Math.floor(-listTop / rowHeight) - overscan
  const last = Math.ceil((viewport - listTop) / rowHeight) + overscan
  const start = Math.min(Math.max(0, first), count)
  const end = Math.min(count, Math.max(start, last))
  return { start, end }
}

/** The rows of `count` on screen, following the page's scroll. Disabled, it is
 *  every row. */
export function useRowWindow(list: RefObject<HTMLElement | null>, count: number, enabled: boolean): RowWindow {
  const [range, setRange] = useState<RowWindow>(() => ({ start: 0, end: enabled ? Math.min(count, 60) : count }))

  useLayoutEffect(() => {
    if (!enabled) {
      setRange({ start: 0, end: count })
      return
    }
    let frame = 0
    const measure = () => {
      frame = 0
      const top = list.current?.getBoundingClientRect().top ?? 0
      const next = windowRange(top, window.innerHeight, count)
      setRange((previous) => (previous.start === next.start && previous.end === next.end ? previous : next))
    }
    // One measurement a frame, however many scroll events the frame had.
    const schedule = () => {
      if (frame === 0) frame = requestAnimationFrame(measure)
    }
    measure()
    // Captured: the page scrolls inside the shell's content column, not the
    // document, and an element's scroll event does not bubble to the window.
    window.addEventListener('scroll', schedule, { passive: true, capture: true })
    window.addEventListener('resize', schedule)
    return () => {
      window.removeEventListener('scroll', schedule, { capture: true })
      window.removeEventListener('resize', schedule)
      if (frame !== 0) cancelAnimationFrame(frame)
    }
  }, [list, count, enabled])

  return range
}

/** Scrolls the page so that row `index` of a windowed list is in view. */
export function useScrollToRow(list: RefObject<HTMLElement | null>, index: number, enabled: boolean): void {
  useEffect(() => {
    if (!enabled || index < 0 || !list.current) return
    const top = list.current.getBoundingClientRect().top + index * ROW_HEIGHT
    // Already on screen: leave the page where the reader put it.
    if (top >= 0 && top + ROW_HEIGHT <= window.innerHeight) return
    scrollerOf(list.current).scrollBy?.({ top: top - window.innerHeight / 3 })
  }, [list, index, enabled])
}

/** The nearest ancestor that scrolls vertically, or the window when none
 *  does: in the console that is the shell's content column. */
function scrollerOf(element: HTMLElement): HTMLElement | Window {
  for (let node = element.parentElement; node; node = node.parentElement) {
    const overflow = getComputedStyle(node).overflowY
    if ((overflow === 'auto' || overflow === 'scroll') && node.scrollHeight > node.clientHeight) return node
  }
  return window
}
