/*
 * Whether this reader asked for less motion: the operating system's setting,
 * or the account's own (preferences.motion = "reduce"), which
 * shell/ApplyPreferences writes to <html data-motion>. Either one is enough.
 *
 * CSS reads the same attribute (styles/global.css); this is for the code that
 * animates from script — the flow map's WebGL scene, its glide, the theme fade.
 */

export const MOTION_EVENT = 'sirius:motion'

export function prefersReducedMotion(): boolean {
  if (typeof document !== 'undefined' && document.documentElement.dataset.motion === 'reduce') return true
  return typeof window !== 'undefined' && !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches
}

/** Puts the account's choice in force and tells whatever animates. */
export function setMotion(motion: string | undefined) {
  if (motion === 'reduce') document.documentElement.dataset.motion = 'reduce'
  else delete document.documentElement.dataset.motion
  window.dispatchEvent(new Event(MOTION_EVENT))
}
