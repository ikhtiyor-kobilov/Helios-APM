/*
 * How a time is written for this reader: their hour cycle and their zone.
 *
 * Both come from the account's preferences (shell/ApplyPreferences sets them
 * once they are read) and are module state rather than context because the
 * formatters in lib/format and lib/timeRange are plain functions called from
 * chart code, tables and sentence builders alike. A change re-renders through
 * the account page's own state; everything else picks it up on its next draw.
 *
 * Only the browser's zone and UTC are offered (see internal/auth/preferences.go).
 * What a range *means* — "today", a datetime-local input — stays in the
 * browser's zone: this is how times are written, not how windows are cut.
 */

let zone: 'UTC' | undefined
let hour12 = false

export function setClock(options: { timeZone?: string; hourCycle?: string }) {
  zone = options.timeZone === 'utc' ? 'UTC' : undefined
  hour12 = options.hourCycle === 'h12'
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
  return { year: date.getUTCFullYear(), month: date.getUTCMonth(), day: date.getUTCDate(), weekday: date.getUTCDay() }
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
