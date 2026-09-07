/*
 * Translation, without a library.
 *
 * The console has three runtime dependencies and this is not a fourth: what an
 * operator console needs from i18n is a catalogue lookup, an interpolation and
 * the right plural form, and all three fit in this file with tests around
 * them. What a library would add — message syntax, lazy bundles, a compiler —
 * costs more than it gives to an app whose whole vocabulary is a few hundred
 * strings.
 *
 * Everything here is pure. The React side is in `I18nProvider`.
 */

export const LOCALES = ['en', 'uz', 'ru'] as const
export type Locale = (typeof LOCALES)[number]

export const LOCALE_NAMES: Record<Locale, string> = {
  en: 'English',
  uz: "O'zbekcha",
  ru: 'Русский',
}

/** The language every key exists in. A missing translation falls back to it
 *  rather than to the key, because a half-translated screen with English in
 *  the gaps is usable and one with `nav.incidents` in the gaps is not. */
export const BASE_LOCALE: Locale = 'en'

export type Catalog = Record<string, string>

export type PluralForm = 'one' | 'few' | 'many' | 'other'

/*
 * The forms each language actually produces, which is what a catalogue has to
 * carry and no more.
 *
 * Russian never reaches `other` for an integer count, and Uzbek never reaches
 * anything else. Writing this down turns "the Russian catalogue is missing
 * views.count.other" from a bug report into a rule the tests can check.
 */
export const PLURAL_FORMS: Record<Locale, readonly PluralForm[]> = {
  en: ['one', 'other'],
  uz: ['other'],
  ru: ['one', 'few', 'many'],
}

/*
 * Plural forms, by the CLDR rules for the three locales this console speaks.
 *
 * Russian genuinely needs three: 1 файл, 2 файла, 5 файлов, and getting it
 * wrong is the kind of mistake that makes a product feel machine-translated.
 * Uzbek does not inflect the noun after a numeral at all, so it has one form —
 * which is a rule, not an omission, and is written down here so nobody
 * "fixes" it later.
 */
export function pluralForm(locale: Locale, count: number): PluralForm {
  const n = Math.abs(Math.trunc(count))
  switch (locale) {
    case 'ru': {
      const mod10 = n % 10
      const mod100 = n % 100
      if (mod10 === 1 && mod100 !== 11) return 'one'
      if (mod10 >= 2 && mod10 <= 4 && (mod100 < 12 || mod100 > 14)) return 'few'
      return 'many'
    }
    case 'uz':
      return 'other'
    default:
      return n === 1 ? 'one' : 'other'
  }
}

export type Params = Record<string, string | number>

/*
 * `{name}` is the whole interpolation syntax.
 *
 * A placeholder with no value is left as it was written rather than replaced
 * with "undefined": a visible `{count}` in a translation is a bug report from
 * the screen itself, while "undefined items" reads like a broken product.
 */
export function interpolate(template: string, params: Params = {}): string {
  return template.replace(/\{(\w+)\}/g, (whole, name: string) =>
    name in params ? String(params[name]) : whole,
  )
}

export interface Catalogs {
  en: Catalog
  uz: Catalog
  ru: Catalog
}

/*
 * Looks a key up, in the locale, then the base locale, then gives the key
 * back.
 *
 * Returning the key is deliberate and is what the tests assert: a missing
 * string has to be findable with grep, and a blank space on the screen where a
 * label should be is the one outcome nobody notices until a user does.
 */
export function translate(
  catalogs: Catalogs,
  locale: Locale,
  key: string,
  params: Params = {},
): string {
  const template = catalogs[locale]?.[key] ?? catalogs[BASE_LOCALE]?.[key]
  if (template === undefined) return key
  return interpolate(template, params)
}

/** Picks the plural variant of a key: `files.one`, `files.few`, `files.many`,
 *  `files.other`, falling back to `.other` when a catalogue does not carry the
 *  form the count asked for. */
export function translatePlural(
  catalogs: Catalogs,
  locale: Locale,
  key: string,
  count: number,
  params: Params = {},
): string {
  const form = pluralForm(locale, count)
  const withCount = { count, ...params }
  const specific = catalogs[locale]?.[`${key}.${form}`]
  if (specific !== undefined) return interpolate(specific, withCount)
  const fallback =
    catalogs[locale]?.[`${key}.other`] ??
    catalogs[BASE_LOCALE]?.[`${key}.${form}`] ??
    catalogs[BASE_LOCALE]?.[`${key}.other`]
  if (fallback === undefined) return key
  return interpolate(fallback, withCount)
}

export function isLocale(value: unknown): value is Locale {
  return typeof value === 'string' && (LOCALES as readonly string[]).includes(value)
}

/*
 * Which language to open in: what the user chose last, then what the browser
 * asks for, then English.
 *
 * The browser's list is matched on the language subtag alone — `ru-RU` and
 * `ru` are the same choice here — because this console translates a language,
 * not a region, and nothing in it formats currency.
 */
export function resolveLocale(stored: string | null, preferred: readonly string[] = []): Locale {
  if (isLocale(stored)) return stored
  for (const tag of preferred) {
    const base = tag.toLowerCase().split('-')[0]
    if (isLocale(base)) return base
  }
  return BASE_LOCALE
}

/** Keys present in the base catalogue and missing from a translation. Used by
 *  a test rather than by the app: an untranslated string is allowed at
 *  runtime, but it should be a decision somebody made, not a surprise. */
export function missingKeys(catalogs: Catalogs, locale: Locale): string[] {
  const base = catalogs[BASE_LOCALE]
  const target = catalogs[locale] ?? {}
  return Object.keys(base)
    .filter((key) => !(key in target))
    .sort()
}
