import { ABSOLUTE_RANGE_ID, resolveRange } from './timeRange'
import type { RangePreset } from './timeRange'

/*
 * A link to what is on the screen now, that keeps showing it.
 *
 * The address bar already carries the window, but as "last 15 minutes": pasted
 * into a channel during an incident, it opens on whatever the last fifteen
 * minutes are when somebody clicks, which by then is not the spike. This pins
 * a relative window to the two instants it covers at the moment of sharing;
 * everything else in the address (the page, the app, filters, the tab) stays.
 * The refresh goes, because a fixed window in the past does not move.
 */
export function momentLink(href: string, range: RangePreset, now: Date = new Date()): string {
  const url = new URL(href)
  const { from, to } = resolveRange(range, now)
  url.searchParams.set('range', ABSOLUTE_RANGE_ID)
  url.searchParams.set('from', from)
  url.searchParams.set('to', to)
  url.searchParams.delete('refresh')
  return url.toString()
}
