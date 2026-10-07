/*
 * Display formatting.
 *
 * The API speaks nanoseconds everywhere and never rounds; this is the only
 * place a number is allowed to lose precision, and it does so on the way to a
 * pixel. Keeping that in one file is what stops a p99 from being reported in
 * the wrong unit on one screen and the right one on the next.
 */

const NS_PER_US = 1e3
const NS_PER_MS = 1e6
const NS_PER_S = 1e9
const NS_PER_MIN = 60 * NS_PER_S
const NS_PER_HOUR = 60 * NS_PER_MIN

/** Renders a nanosecond duration at three significant figures or better. */
export function formatDurationNs(ns: number): string {
  if (!Number.isFinite(ns) || ns < 0) return '—'
  if (ns === 0) return '0'

  if (ns < NS_PER_US) return `${Math.round(ns)} ns`
  if (ns < NS_PER_MS) return `${trim(ns / NS_PER_US)} µs`
  if (ns < NS_PER_S) return `${trim(ns / NS_PER_MS)} ms`
  if (ns < NS_PER_MIN) return `${trim(ns / NS_PER_S)} s`

  if (ns < NS_PER_HOUR) {
    const minutes = Math.floor(ns / NS_PER_MIN)
    const seconds = Math.round((ns - minutes * NS_PER_MIN) / NS_PER_S)
    return seconds === 0 ? `${minutes}m` : `${minutes}m ${seconds}s`
  }

  const hours = Math.floor(ns / NS_PER_HOUR)
  const minutes = Math.round((ns - hours * NS_PER_HOUR) / NS_PER_MIN)
  return minutes === 0 ? `${hours}h` : `${hours}h ${minutes}m`
}

/** Renders a per-second rate. Sub-unit rates keep two decimals; a service at
 *  0.02 calls a second is meaningfully different from one at zero. */
export function formatRate(perSec: number): string {
  if (!Number.isFinite(perSec) || perSec < 0) return '—'
  if (perSec === 0) return '0/s'
  // Below one a second the unit grows instead of the decimals: a quiet
  // service read as "<0.01/s" or "0.02/s" says nothing a person can picture,
  // and "1.2/min" or "14/h" does.
  if (perSec < 1 / 60) return `${trimFixed(perSec * 3600)}/h`
  if (perSec < 1) return `${trimFixed(perSec * 60)}/min`
  if (perSec < 10) return `${perSec.toFixed(2)}/s`
  if (perSec < 1000) return `${perSec.toFixed(1)}/s`
  return `${formatCount(perSec)}/s`
}

function trimFixed(n: number): string {
  return n < 10 ? n.toFixed(1).replace(/\.0$/, '') : Math.round(n).toString()
}

/** Abbreviates a count. Exact below a thousand: call counts in the tens are
 *  read as numbers, not as magnitudes. */
export function formatCount(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '—'
  if (n < 1000) return String(Math.round(n))
  if (n < 1e6) return `${trim(n / 1e3)}k`
  if (n < 1e9) return `${trim(n / 1e6)}M`
  return `${trim(n / 1e9)}B`
}

/** Renders a byte count in binary units, the ones memory limits are set in. */
export function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '—'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let value = bytes
  let unit = 0
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024
    unit++
  }
  const digits = unit === 0 || value >= 100 ? 0 : value >= 10 ? 1 : 2
  return `${value.toFixed(digits)} ${units[unit]}`
}

/** Renders a 0..1 fraction as a percentage. Small non-zero rates keep enough
 *  decimals to stay non-zero: "0%" on a service that is failing is a lie. */
export function formatPercent(fraction: number): string {
  if (!Number.isFinite(fraction) || fraction < 0) return '—'
  const pct = fraction * 100
  if (pct === 0) return '0%'
  if (pct < 0.01) return '<0.01%'
  if (pct < 1) return `${pct.toFixed(2)}%`
  if (pct < 10) return `${pct.toFixed(1)}%`
  return `${Math.round(pct)}%`
}

/** Renders how long ago an instant was, in the shortest form that is still
 *  unambiguous. */
/** Whether a timestamp from the API is a time at all. Go writes an unset
 *  time.Time as its zero value, 0001-01-01, instead of leaving the field out,
 *  and read as a date that is two thousand years ago. */
export function isSetTime(instant: string | Date | null | undefined): boolean {
  if (!instant) return false
  const then = instant instanceof Date ? instant : new Date(instant)
  const ms = then.getTime()
  return Number.isFinite(ms) && then.getUTCFullYear() > 1
}

export function formatRelative(instant: string | Date, now: Date = new Date()): string {
  if (!isSetTime(instant)) return '—'
  const then = instant instanceof Date ? instant : new Date(instant)
  const ms = then.getTime()

  const seconds = Math.round((now.getTime() - ms) / 1000)
  if (seconds < 0) return 'in the future'
  if (seconds < 5) return 'just now'
  if (seconds < 60) return `${seconds}s ago`

  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m ago`

  const hours = Math.floor(minutes / 60)
  if (hours < 24) return `${hours}h ago`

  const days = Math.floor(hours / 24)
  return `${days}d ago`
}

/** Wall-clock time in the viewer's zone, to the second. */
export function formatClock(instant: string | Date): string {
  const then = instant instanceof Date ? instant : new Date(instant)
  if (!Number.isFinite(then.getTime())) return '—'
  return then.toLocaleTimeString(undefined, {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  })
}

/** Shortens a trace or span id to something that still identifies it in a list
 *  but does not take a column of its own. */
export function shortId(id: string, keep = 8): string {
  return id.length <= keep ? id : `${id.slice(0, keep)}…`
}

/** One or two decimals, whichever the magnitude deserves, without a trailing
 *  ".0" on round numbers. */
function trim(value: number): string {
  const decimals = value < 10 ? 2 : value < 100 ? 1 : 0
  return String(Number(value.toFixed(decimals)))
}
