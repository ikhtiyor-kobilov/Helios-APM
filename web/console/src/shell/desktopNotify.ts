import { zonedMinutes } from '../lib/clock'

/*
 * Desktop notifications for new incidents.
 *
 * Opted into per browser, not per account: it is this machine that pops up,
 * and the wall display and the phone each decide for themselves.
 *
 * Browsers offer the Notification API only in a secure context — HTTPS or
 * localhost. HELIOS is usually opened as http://<server>:8081, where the API
 * is absent; the setting says exactly that instead of a switch that does
 * nothing.
 */

export type NotifyState = 'unsupported' | 'insecure' | 'denied' | 'off' | 'on'

const OPT_IN_KEY = 'helios.desktop-notify'

export function notifyState(win: Window & typeof globalThis = window): NotifyState {
  if (!win.isSecureContext) return 'insecure'
  if (typeof win.Notification === 'undefined') return 'unsupported'
  if (win.Notification.permission === 'denied') return 'denied'
  return win.Notification.permission === 'granted' && optedIn(win.localStorage) ? 'on' : 'off'
}

export function optedIn(storage: Storage | undefined = globalThis.localStorage): boolean {
  try {
    return storage?.getItem(OPT_IN_KEY) === '1'
  } catch {
    return false
  }
}

export function setOptedIn(on: boolean, storage: Storage | undefined = globalThis.localStorage) {
  try {
    if (on) storage?.setItem(OPT_IN_KEY, '1')
    else storage?.removeItem(OPT_IN_KEY)
  } catch {
    // Without storage the choice lasts as long as the page.
  }
}

/** The incidents that were not there last time. The first answer after the
 *  console opens (`known` null) announces nothing: those were open before
 *  anybody was watching, and the tab title already counts them. */
export function freshIncidents<T extends { id: number }>(known: ReadonlySet<number> | null, now: readonly T[]): T[] {
  if (known === null) return []
  return now.filter((incident) => !known.has(incident.id))
}

/** Least to most severe, as incidents are graded. A severity the console
 *  does not know is treated as the loudest: better one pop-up too many. */
export const SEVERITY_ORDER = ['info', 'low', 'medium', 'warning', 'high', 'critical'] as const

function rank(severity: string): number {
  const index = (SEVERITY_ORDER as readonly string[]).indexOf(severity)
  return index < 0 ? SEVERITY_ORDER.length : index
}

function minutes(clock: string): number {
  const [h, m] = clock.split(':').map(Number)
  return h * 60 + m
}

/** Whether `now` falls in the quiet hours. A stretch that crosses midnight
 *  (22:00–07:00) is the usual one; equal ends mean none. */
export function isQuiet(from: string | undefined, to: string | undefined, now: Date): boolean {
  if (!from || !to || from === to) return false
  const at = zonedMinutes(now)
  const a = minutes(from)
  const b = minutes(to)
  return a < b ? at >= a && at < b : at >= a || at < b
}

/** Whether this incident pops up on this account's desktop right now. */
export function shouldAnnounce(
  severity: string,
  prefs: { notify_min_severity?: string; quiet_from?: string; quiet_to?: string },
  now: Date,
): boolean {
  if (prefs.notify_min_severity && rank(severity) < rank(prefs.notify_min_severity)) return false
  return !isQuiet(prefs.quiet_from, prefs.quiet_to, now)
}
