/*
 * The console's keys, as data and pure functions; shell/Shortcuts wires them.
 *
 * "g then a letter" goes to a page, as in Gmail and GitHub: two keys that are
 * never pressed together by accident, and one letter each is enough for the
 * pages an incident moves between. Single letters alone would fire while
 * somebody types into a box the check below did not know about.
 */

export interface GoTarget {
  key: string
  path: string
  /** Catalogue key of the page's name, the same the rail prints. */
  label: string
}

export const GO_TARGETS: readonly GoTarget[] = [
  { key: 'a', path: '/applications', label: 'nav.applications' },
  { key: 's', path: '/services', label: 'nav.services' },
  { key: 'm', path: '/map', label: 'nav.map' },
  { key: 't', path: '/traces', label: 'nav.traces' },
  { key: 'l', path: '/logs', label: 'nav.logs' },
  { key: 'e', path: '/errors', label: 'nav.errors' },
  { key: 'i', path: '/incidents', label: 'nav.incidents' },
  { key: 'c', path: '/changes', label: 'nav.changes' },
  { key: 'd', path: '/databases', label: 'nav.databases' },
  { key: 'v', path: '/events', label: 'nav.events' },
  { key: 'w', path: '/tv', label: 'tv.title' },
]

/** How long after `g` the second key still counts. */
export const CHORD_MS = 1500

/** Whether a key press belongs to what is being typed rather than to the
 *  console: inputs, editors, the custom dropdowns, and any open dialog, whose
 *  own keys come first. */
export function isTyping(target: EventTarget | null): boolean {
  return (
    target instanceof Element &&
    target.closest('input, textarea, select, [contenteditable="true"], [role="combobox"], [role="listbox"], [role="dialog"], [role="alertdialog"]') !== null
  )
}

/** The page a `g` chord goes to, or null: `pendingSince` is when `g` was
 *  pressed, null when it was not. */
export function chordTarget(pendingSince: number | null, key: string, now: number): GoTarget | null {
  if (pendingSince === null || now - pendingSince > CHORD_MS) return null
  return GO_TARGETS.find((target) => target.key === key.toLowerCase()) ?? null
}

/** The next row for j/k: the one after (or before) the row holding the focus,
 *  or the first when the focus is on no row. Stops at the ends rather than
 *  wrapping, so holding j does not jump back to the top unnoticed. */
export function nextRowIndex(count: number, current: number, step: 1 | -1): number {
  if (count === 0) return -1
  if (current < 0) return step === 1 ? 0 : count - 1
  return Math.min(count - 1, Math.max(0, current + step))
}

/** Opens the list of keys from somewhere that is not a key: the palette. */
export const OPEN_KEYS_EVENT = 'helios:open-keys'
