/*
 * How a time is written for this reader: their hour cycle and their zone.
 *
 * Both come from the account's preferences (shell/ApplyPreferences sets them
 * once they are read) and are module state rather than context because the
 * formatters in lib/format and lib/timeRange are plain functions called from
 * chart code, tables and sentence builders alike. A change re-renders through
 * the account page's own state; everything else picks it up on its next draw.
 *
 * The zone is the browser's (empty or "local"), UTC, or any IANA name the
 * browser knows — a VM or a server-room browser often sits in UTC while its
 * reader is in Tashkent (see internal/auth/preferences.go).
 * What a range *means* — "today", a datetime-local input — stays in the
 * browser's zone: this is how times are written, not how windows are cut.
 */

let zone: string | undefined
let dayParts: Intl.DateTimeFormat | undefined
let hour12 = false

export function setClock(options: { timeZone?: string; hourCycle?: string }) {
  zone = resolveZone(options.timeZone)
  dayParts = zone
    ? new Intl.DateTimeFormat('en-US', { timeZone: zone, year: 'numeric', month: 'numeric', day: 'numeric', weekday: 'short', hour: 'numeric', minute: 'numeric', hourCycle: 'h23' })
    : undefined
  hour12 = options.hourCycle === 'h12'
}

/** The zone Intl is to use, or undefined for the browser's own. A name this
 *  browser does not know falls back to its own zone rather than throwing in
 *  every formatter on the page. */
function resolveZone(preference: string | undefined): string | undefined {
  if (!preference || preference === 'local') return undefined
  const name = preference === 'utc' ? 'UTC' : preference
  try {
    new Intl.DateTimeFormat('en-US', { timeZone: name })
    return name
  } catch {
    return undefined
  }
}

/** Every IANA zone this browser knows, for the account page's list. */
export function knownZones(): string[] {
  const intl = Intl as unknown as { supportedValuesOf?: (key: string) => string[] }
  return intl.supportedValuesOf?.('timeZone') ?? []
}

/** "+05:00" for a zone at this instant, so a list of names says how far each is. */
export function zoneOffset(name: string, at = new Date()): string {
  try {
    const part = new Intl.DateTimeFormat('en-US', { timeZone: name, timeZoneName: 'longOffset' })
      .formatToParts(at)
      .find((p) => p.type === 'timeZoneName')?.value
    const offset = part?.replace('GMT', '') ?? ''
    return offset === '' ? '+00:00' : offset
  } catch {
    return ''
  }
}

const WEEKDAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']

function zonedParts(date: Date) {
  const parts: Record<string, string> = {}
  for (const p of dayParts!.formatToParts(date)) parts[p.type] = p.value
  return parts
}

/** "14:05" or "2:05 PM", with seconds when asked, in the reader's zone. */
export function timeOf(date: Date, seconds = false): string {
  return date.toLocaleTimeString(undefined, {
    hour: '2-digit',
    minute: '2-digit',
    ...(seconds ? { second: '2-digit' } : {}),
    hour12,
    ...(zone ? { timeZone: zone } : {}),
  })
}

export interface ZonedDay {
  year: number
  /** 0–11, as Date.getMonth. */
  month: number
  day: number
  /** 0 is Sunday, as Date.getDay. */
  weekday: number
}

/** The calendar day an instant falls on in the reader's zone. */
export function zonedDay(date: Date): ZonedDay {
  if (!zone) return { year: date.getFullYear(), month: date.getMonth(), day: date.getDate(), weekday: date.getDay() }
  const p = zonedParts(date)
  return { year: Number(p.year), month: Number(p.month) - 1, day: Number(p.day), weekday: WEEKDAYS.indexOf(p.weekday) }
}

/** Minutes past midnight on the reader's clock — for quiet hours, which the
 *  account writes in its own zone. */
export function zonedMinutes(date: Date): number {
  if (!zone) return date.getHours() * 60 + date.getMinutes()
  const p = zonedParts(date)
  return (Number(p.hour) % 24) * 60 + Number(p.minute)
}

export function sameDay(a: Date, b: Date): boolean {
  const x = zonedDay(a)
  const y = zonedDay(b)
  return x.year === y.year && x.month === y.month && x.day === y.day
}

/** The zone to hand an Intl formatter, when it is not the browser's. */
export function displayZone(): string | undefined {
  return zone
}
