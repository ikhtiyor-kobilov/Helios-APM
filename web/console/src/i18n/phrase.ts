import { catalogs } from './catalogs'
import { BASE_LOCALE, PLURAL_FORMS, interpolate, pluralForm, translate, type Locale } from './i18n'
import { useI18n } from './I18nProvider'
import { formatBytes, formatClock, formatDurationNs, formatPercent, formatRate } from '../lib/format'

/*
 * Sentences the analysis wrote, said in the reader's language.
 *
 * The engine sends every sentence twice: in English, and as a catalogue key
 * with its values (`model.Phrase` in Go). The words live here with the rest
 * of the console's, so "connection pool" is one term across a page and its
 * diagnosis. The value types follow the Go side's naming convention:
 *
 *   `*_ns` a duration · `*_ratio` a 0..1 share · `*_x` a multiplier ·
 *   `*_rate` per second · `*_bytes` a size · `at`/`*_at` a moment, on the reader's clock ·
 *   "@key" a term · {key,args} a sentence inside a sentence ·
 *   an array of those, joined · any other string a name, as it was written.
 *
 * Templates may also choose a word by a count — `{services|service|services}`
 * — with as many forms as the locale has (`PLURAL_FORMS`): Russian needs
 * three, Uzbek one, and splitting a sentence into per-count keys would put
 * English word order into the other two.
 */

export interface Phrase {
  key: string
  args?: Record<string, unknown>
}

function isPhrase(value: unknown): value is Phrase {
  return typeof value === 'object' && value !== null && typeof (value as Phrase).key === 'string'
}

const NS_PER_S = 1e9

/** A span of time in the reader's words: "3 daqiqa 20 soniya", not "3m 20s".
 *  Sub-second spans keep the unit engineers read in every language. */
function formatSpan(ns: number, locale: Locale): string {
  if (!Number.isFinite(ns) || ns < NS_PER_S) return formatDurationNs(ns)
  const units: Record<Locale, [string, string, string]> = {
    en: ['h', 'm', 's'],
    uz: [' soat', ' daqiqa', ' soniya'],
    ru: [' ч', ' мин', ' с'],
  }
  const [h, m, s] = units[locale]
  const total = Math.round(ns / NS_PER_S)
  const hours = Math.floor(total / 3600)
  const minutes = Math.floor((total % 3600) / 60)
  const seconds = total % 60
  const parts: string[] = []
  if (hours) parts.push(`${hours}${h}`)
  if (minutes) parts.push(`${minutes}${m}`)
  // Seconds only matter while the span is short.
  if (seconds && !hours) parts.push(`${seconds}${s}`)
  return parts.join(' ')
}

/** Each locale's decimal mark. Uzbek and Russian write 4,2. */
const DECIMAL: Record<Locale, string> = { en: '.', uz: ',', ru: ',' }

/** A number in a phrase, with the locale's decimal mark. Intl is not used:
 *  Chrome ships no Uzbek number data and falls back to 4.2 while Node writes
 *  4,2, so the same build said two things depending on where it ran. */
function formatNumber(n: number, locale: Locale, digits = 1): string {
  if (!Number.isFinite(n)) return String(n)
  const scale = 10 ** digits
  return String(Math.round(n * scale) / scale).replace('.', DECIMAL[locale])
}

function formatArg(name: string, value: unknown, locale: Locale, say: (p: Phrase) => string): string {
  if (isPhrase(value)) return say(value)
  if (Array.isArray(value)) return value.filter(isPhrase).map(say).join('; ')
  if (typeof value === 'number') {
    if (name.endsWith('_ns')) return name.startsWith('gap') || name.startsWith('lookback') || name.startsWith('span') ? formatSpan(value, locale) : formatDurationNs(value)
    if (name.endsWith('_ratio')) return formatPercent(value)
    if (name.endsWith('_x')) return `${formatNumber(value, locale)}×`
    if (name.endsWith('_rate')) return formatRate(value)
    if (name.endsWith('_bytes')) return formatBytes(value)
    // A fit of 0.99 rounded to one place reads as a perfect 1.
    if (name === 'r2') return formatNumber(value, locale, 2)
    return formatNumber(value, locale)
  }
  if (typeof value === 'string') {
    if (name === 'at' || name.endsWith('_at')) return formatClock(value)
    if (value.startsWith('@')) return translate(catalogs, locale, value.slice(1))
    return value
  }
  return value === undefined || value === null ? '' : String(value)
}

