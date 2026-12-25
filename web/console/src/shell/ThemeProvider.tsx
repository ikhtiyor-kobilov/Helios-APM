import { prefersReducedMotion } from '../lib/motion'
import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'
import { flushSync } from 'react-dom'

import { readerPlace, sunAt } from './sky'
import { isThemeChoice, settleTheme, skyGlow, sunTheme, themeFor, twilightDepth, twilightSurfaces } from './skyclock'
import type { Theme, ThemeChoice } from './skyclock'
import './theme-fade.css'

/*
 * Day and night for the console.
 *
 * SIRIUS is the sun, so the console keeps the reader's day: a light sky while
 * the sun is up and the darkest theme it has while it is not. The theme is an
 * attribute on <html> (tokens.css swaps the palette on it), and it is set by the
 * signed-in shell only: the sign-in page is a service graph in black space and
 * stays a night page whatever the hour.
 *
 * The sun does not get to change a page under somebody's hands. How the change
 * is spread out over the evening is in skyclock.ts; this runs it.
 *
 * The choice is per browser, like the language: it is how this reader's room
 * is lit, not a property of their account.
 */

const STORAGE_KEY = 'sirius.theme'

/* The sky moves slowly and this is the whole of its work: a few custom
   properties, twice a minute. */
const TICK_MS = 30_000

interface ThemeValue {
  choice: ThemeChoice
  theme: Theme
  setChoice: (next: ThemeChoice) => void
}

const ThemeContext = createContext<ThemeValue | null>(null)

function storedChoice(): ThemeChoice {
  try {
    const value = window.localStorage.getItem(STORAGE_KEY)
    return isThemeChoice(value) ? value : 'auto'
  } catch {
    return 'auto'
  }
}

/** Runs a change as a slow fade of the whole page, where the browser can. */
function fade(change: () => void) {
  const reduced = prefersReducedMotion()
  if (document.hidden || reduced || !document.startViewTransition) {
    change()
    return
  }
  document.documentElement.dataset.themeFade = 'sun'
  const transition = document.startViewTransition(() => flushSync(change))
  void transition.finished.finally(() => {
    delete document.documentElement.dataset.themeFade
  })
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [choice, setChoiceState] = useState<ThemeChoice>(storedChoice)
  const [sunShown, setSunShown] = useState<Theme>(() => sunTheme(new Date()))
  const theme = choice === 'auto' ? sunShown : choice

  const lastTouch = useRef(0)
  const shown = useRef(sunShown)
  shown.current = sunShown

  // Set before paint, so a day console never flashes its night palette first.
  useLayoutEffect(() => {
    const root = document.documentElement
    root.dataset.theme = theme
    return () => {
      delete root.dataset.theme
    }
  }, [theme])

  // Everything the sky sets by the minute: the surfaces, and the glow behind them.
  const paintSky = useCallback(
    (now: Date) => {
      const root = document.documentElement
      const place = readerPlace(now)
      const depth = choice === 'auto' ? twilightDepth(sunAt(now, place).elevation) : 0
      for (const [name, value] of Object.entries(twilightSurfaces(theme, depth))) {
        if (depth > 0) root.style.setProperty(name, value)
        else root.style.removeProperty(name)
      }
      for (const [name, value] of Object.entries(skyGlow(now, place))) root.style.setProperty(name, value)
    },
    [choice, theme],
  )

  useLayoutEffect(() => {
    paintSky(new Date())
    return () => {
      const root = document.documentElement
      for (const name of Object.keys(twilightSurfaces(theme, 0))) root.style.removeProperty(name)
      for (const name of Object.keys(skyGlow(new Date()))) root.style.removeProperty(name)
    }
  }, [paintSky, theme])

  useEffect(() => {
    lastTouch.current = Date.now()
    const touched = () => {
      lastTouch.current = Date.now()
    }
    const tick = () => {
      const now = new Date()
      paintSky(now)
      if (choice !== 'auto') return
      const place = readerPlace(now)
      const next = settleTheme(shown.current, themeFor('auto', now, place), {
        elevation: sunAt(now, place).elevation,
        stillMs: Date.now() - lastTouch.current,
        hidden: document.hidden,
      })
      if (next !== shown.current) fade(() => setSunShown(next))
    }
    const timer = setInterval(tick, TICK_MS)
    // A timer does not fire on a sleeping laptop, so coming back is a tick too.
    document.addEventListener('visibilitychange', tick)
    window.addEventListener('focus', tick)
    const touches = ['pointerdown', 'pointermove', 'keydown', 'wheel'] as const
    for (const name of touches) window.addEventListener(name, touched, { passive: true })
    return () => {
      clearInterval(timer)
      document.removeEventListener('visibilitychange', tick)
      window.removeEventListener('focus', tick)
      for (const name of touches) window.removeEventListener(name, touched)
    }
  }, [choice, paintSky])

  const setChoice = useCallback((next: ThemeChoice) => {
    if (!isThemeChoice(next)) return
    try {
      window.localStorage.setItem(STORAGE_KEY, next)
    } catch {
      // Applies to this session even where it cannot be remembered.
    }
    // Asked for by hand, so it happens now, whatever the sun's patience.
    setSunShown(sunTheme(new Date()))
    setChoiceState(next)
  }, [])

  const value = useMemo(() => ({ choice, theme, setChoice }), [choice, theme, setChoice])

  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>
}

/**
 * The theme in force. Outside the shell (the sign-in page, a component under
 * test on its own) it is the night, with nothing to choose.
 */
export function useTheme(): ThemeValue & { available: boolean } {
  const value = useContext(ThemeContext)
  if (value) return { ...value, available: true }
  return { choice: 'night', theme: 'night', setChoice: () => {}, available: false }
}
