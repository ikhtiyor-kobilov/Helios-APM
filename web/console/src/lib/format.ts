import { displayZone, sameDay, timeOf, zonedDay } from './clock'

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

/** A length of time's units in the reader's words, as the server's i18n.Span
 *  writes them: an Uzbek page said "10m" (metres) and "3h15m" for how long an
 *  incident lasted and how long a rule waits. */
const SPAN: Record<string, { s: string; m: string; h: string; d: string }> = {
  en: { s: 's', m: 'm', h: 'h', d: 'd' },
  uz: { s: ' soniya', m: ' daqiqa', h: ' soat', d: ' kun' },
  ru: { s: ' с', m: ' мин', h: ' ч', d: ' д' },
}

/** A whole number of seconds the way it is said: 42s, 1m 30s, 3h 15m, 2d 4h
 *  (uz: 3 soat 15 daqiqa). Two units at most; past an hour seconds no longer
 *  matter, past a day minutes do not. */
export function formatSpan(seconds: number): string {
  if (!Number.isFinite(seconds)) return '—'
  const u = SPAN[documentLocale()] ?? SPAN.en!
  const two = (a: number, ua: string, b: number, ub: string) => (b === 0 ? `${a}${ua}` : `${a}${ua} ${b}${ub}`)
  const total = Math.max(0, Math.round(seconds))
  if (total < 60) return `${total}${u.s}`
  if (total < 3600) return two(Math.floor(total / 60), u.m, total % 60, u.s)
  const minutes = Math.round(total / 60)
  if (minutes < 1440) return two(Math.floor(minutes / 60), u.h, minutes % 60, u.m)
  const hours = Math.round(total / 3600)
  return two(Math.floor(hours / 24), u.d, hours % 24, u.h)
}

/** Renders how long something has lasted, in seconds. */
export function formatDuration(seconds: number): string {
  return formatSpan(seconds)
}

/** Renders a nanosecond duration at three significant figures or better. */
export function formatDurationNs(ns: number): string {
  if (!Number.isFinite(ns) || ns < 0) return '—'
  if (ns === 0) return '0'

  if (ns < NS_PER_US) return `${Math.round(ns)} ns`
  if (ns < NS_PER_MS) return `${decimal(trim(ns / NS_PER_US))} µs`
  if (ns < NS_PER_S) return `${decimal(trim(ns / NS_PER_MS))} ms`
  if (ns < NS_PER_MIN) return `${decimal(trim(ns / NS_PER_S))} s`
  return formatSpan(ns / NS_PER_S)
}

/** Renders a per-second rate. Sub-unit rates keep two decimals; a service at
 *  0.02 calls a second is meaningfully different from one at zero. */
export function formatRate(perSec: number): string {
  if (!Number.isFinite(perSec) || perSec < 0) return '—'
  const per = PER[documentLocale()] ?? PER.en!
  // Zero in every unit: "0/s" beside a neighbour's "42/min" read as a unit mismatch.
  if (perSec === 0) return '0'
  // Below one a second the unit grows instead of the decimals: a quiet
  // service read as "<0.01/s" or "0.02/s" says nothing a person can picture,
  // and "1.2/min" or "14/h" does.
  if (perSec < 1 / 3600) {
    const perDay = perSec * 86_400
    return perDay < 0.05 ? `<${decimal('0.1')}${per.d}` : `${trimFixed(perDay)}${per.d}`
  }
  if (perSec < 1 / 60) return `${trimFixed(perSec * 3600)}${per.h}`
  if (perSec < 1) return `${trimFixed(perSec * 60)}${per.min}`
  if (perSec < 10) return `${decimal(perSec.toFixed(2))}${per.s}`
  if (perSec < 1000) return `${decimal(perSec.toFixed(1))}${per.s}`
  return `${formatCount(perSec)}${per.s}`
}

/** A rate to be read beside another one, both in the unit of the slower: a
 *  deploy's "55/min" before and "1.51/s" after read as a fall, not as +65%. */
export function formatRateBeside(perSec: number, beside?: number): string {
  if (!beside || !(perSec > beside) || beside >= 1) return formatRate(perSec)
  const per = PER[documentLocale()] ?? PER.en!
  const [seconds, unit] = beside < 1 / 3600 ? [86_400, per.d] : beside < 1 / 60 ? [3600, per.h] : [60, per.min]
  const n = perSec * seconds
  return `${n < 1000 ? trimFixed(n) : formatCount(n)}${unit}`
}

/** A rate's time unit in the reader's words, the way RELATIVE says "ago":
 *  the map labelled an edge "/daq" and the panel beside it "/min". */