/** Picks `{n|one|other}`-style word forms by the count in `n`. */
function choosePlurals(template: string, args: Record<string, unknown>, locale: Locale): string {
  return template.replace(/\{(\w+)\|([^}]*)\}/g, (whole, name: string, forms: string) => {
    const count = Number(args[name])
    if (!Number.isFinite(count)) return whole
    const options = forms.split('|')
    const index = PLURAL_FORMS[locale].indexOf(pluralForm(locale, count))
    return options[Math.max(0, Math.min(index, options.length - 1))] ?? whole
  })
}

/** Renders a phrase, or the English beside it when the key is unknown — a
 *  console older than the API still says something true. */
export function sayPhrase(locale: Locale, phrase: Phrase | null | undefined, english = ''): string {
  if (!phrase) return english
  const template = catalogs[locale]?.[phrase.key] ?? catalogs[BASE_LOCALE]?.[phrase.key]
  if (template === undefined) return english || phrase.key
  const args = phrase.args ?? {}
  const say = (inner: Phrase) => sayPhrase(locale, inner)
  const values: Record<string, string> = {}
  for (const [name, value] of Object.entries(args)) {
    const text = formatArg(name, value, locale, say)
    values[name] = text
    // `from_ns` is `{from}` in a template: the suffix tells the formatter the
    // unit, and a translator should not have to know it. `{ratio_n}` is a
    // multiplier without its sign, for "3 baravar".
    const base = name.replace(/_(ns|ratio|x|rate|bytes)$/, '')
    if (base !== name && !(base in args)) values[base] = text
    if (name.endsWith('_x') && typeof value === 'number') values[`${base}_n`] = formatNumber(value, locale)
  }
  return interpolate(choosePlurals(template, args, locale), values)
}

/** The hook form: `say(item.summary_phrase, item.summary)`. */
export function useSay(): (phrase: Phrase | null | undefined, english?: string) => string {
  const { locale } = useI18n()
  return (phrase, english) => sayPhrase(locale, phrase, english)
}

/** A value from a fixed vocabulary the API sends (an evidence kind, a score
 *  term), in the reader's words — or the value itself, readable with its
 *  underscores taken out, when a newer API sends one this console lacks. */
export function useTerm(): (prefix: string, value: string) => string {
  const { locale } = useI18n()
  return (prefix, value) => {
    const key = `${prefix}.${value}`
    const found = catalogs[locale]?.[key] ?? catalogs[BASE_LOCALE]?.[key]
    return found ?? value.replace(/_/g, ' ')
  }
}

/*
 * Playbook text in the reader's language.
 *
 * A playbook's words are static Go strings, so the console keys them by rule
 * and finds the key by the English text itself (`pb.<ID>.*` in en.ts, kept
 * word for word by internal/playbook/catalogue_test.go). Matching on the text
 * rather than a step's position means a reordered or newly added step falls
 * back to English instead of showing the wrong sentence.
 */
const playbookIndex = new Map<string, Map<string, string>>()

function playbookKeys(id: string): Map<string, string> {
  let index = playbookIndex.get(id)
  if (!index) {
    index = new Map()
    const prefix = `pb.${id}.`
    for (const [key, text] of Object.entries(catalogs.en)) {
      if (key.startsWith(prefix)) index.set(text, key)
    }
    playbookIndex.set(id, index)
  }
  return index
}

export function usePlaybookText(): (id: string, english: string) => string {
  const { locale } = useI18n()
  return (id, english) => {
    const key = playbookKeys(id).get(english)
    return (key && (catalogs[locale]?.[key] ?? catalogs.en[key])) || english
  }
}
