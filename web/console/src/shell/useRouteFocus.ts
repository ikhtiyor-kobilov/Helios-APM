import { useEffect, useLayoutEffect, useRef } from 'react'
import type { RefObject } from 'react'
import { useLocation, useNavigationType } from 'react-router'

/*
 * `<main>` is the scroller, and it is the same element on every page, so a
 * new page used to open wherever the last one had been scrolled to — halfway
 * down an empty stretch, on a short page. And the focus stayed on the link
 * that was followed, in the rail, so a screen reader heard nothing change.
 *
 * A new path starts at the top with the focus on `<main>`; Back and Forward
 * go to where that page was left. Only the path counts: a filter or a tab in
 * the query string is the same page, and jumping to its top on every click
 * would lose the row being read.
 *
 * shortcut: the old position is restored once, as the route renders; a page
 * still fetching is shorter than it will be, so a deep position lands short.
 * Retry after load if that bites.
 */

const left = new Map<string, number>()

export function useRouteFocus(main: RefObject<HTMLElement | null>) {
  const { pathname } = useLocation()
  const how = useNavigationType()
  const here = useRef<string | null>(null)

  // Written as the reader scrolls rather than on the way out: by the time a
  // cleanup runs the new page is already in the DOM and the old height gone.
  useEffect(() => {
    const element = main.current
    if (!element) return
    const keep = () => here.current && left.set(here.current, element.scrollTop)
    element.addEventListener('scroll', keep, { passive: true })
    return () => element.removeEventListener('scroll', keep)
  }, [main])

  useLayoutEffect(() => {
    const element = main.current
    // The navigation type changes on a query-only push too; only a new path moves.
    if (here.current === pathname) return
    const first = here.current === null
    here.current = pathname
    // The first page is a load, not a move: the browser's own focus stays.
    if (!element || first) return
    element.scrollTop = how === 'POP' ? (left.get(pathname) ?? 0) : 0
    element.focus({ preventScroll: true })
  }, [main, pathname, how])
}
