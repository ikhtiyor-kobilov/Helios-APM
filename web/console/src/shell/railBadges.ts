import type { Alert, Incident } from '../lib/api'

/*
 * What the rail says beside a link without being opened: how many incidents
 * are open, how many alerts are firing, whether anything failed in the window.
 * The rail is on every page, so it is the one place a new incident is seen
 * from wherever somebody happens to be reading.
 */

export interface RailBadge {
  /** Absent for a mark that says "something" rather than "how many". */
  count?: number
  tone: 'critical' | 'warning'
}

export interface RailSignals {
  incidents: readonly Incident[] | null
  alerts: readonly Alert[] | null
  /** Failed calls in the window, of the services in scope. */
  errors: number
  /** The selected application's services; null for the whole estate. */
  members: readonly string[] | null
}

/** The badges by link path. A link with nothing to say has no entry. */
export function railBadges({ incidents, alerts, errors, members }: RailSignals): Record<string, RailBadge> {
  // With an application open, its rail speaks about it, not the whole estate.
  const inScope = (service: string) => !members || members.includes(service)
  const out: Record<string, RailBadge> = {}

  const open = (incidents ?? []).filter((i) => i.status !== 'resolved' && inScope(i.service ?? ''))
  if (open.length > 0) out['/incidents'] = { count: open.length, tone: 'critical' }

  // Silenced alerts were muted on purpose; counting them would undo that.
  const firing = (alerts ?? []).filter((a) => a.phase === 'firing' && !a.silenced && inScope(a.service))
  if (firing.length > 0) {
    out['/alerts'] = { count: firing.length, tone: firing.some((a) => a.severity === 'critical') ? 'critical' : 'warning' }
  }

  if (errors > 0) out['/errors'] = { tone: 'warning' }
  return out
}
