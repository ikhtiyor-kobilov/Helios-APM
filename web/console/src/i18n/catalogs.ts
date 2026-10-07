import type { Catalogs } from './i18n'
import { en } from './locales/en'
import { ru } from './locales/ru'
import { uz } from './locales/uz'

/*
 * The string catalogues.
 *
 * English is the base and is complete by definition; a key missing from
 * another catalogue falls back to it, so a partial translation degrades to a
 * usable screen rather than to a page of dotted key names.
 *
 * Keys are namespaced by where they are used (`nav.`, `shell.`, `glossary.`),
 * because the alternative — keying by the English sentence — makes every
 * copy-edit a translation change in three files.
 *
 * Plural keys carry their form as a suffix: `.one` / `.few` / `.many` /
 * `.other`. Russian uses all four minus `other`; Uzbek uses only `.other`,
 * which is a property of the language and not an unfinished translation.
 */

export const catalogs: Catalogs = { en, uz, ru }
