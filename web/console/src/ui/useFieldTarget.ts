import { useEffect } from 'react'
import { useLocation } from 'react-router'

/*
 * Takes a #fragment to the field it names: scrolls it into view, puts the
 * focus on it (or on the first control inside it) and flashes it, so a
 * setting found from the command palette is found on the page too.
 *
 * Waits a frame per try for content that is still loading, and gives up
 * quietly after a second — an old link to a field that is gone is a page,
 * not an error.
 */

export function useFieldTarget(ready = true) {
  const { hash } = useLocation()
  useEffect(() => {
    if (!hash || !ready) return
    const id = decodeURIComponent(hash.slice(1))
    let frame = 0
    let tries = 0
    let timer: ReturnType<typeof setTimeout> | undefined
    const find = () => {
      const target = document.getElementById(id)
      if (!target) {
        if ((tries += 1) < 60) frame = requestAnimationFrame(find)
        return
      }
      target.scrollIntoView?.({ block: 'center' })
      const focusable = target.matches('input, select, textarea, button') ? target : target.querySelector<HTMLElement>('input, select, textarea, button, [role="combobox"]')
      ;(focusable ?? target).focus?.({ preventScroll: true })
      target.classList.add('field-flash')
      timer = setTimeout(() => target.classList.remove('field-flash'), 1600)
    }
    find()
    return () => {
      cancelAnimationFrame(frame)
      if (timer) clearTimeout(timer)
    }
  }, [hash, ready])
}
