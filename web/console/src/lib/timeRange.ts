/*
 * The window every query is asked over.
 *
 * A relative range is stored as a preset id rather than a pair of instants: the
 * console polls, and a fixed pair would make every refresh re-ask about the
 * same seconds while the incident moves on. Resolving to instants happens per
 * request, from the clock, so "last 15 minutes" keeps meaning that.
 *
 * An absolute range is the other half of the job. "What happened between
 * 02:10 and 02:40 last night" is the first question of every post-mortem, and
 * a spike somebody dragged across on a chart is the same question asked with
 * the mouse. It is carried as `from`/`to` in the URL and never moves.
 */

export interface RangePreset {
  id: string
  label: string
  /** Width of the window in seconds. */
  seconds: number
  /** Bucket width for a series over this window, as the API's `step`. */
  step: string
  /** Set on an absolute range: the fixed instants, RFC 3339. */
  from?: string
  to?: string
}

export const RANGE_PRESETS: readonly RangePreset[] = [
  { id: '5m', label: 'Last 5 minutes', seconds: 5 * 60, step: '10s' },
  { id: '15m', label: 'Last 15 minutes', seconds: 15 * 60, step: '30s' },
  { id: '30m', label: 'Last 30 minutes', seconds: 30 * 60, step: '30s' },
  { id: '1h', label: 'Last hour', seconds: 60 * 60, step: '1m' },
  { id: '3h', label: 'Last 3 hours', seconds: 3 * 60 * 60, step: '2m' },
  { id: '6h', label: 'Last 6 hours', seconds: 6 * 60 * 60, step: '5m' },
  { id: '12h', label: 'Last 12 hours', seconds: 12 * 60 * 60, step: '10m' },
  { id: '24h', label: 'Last 24 hours', seconds: 24 * 60 * 60, step: '15m' },
  { id: '2d', label: 'Last 2 days', seconds: 2 * 24 * 60 * 60, step: '30m' },
  { id: '7d', label: 'Last 7 days', seconds: 7 * 24 * 60 * 60, step: '1h' },
]

export const DEFAULT_RANGE_ID = '15m'

/** The id an absolute range is stored under in `?range=`. */
export const ABSOLUTE_RANGE_ID = 'abs'

/** The API refuses a window wider than its retention. */
export const MAX_RANGE_SECONDS = 7 * 24 * 60 * 60

/** The narrowest window a drag can zoom to: below a minute the rollups have
 *  nothing finer to say. */
export const MIN_RANGE_SECONDS = 60

export function rangeById(id: string | null | undefined): RangePreset {
  const found = RANGE_PRESETS.find((preset) => preset.id === id)
  // An unknown id in a shared URL should still open the console.
  return found ?? RANGE_PRESETS.find((p) => p.id === DEFAULT_RANGE_ID)!
}

/* Bucket widths a series may use, narrowest first. A window is drawn in the
   narrowest that keeps it under ~120 buckets: fine enough that a two-minute
   spike is a spike, coarse enough that the chart is not a comb. */
const STEPS: readonly [number, string][] = [
  [10, '10s'],
  [30, '30s'],
  [60, '1m'],
  [120, '2m'],
  [300, '5m'],
  [600, '10m'],
  [900, '15m'],
  [1800, '30m'],
  [3600, '1h'],
  [3 * 3600, '3h'],
]

export function stepFor(seconds: number): string {
  for (const [width, step] of STEPS) if (seconds / width <= 120) return step
  return STEPS[STEPS.length - 1]![1]
}

/**
 * An absolute range from two instants, or null when they do not make one the
 * API will answer: unparseable, backwards, narrower than a minute or wider
 * than retention. A bad pair in a pasted link falls back to the default
 * window rather than to an error page.
 */
