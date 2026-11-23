import { describe, expect, it } from 'vitest'

import { catalogs } from './catalogs'
import {
  BASE_LOCALE,
  LOCALES,
  interpolate,
  isLocale,
  missingKeys,
  PLURAL_FORMS,
  pluralForm,
  resolveLocale,
  splitTemplate,
  translate,
  translatePlural,
} from './i18n'
import type { Catalogs } from './i18n'

/*
 * Translation's decisions: which form a count takes, what happens to a key
 * nobody translated, and which language the console opens in.
 */

describe('pluralForm', () => {
  it('gives Russian its three forms', () => {
    expect(pluralForm('ru', 1)).toBe('one')
    expect(pluralForm('ru', 21)).toBe('one')
    expect(pluralForm('ru', 11)).toBe('many')
    expect(pluralForm('ru', 2)).toBe('few')
    expect(pluralForm('ru', 24)).toBe('few')
    expect(pluralForm('ru', 14)).toBe('many')
    expect(pluralForm('ru', 5)).toBe('many')
  })

  it('gives Uzbek one form, which is the language and not an omission', () => {
    expect(pluralForm('uz', 1)).toBe('other')
    expect(pluralForm('uz', 5)).toBe('other')
  })

  it('gives English two', () => {
    expect(pluralForm('en', 1)).toBe('one')
    expect(pluralForm('en', 0)).toBe('other')
  })
})

describe('interpolate', () => {
  it('fills placeholders', () => {
    expect(interpolate('{count} of {total}', { count: 3, total: 9 })).toBe('3 of 9')
  })

  it('leaves an unfilled placeholder visible rather than writing undefined', () => {
    expect(interpolate('{count} left')).toBe('{count} left')
  })
})

describe('translate', () => {
  const fixture: Catalogs = {
    en: { hello: 'Hello {name}', only: 'English only' },
    uz: { hello: 'Salom {name}' },
    ru: { hello: 'Привет, {name}' },
  }

  it('uses the locale, then English, then the key', () => {
    expect(translate(fixture, 'uz', 'hello', { name: 'Ada' })).toBe('Salom Ada')
    expect(translate(fixture, 'uz', 'only')).toBe('English only')
    expect(translate(fixture, 'uz', 'nothing.here')).toBe('nothing.here')
  })
})

describe('translatePlural', () => {
  it('picks the form the locale needs', () => {
    expect(translatePlural(catalogs, 'ru', 'views.count', 1)).toBe('1 сохранённый вид')
    expect(translatePlural(catalogs, 'ru', 'views.count', 3)).toBe('3 сохранённых вида')
    expect(translatePlural(catalogs, 'ru', 'views.count', 7)).toBe('7 сохранённых видов')
  })

  it('falls back to the catalogue’s one form when a language has only one', () => {
    expect(translatePlural(catalogs, 'uz', 'views.count', 5)).toBe('5 ta saqlangan koʻrinish')
    expect(translatePlural(catalogs, 'uz', 'views.count', 1)).toBe('1 ta saqlangan koʻrinish')
  })
})

describe('splitTemplate', () => {
  /*
   * The reason this exists rather than two keys around an element: the element
   * does not sit in the same place in every language. "Widen the window, or
   * connect a service" puts the link last in English and Russian and in the
   * middle in Uzbek, and a before/after pair would force English word order on
   * both of them.
   */
  it('splits a sentence into its text and its placeholders', () => {
    expect(splitTemplate('Nothing yet — {link} to start.')).toEqual([
      { text: 'Nothing yet — ' },
      { param: 'link' },
      { text: ' to start.' },
    ])
  })

  it('handles a placeholder at either end, and a sentence with none', () => {
    expect(splitTemplate('{path} is not part of the console.')).toEqual([
      { param: 'path' },
      { text: ' is not part of the console.' },
    ])
    expect(splitTemplate('ends with {command}')).toEqual([
      { text: 'ends with ' },
      { param: 'command' },
    ])
    expect(splitTemplate('plain text')).toEqual([{ text: 'plain text' }])
  })
})

describe('resolveLocale', () => {
  it('prefers the stored choice', () => {
    expect(resolveLocale('ru', ['en-GB'])).toBe('ru')
  })

  it('matches the browser on the language, not the region', () => {
    expect(resolveLocale(null, ['ru-RU', 'en-US'])).toBe('ru')
    expect(resolveLocale(null, ['uz-Latn-UZ'])).toBe('uz')
  })

  it('falls back to English for a language this console does not speak', () => {
    expect(resolveLocale(null, ['de-DE'])).toBe(BASE_LOCALE)
    expect(resolveLocale('klingon', [])).toBe(BASE_LOCALE)
  })
})

describe('isLocale', () => {
  it('rejects anything that is not one of the three', () => {
    expect(LOCALES.every(isLocale)).toBe(true)
    expect(isLocale('fr')).toBe(false)
    expect(isLocale(null)).toBe(false)
  })
})

/*
 * The catalogues themselves. An untranslated string is allowed — it falls back
 * to English — but it has to be a decision, so this lists what is missing and
 * fails on anything the shipped translations have not covered.
 */
describe('catalogues', () => {
  it('translate every key, except the plural forms a language does not have', () => {
    for (const locale of ['uz', 'ru'] as const) {
      const missing = missingKeys(catalogs, locale).filter((key) => {
        // A plural form the language never produces is not a missing string:
        // Russian has no `other` for an integer, Uzbek has only `other`.
        const match = /\.(one|few|many|other)$/.exec(key)
        if (!match) return true
        return (PLURAL_FORMS[locale] as readonly string[]).includes(match[1]!)
      })
      expect(missing, `${locale} is missing keys`).toEqual([])
    }
  })

  it('has no key in a translation that the base catalogue does not define', () => {
    for (const locale of ['uz', 'ru'] as const) {
      const extra = Object.keys(catalogs[locale] ?? {}).filter((key) => {
        if (key in catalogs.en) return false
        // A plural form the base language does not need is not an extra key.
        return !/\.(one|few|many|other)$/.test(key)
      })
      expect(extra, `${locale} has keys nothing uses`).toEqual([])
    }
  })
})
