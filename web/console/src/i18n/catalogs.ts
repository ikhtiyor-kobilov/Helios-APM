import type { Catalog, Catalogs, Locale } from './i18n'
import { en } from './locales/en'

/*
 * The string catalogues.
 *
 * English is the base and is complete by definition; a key missing from
 * another catalogue falls back to it, so a partial translation degrades to a
 * usable screen rather than to a page of dotted key names.
 *
 * English is in the main bundle and the others are chunks of their own,
 * fetched only by somebody who reads that language: the three together were
 * 380 kB of the first download, and two thirds of it was a language the
 * reader had not chosen. main.tsx loads the reader's before the first render,
 * so nobody sees the console flash through English on the way.
 *
 * Keys are namespaced by where they are used (`nav.`, `shell.`, `glossary.`),
 * because the alternative — keying by the English sentence — makes every
 * copy-edit a translation change in three files.
 *
 * Plural keys carry their form as a suffix: `.one` / `.few` / `.many` /
 * `.other`. Russian uses all four minus `other`; Uzbek uses only `.other`,
 * which is a property of the language and not an unfinished translation.
 */

export const catalogs: Catalogs = { en }

const loaders: Record<Exclude<Locale, 'en'>, () => Promise<Catalog>> = {
  uz: () => import('./locales/uz').then((module) => module.uz),
  ru: () => import('./locales/ru').then((module) => module.ru),
}

/** Makes a locale's catalogue available. Resolves at once for English and for
 *  one already loaded; a failed fetch leaves the locale on the English
 *  fallback rather than failing the console. */
export async function loadCatalog(locale: Locale): Promise<void> {
  if (locale === 'en' || catalogs[locale]) return
  try {
    catalogs[locale] = await loaders[locale]()
  } catch {
    // Offline, or a deploy replaced the chunk under an open tab: English.
  }
}