export function absoluteRange(from: string | null | undefined, to: string | null | undefined): RangePreset | null {
  if (!from || !to) return null
  const start = Date.parse(from)
  const end = Date.parse(to)
  if (!Number.isFinite(start) || !Number.isFinite(end)) return null
  const seconds = Math.round((end - start) / 1000)
  if (seconds < MIN_RANGE_SECONDS || seconds > MAX_RANGE_SECONDS) return null
  const fromISO = new Date(start).toISOString()
  const toISO = new Date(end).toISOString()
  return {
    id: `${ABSOLUTE_RANGE_ID}:${fromISO}/${toISO}`,
    label: formatSpan(fromISO, toISO),
    seconds,
    step: stepFor(seconds),
    from: fromISO,
    to: toISO,
  }
}

export function isAbsolute(range: RangePreset): boolean {
  return range.from !== undefined && range.to !== undefined
}

export interface ResolvedRange {
  from: string
  to: string
}

/** Turns a range into the RFC 3339 pair the API takes. */
export function resolveRange(preset: RangePreset, now: Date = new Date()): ResolvedRange {
  if (preset.from && preset.to) return { from: preset.from, to: preset.to }
  const to = new Date(Math.floor(now.getTime() / 1000) * 1000)
  const from = new Date(to.getTime() - preset.seconds * 1000)
  return { from: from.toISOString(), to: to.toISOString() }
}

/**
 * The same width, earlier: what a chart's baseline line is drawn from.
 * `offsetSeconds` is how far back — one window, a day, a week.
 */
export function shiftRange(window: ResolvedRange, offsetSeconds: number): ResolvedRange {
  const shift = offsetSeconds * 1000
  return {
    from: new Date(Date.parse(window.from) - shift).toISOString(),
    to: new Date(Date.parse(window.to) - shift).toISOString(),
  }
}

/** "13 Oct 18:00 – 19:30", in the reader's zone. The date is written once
 *  when both ends are on the same day. */
export function formatSpan(from: string, to: string): string {
  const a = new Date(from)
  const b = new Date(to)
  const day: Intl.DateTimeFormatOptions = { day: 'numeric', month: 'short' }
  const time: Intl.DateTimeFormatOptions = { hour: '2-digit', minute: '2-digit', hour12: false }
  const sameDay = a.toDateString() === b.toDateString()
  const left = `${a.toLocaleDateString(undefined, day)} ${a.toLocaleTimeString(undefined, time)}`
  const right = sameDay
    ? b.toLocaleTimeString(undefined, time)
    : `${b.toLocaleDateString(undefined, day)} ${b.toLocaleTimeString(undefined, time)}`
  return `${left} – ${right}`
}

/** `YYYY-MM-DDTHH:mm` in local time, which is what a datetime-local input
 *  reads and writes. */
export function toLocalInput(instant: string | Date): string {
  const d = instant instanceof Date ? instant : new Date(instant)
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`
}

/** The inverse of toLocalInput, or null for an empty or invalid value. */
export function fromLocalInput(value: string): string | null {
  if (!value) return null
  const parsed = new Date(value)
  return Number.isFinite(parsed.getTime()) ? parsed.toISOString() : null
}

/** Refresh intervals offered in the top bar, in milliseconds. Zero is off. */
export interface RefreshOption {
  id: string
  label: string
  ms: number
}

export const REFRESH_OPTIONS: readonly RefreshOption[] = [
  { id: 'off', label: 'Off', ms: 0 },
  { id: '10s', label: '10s', ms: 10_000 },
  { id: '30s', label: '30s', ms: 30_000 },
  { id: '60s', label: '1m', ms: 60_000 },
  { id: '5m', label: '5m', ms: 300_000 },
]

export const DEFAULT_REFRESH_ID = '30s'

export function refreshById(id: string | null | undefined): RefreshOption {
  return (
    REFRESH_OPTIONS.find((option) => option.id === id) ??
    REFRESH_OPTIONS.find((option) => option.id === DEFAULT_REFRESH_ID)!
  )
}