const PER: Record<string, { s: string; min: string; h: string; d: string }> = {
  en: { s: '/s', min: '/min', h: '/h', d: '/d' },
  uz: { s: '/s', min: '/daq', h: '/soat', d: '/kun' },
  ru: { s: '/с', min: '/мин', h: '/ч', d: '/д' },
}

/** "/s" in the reader's language, for a counter read as a rate. */
export function perSecondUnit(): string {
  return (PER[documentLocale()] ?? PER.en!).s
}

/** "/min" in the reader's language, for a figure already counted per minute. */
export function perMinuteUnit(): string {
  return (PER[documentLocale()] ?? PER.en!).min
}

function trimFixed(n: number): string {
  return n < 10 ? decimal(n.toFixed(1).replace(/\.0$/, '')) : Math.round(n).toString()
}

/** A count per minute, without its unit. Below ten it keeps a decimal, and a
 *  rate that rounds away is "<0.1", not 0: an edge that carried calls is not
 *  idle (prod map: billing-web → postgresql read "0/min · 1.17 ms"). */
export function formatPerMinute(perMin: number): string {
  if (!Number.isFinite(perMin) || perMin < 0) return '—'
  if (perMin === 0) return '0'
  if (perMin < 0.05) return `<${decimal('0.1')}`
  if (perMin < 10) return decimal(perMin.toFixed(1).replace(/.0$/, ''))
  return formatCount(perMin)
}

/** Abbreviates a count. Exact below a thousand: call counts in the tens are
 *  read as numbers, not as magnitudes. */
export function formatCount(n: number): string {
  if (!Number.isFinite(n) || n < 0) return '—'
  if (n < 1000) return String(Math.round(n))
  if (n < 1e6) return `${decimal(trim(n / 1e3))}k`
  if (n < 1e9) return `${decimal(trim(n / 1e6))}M`
  return `${decimal(trim(n / 1e9))}B`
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
  return `${decimal(value.toFixed(digits))} ${units[unit]}`
}

/** Renders a 0..1 fraction as a percentage. Small non-zero rates keep enough
 *  decimals to stay non-zero: "0%" on a service that is failing is a lie. */
