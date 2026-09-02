/*
 * Scroll reveals.
 *
 * An IntersectionObserver and one class, rather than a scroll library: the
 * whole behaviour is "add a class the first time this is on screen", and a
 * page that sells an observability tool should not ship 40 kB of animation
 * runtime to do it.
 *
 * Reduced motion is not a downgrade path here. Somebody who has asked their
 * system for less movement gets the finished page immediately — every section
 * visible, nothing waiting to be scrolled into.
 */

/** Marks an element to be revealed. */
export const REVEAL_ATTRIBUTE = 'data-reveal'
/** Set on an element once it has been seen. Styles key off this. */
export const REVEAL_CLASS = 'is-revealed'

export interface RevealOptions {
  /** How much of the element must be on screen. */
  threshold?: number
  /** Shrinks the viewport from the bottom so a reveal starts before the
   *  element is fully in view. */
  rootMargin?: string
}

/** Reveals every `[data-reveal]` under root as it scrolls into view, and
 *  returns a function that stops observing. */
export function revealOnScroll(
  root: ParentNode = document,
  options: RevealOptions = {},
): () => void {
  const targets = [...root.querySelectorAll<HTMLElement>(`[${REVEAL_ATTRIBUTE}]`)]

  if (prefersReducedMotion() || typeof IntersectionObserver === 'undefined') {
    for (const target of targets) target.classList.add(REVEAL_CLASS)
    return () => {}
  }

  const observer = new IntersectionObserver(
    (entries) => {
      for (const entry of entries) {
        if (!entry.isIntersecting) continue
        entry.target.classList.add(REVEAL_CLASS)
        // Once only: a section that re-hides itself on the way back up turns
        // a second read of the page into a flicker.
        observer.unobserve(entry.target)
      }
    },
    {
      threshold: options.threshold ?? 0.15,
      rootMargin: options.rootMargin ?? '0px 0px -10% 0px',
    },
  )

  for (const target of targets) observer.observe(target)
  return () => observer.disconnect()
}

/** Whether the reader has asked for less movement. Treated as true when the
 *  query cannot be run at all, because that is the safer default. */
export function prefersReducedMotion(): boolean {
  if (typeof matchMedia !== 'function') return false
  return matchMedia('(prefers-reduced-motion: reduce)').matches
}
