import { createContext, useCallback, useContext, useEffect, useLayoutEffect, useState } from 'react'
import type { ReactNode } from 'react'

import { msUntilNextPhase } from './sky'
import { isThemeChoice, themeFor } from './skyclock'
import type { Theme, ThemeChoice } from './skyclock'

/*
 * Day and night for the console.
 *
 * HELIOS is the sun, so the console keeps the reader's day: a light sky while
 * it is light out and the darkest theme it has while it is not. The theme is
 * an attribute on <html> (tokens.css swaps the palette on it), and it is set
 * by the signed-in shell only: the sign-in page is a service graph in black
 * space and stays a night page whatever the hour.
 *
 * The choice is per browser, like the language: it is how this reader's room
 * is lit, not a property of their account.
 */

const STORAGE_KEY = 'helios.theme'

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

/*
 * The clock, re-read at every phase boundary and whenever the tab comes back
 * (a timer armed for hours does not fire on a sleeping laptop), so a console
 * left open over a shift turns light in the morning without a reload.
 */
function usePhaseClock(): Date {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>
    const sync = () => {
      const current = new Date()
      setNow(current)
      clearTimeout(timer)
      timer = setTimeout(sync, msUntilNextPhase(current))
    }
    timer = setTimeout(sync, msUntilNextPhase(new Date()))
    document.addEventListener('visibilitychange', sync)
    window.addEventListener('focus', sync)
    return () => {
      clearTimeout(timer)
      document.removeEventListener('visibilitychange', sync)
      window.removeEventListener('focus', sync)
    }
  }, [])
  return now
}

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [choice, setChoiceState] = useState<ThemeChoice>(storedChoice)
  const now = usePhaseClock()
  const theme = themeFor(choice, now)

  // Before paint, so a day console never flashes its night palette first.
  useLayoutEffect(() => {
    const root = document.documentElement
    root.dataset.theme = theme
    return () => {
      delete root.dataset.theme
    }
  }, [theme])

  const setChoice = useCallback((next: ThemeChoice) => {
    if (!isThemeChoice(next)) return
    try {
      window.localStorage.setItem(STORAGE_KEY, next)
    } catch {
      // Applies to this session even where it cannot be remembered.
    }
    setChoiceState(next)
  }, [])

  return <ThemeContext.Provider value={{ choice, theme, setChoice }}>{children}</ThemeContext.Provider>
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
