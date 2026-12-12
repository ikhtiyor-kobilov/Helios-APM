import { applyPreferences } from '../lib/preferences'
import { setClock } from '../lib/clock'
import { useEffect, useRef } from 'react'
import { useLocation, useNavigate, useSearchParams } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { useI18n } from '../i18n/I18nProvider'
import { isLocale } from '../i18n/i18n'
import { appTarget } from '../lib/app'
import { getPreferences, setPreferences } from '../lib/api'
import type { UserPreferences } from '../lib/api'
import { useTheme } from './ThemeProvider'
import { isThemeChoice } from './skyclock'

/*
 * The account's preferences, put in force when the console opens.
 *
 * What a link says wins over what a preference says: somebody who opens a link to
 * the last hour is looking at the last hour, whatever they usually start on. The
 * language and the theme also have a control in the account menu, so a change made
 * there is saved here too, or the next sign-in would quietly undo it.
 */

const HOME_PAGES = new Set(['/', '/applications'])

export function ApplyPreferences() {
  const { principal } = useAuth()
  const { locale, setLocale } = useI18n()
  const { choice, setChoice } = useTheme()
  const { pathname } = useLocation()
  const navigate = useNavigate()
  const [params, setParams] = useSearchParams()
  const stored = useRef<UserPreferences | null>(null)

  const person = principal?.auth_enabled === true && principal.user.kind === 'user'

  useEffect(() => {
    if (!person) return
    const controller = new AbortController()
    void getPreferences(controller.signal)
      .then((prefs) => {
        if (prefs.language && isLocale(prefs.language)) setLocale(prefs.language)
        if (prefs.theme && isThemeChoice(prefs.theme)) setChoice(prefs.theme)
        applyPreferences(prefs)

        const added: [string, string | undefined][] = [
          ['range', prefs.time_range],
          ['refresh', prefs.refresh],
          ['env', prefs.environment],
        ]
        const next = new URLSearchParams(params)
        for (const [key, value] of added) {
          if (value && !next.has(key)) next.set(key, value)
        }
        if (prefs.home_application && HOME_PAGES.has(pathname) && !next.has('app')) {
          navigate(appTarget(prefs.home_application, `?${next.toString()}`), { replace: true })
        } else if (next.toString() !== params.toString()) {
          setParams(next, { replace: true })
        }
        stored.current = prefs
      })
      .catch(() => {
        // A console that cannot read preferences is the console with its defaults.
      })
    return () => controller.abort()
    // Once, when the console opens. A later change is the person's, not this.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [person])

  // The account menu's two controls.
  useEffect(() => {
    const prefs = stored.current
    if (!prefs) return
    const language = prefs.language || locale
    const theme = prefs.theme || choice
    if (language === locale && theme === choice) return
    stored.current = { ...prefs, language: locale, theme: choice }
    // Read again and change only the two fields: the copy from startup has
    // not seen a star clicked since, and writing it back would take it away.
    void getPreferences()
      .then((fresh) => setPreferences({ ...fresh, language: locale, theme: choice }))
      .catch(() => {})
  }, [locale, choice])

  useEffect(
    () => () => {
      delete document.documentElement.dataset.density
      delete document.documentElement.dataset.motion
      setClock({})
    },
    [],
  )

  return null
}
