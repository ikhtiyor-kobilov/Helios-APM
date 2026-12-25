/*
 * Colours for the services in one trace.
 *
 * Four hues, assigned in the order the services first appear and never cycled:
 * a fifth hue that looked like the first would be worse than no hue at all,
 * because it would claim two different services are the same one. Anything
 * past the fourth takes the neutral, and every row carries the service name in
 * text regardless — colour is the shortcut here, not the evidence.
 *
 * The four were checked for separation under deuteranopia, protanopia and
 * tritanopia against the panel surface, and against each other.
 */

export const SERVICE_HUES = [
  'var(--secondary-500)',
  'var(--accent-500)',
  'var(--ok)',
  'var(--hue-4)',
] as const

export const SERVICE_OVERFLOW = 'var(--idle)'

/** Maps each service to its hue, in first-seen order. */
export function serviceColors(services: readonly string[]): Map<string, string> {
  const colors = new Map<string, string>()
  services.forEach((service, index) => {
    colors.set(service, SERVICE_HUES[index] ?? SERVICE_OVERFLOW)
  })
  return colors
}