export function formatPercent(fraction: number): string {
  if (!Number.isFinite(fraction) || fraction < 0) return '—'
  const pct = fraction * 100
  if (pct === 0) return '0%'
  if (pct < 0.01) return `<${decimal('0.01')}%`
  if (pct < 1) return `${decimal(pct.toFixed(2))}%`
  if (pct < 10) return `${decimal(pct.toFixed(1))}%`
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

/** How long ago, or how long until, in the reader's language, as compactly as
 *  a table cell needs: a silence, an invitation and a key each show when they
 *  end, and "in the future" answered none of them. The language is the document's, which the i18n provider keeps in
 *  step with the reader's choice; English is the fallback. */
type Elapsed = { s: string; m: string; h: string; d: string }
const RELATIVE: Record<string, { now: string; past: Elapsed; future: Elapsed }> = {
  en: {
    now: 'just now',
    past: { s: '{n}s ago', m: '{n}m ago', h: '{n}h ago', d: '{n}d ago' },
    future: { s: 'in {n}s', m: 'in {n}m', h: 'in {n}h', d: 'in {n}d' },
  },
  ru: {
    now: 'только что',
    past: { s: '{n} с назад', m: '{n} мин назад', h: '{n} ч назад', d: '{n} д назад' },
    future: { s: 'через {n} с', m: 'через {n} мин', h: 'через {n} ч', d: 'через {n} д' },
  },
  uz: {
    now: 'hozirgina',
    past: { s: '{n} s oldin', m: '{n} daq oldin', h: '{n} soat oldin', d: '{n} kun oldin' },
    future: { s: '{n} s keyin', m: '{n} daq keyin', h: '{n} soat keyin', d: '{n} kun keyin' },
  },
}

function documentLocale(): string {
  return typeof document === 'undefined' ? 'en' : document.documentElement.lang || 'en'
}

/** Locales that write 4,2 rather than 4.2. */
const COMMA_DECIMAL = new Set(['uz', 'ru'])

/** A formatted number with the reader's decimal mark. Intl is not asked:
 *  Chrome has no Uzbek number data and writes 4.2, Node writes 4,2. The
 *  language is the document's, as for formatRelative, so the callers that
 *  pass these functions around as `format: formatCount` keep working. */
function decimal(text: string): string {
  return COMMA_DECIMAL.has(documentLocale().slice(0, 2)) ? text.replace('.', ',') : text
}

/** A plain number at a fixed number of places, with the reader's decimal
 *  mark: the toFixed a page shows. SVG coordinates keep toFixed. */
export function formatDecimal(n: number, digits: number): string {
  return decimal(n.toFixed(digits))
}

export function formatRelative(instant: string | Date, now: Date = new Date(), locale: string = documentLocale()): string {
  if (!isSetTime(instant)) return '—'
  const words = RELATIVE[locale] ?? RELATIVE.en!
  const then = instant instanceof Date ? instant : new Date(instant)
  const ms = then.getTime()
  const say = (template: string, n: number) => template.replace('{n}', String(n))

  const elapsed = Math.round((now.getTime() - ms) / 1000)
  const seconds = Math.abs(elapsed)
  const { s, m, h, d } = elapsed < 0 ? words.future : words.past
  if (seconds < 5) return words.now
  if (seconds < 60) return say(s, seconds)

  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return say(m, minutes)

  const hours = Math.floor(minutes / 60)
  if (hours < 24) return say(h, hours)

  return say(d, Math.floor(hours / 24))
}

/** Wall-clock time in the viewer's zone, to the second, with the day in
 *  front when it is not today: in a window that spans midnight a bare
 *  '19:15:01' could be either evening. An axis passes `seconds` false: the
 *  ends of a fifteen-minute chart read "20:52:49", a precision nobody reads. */
export function formatClock(instant: string | Date, now: Date = new Date(), seconds = true): string {
  const then = instant instanceof Date ? instant : new Date(instant)
  if (!Number.isFinite(then.getTime())) return '—'
  const time = timeOf(then, seconds)
  if (sameDay(then, now)) return time
  return `${formatDay(then)} ${time}`
}

/** Uzbek month and weekday abbreviations: Chrome has no Uzbek date data and
 *  wrote "Nov 26" on an Uzbek page. */
const UZ_MONTHS = ['yan', 'fev', 'mar', 'apr', 'may', 'iyn', 'iyl', 'avg', 'sen', 'okt', 'noy', 'dek']
const UZ_WEEKDAYS = ['Yak', 'Dush', 'Sesh', 'Chor', 'Pay', 'Jum', 'Shan']

/** A calendar day in the reader's language, in the viewer's zone: "Nov 26",
 *  "26 нояб.", "26-noy"; with the weekday for a day heading. The browser's
 *  own locale is not asked: it is the machine's, not the page's. */
export function formatDay(date: Date, withWeekday = false): string {
  const lang = documentLocale().slice(0, 2)
  if (lang === 'uz') {
    const parts = zonedDay(date)
    const day = `${parts.day}-${UZ_MONTHS[parts.month]}`
    return withWeekday ? `${UZ_WEEKDAYS[parts.weekday]}, ${day}` : day
  }
  const zone = displayZone()
  return date.toLocaleDateString(lang === 'ru' ? 'ru' : 'en', {
    ...(withWeekday ? { weekday: 'short' } : {}),
    day: 'numeric',
    month: 'short',
    ...(zone ? { timeZone: zone } : {}),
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

/**
 * Renders a value with the unit the metric declared.
 *
 * Only bytes and seconds are special-cased. They are the two UCUM units where
 * the raw number is unreadable — 4294967296 and 0.0032 — and inventing a
 * conversion for a unit SIRIUS does not understand would be worse than showing
 * the number the exporter sent.
 */
export function formatMetricReading(value: number, unit: string, name = ''): string {
  if (!Number.isFinite(value)) return '—'

  // A *.utilization metric is a 0..1 share by the semantic conventions: the
  // instances table said "0,84%" and the chart beside it "0,0084".
  if (name.endsWith('utilization') && (unit === '1' || unit === '')) return formatPercent(value)

  if (unit === 'By' || unit === 'bytes') {
    const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
    let scaled = Math.abs(value)
    let index = 0
    while (scaled >= 1024 && index < units.length - 1) {
      scaled /= 1024
      index += 1
    }
    return `${formatDecimal(value < 0 ? -scaled : scaled, index === 0 ? 0 : 1)} ${units[index]}`
  }

  if (unit === 's') {
    if (Math.abs(value) < 1) return `${formatDecimal(value * 1000, 1)} ms`
    return `${formatDecimal(value, 2)} s`
  }

  const magnitude = Math.abs(value)
  if (magnitude >= 1000) return value.toFixed(0)
  // Trailing zeros dropped here too: a thread count of 15 read "15,00".
  if (magnitude >= 1) {
    const shown = Number(value.toFixed(2))
    return formatDecimal(shown, (String(shown).split('.')[1] ?? '').length)
  }
  if (magnitude === 0) return '0'
  // Number() drops the trailing zeros toPrecision leaves behind: 0.42 is the
  // value the exporter sent, and "0.420" claims a precision it never had.
  const shown = Number(value.toPrecision(3))
  return formatDecimal(shown, Math.min((String(shown).split('.')[1] ?? '').length, 6))
}
