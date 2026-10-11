import { createContext, Fragment, useCallback, useContext, useEffect, useMemo, useState } from 'react'
import type { ReactNode } from 'react'

import { catalogs, loadCatalog } from './catalogs'
import {
  BASE_LOCALE,
  LOCALES,
  isLocale,
  resolveLocale,
  splitTemplate,
  translate,
  translatePlural,
} from './i18n'
import type { Locale, Params } from './i18n'

/*
 * The React side of translation.
 *
 * The chosen locale lives in localStorage rather than on the server: it is a
 * property of the person at the screen, not of their account, and an operator
 * who reads Russian at their desk and English on the incident-response laptop
 * should not have to change a profile to do it.
 *
 * `document.documentElement.lang` is kept in step, because that is what a
 * screen reader reads the page with and what the browser hyphenates by.
 */

const STORAGE_KEY = 'helios.locale'

export interface I18nValue {
  locale: Locale
  setLocale: (locale: Locale) => void
  /** Translate a key. Missing keys fall back to English and then to the key
   *  itself, which is the form that can be found with grep. */
  t: (key: string, params?: Params) => string
  /** Translate a counted key, choosing the plural form the locale needs. */
  tn: (key: string, count: number, params?: Params) => string
  /** Translate a key whose sentence has something other than text in it — a
   *  link, a command, a service name. The placeholder stays inside the one
   *  translated string, so each language keeps its own word order. */
  tx: (key: string, nodes: Record<string, ReactNode>) => ReactNode
  locales: readonly Locale[]
}

const I18nContext = createContext<I18nValue | null>(null)

function storedLocale(): string | null {
  try {
    return window.localStorage.getItem(STORAGE_KEY)
  } catch {
    // A browser with storage disabled still has to render a console.
    return null
  }
}

/** The locale the console opens in: the reader's last choice, then their
 *  browser's languages, then English. */
export function preferredLocale(): Locale {
  return resolveLocale(storedLocale(), navigator.languages ?? [navigator.language])
}

export function I18nProvider({ children, initial }: { children: ReactNode; initial?: Locale }) {
  const [locale, setLocaleState] = useState<Locale>(() => initial ?? preferredLocale())

  useEffect(() => {
    document.documentElement.lang = locale
  }, [locale])

  const setLocale = useCallback((next: Locale) => {
    if (!isLocale(next)) return
    try {
      window.localStorage.setItem(STORAGE_KEY, next)
    } catch {
      // The choice still applies to this session; it just will not survive a
      // reload, which is better than refusing to switch at all.
    }
    // Switched once its catalogue is here, so the screen goes from one whole
    // language to the other rather than through a moment of English.
    void loadCatalog(next).then(() => setLocaleState(next))
  }, [])

  // A locale chosen before its catalogue arrived (a provider given `initial`,
  // a stored choice main.tsx did not preload) re-renders when it lands.
  const [, setLoaded] = useState(0)
  useEffect(() => {
    if (catalogs[locale]) return
    let live = true
    void loadCatalog(locale).then(() => {
      if (live) setLoaded((n) => n + 1)
    })
    return () => {
      live = false
    }
  }, [locale])

  const value = useMemo<I18nValue>(
    () => ({
      locale,
      setLocale,
      t: (key, params) => translate(catalogs, locale, key, params),
      tn: (key, count, params) => translatePlural(catalogs, locale, key, count, params),
      tx: (key, nodes) => assemble(locale, key, nodes),
      locales: LOCALES,
    }),
    [locale, setLocale],
  )

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>
}

/*
 * Outside a provider this falls back to English rather than throwing.
 *
 * A missing provider is a wiring mistake, and the cost of that mistake should
 * be an untranslated screen, not a blank one: half this console is rendered
 * inside error boundaries and test harnesses that mount one component alone.
 */
export function useI18n(): I18nValue {
  const value = useContext(I18nContext)
  if (value) return value
  return {
    locale: 'en',
    setLocale: () => {},
    t: (key, params) => translate(catalogs, 'en', key, params),
    tn: (key, count, params) => translatePlural(catalogs, 'en', key, count, params),
    tx: (key, nodes) => assemble('en', key, nodes),
    locales: LOCALES,
  }
}

/** Builds the translated sentence with nodes in the placeholders. The key
 *  itself is returned when nothing has it, matching `translate`: a string that
 *  can be found with grep beats a blank space nobody notices. */
function assemble(locale: Locale, key: string, nodes: Record<string, ReactNode>): ReactNode {
  const template = catalogs[locale]?.[key] ?? catalogs[BASE_LOCALE]?.[key] ?? key
  return splitTemplate(template).map((part, index) => (
    <Fragment key={index}>{'text' in part ? part.text : (nodes[part.param] ?? `{${part.param}}`)}</Fragment>
  ))
}

/** The common case: just the translate function. */
export function useT(): (key: string, params?: Params) => string {
  return useI18n().t
}
