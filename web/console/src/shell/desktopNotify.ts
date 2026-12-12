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
