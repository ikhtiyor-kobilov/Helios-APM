import { TWILIGHT_DEGREES, moonLight, moonPhase, readerPlace, sunAt } from './sky'
import type { Place } from './sky'

/*
 * Which theme the reader gets, and when. Pure, so it is a unit test rather
 * than a screenshot.
 *
 * A palette cannot simply slide from one theme to the other: half way, the text
 * and the page behind it are the same grey. So the change has three parts.
 *
 *   - The sky behind the panels moves all day, a little at a time.
 *   - Through twilight the surfaces walk toward the other theme, as far as the
 *     text on them stays readable (twilightSurfaces, checked in the test), so
 *     the gap left to cross is the smallest it can be.
 *   - That gap is crossed once, as a slow fade, and not while somebody is working:
 *     settleTheme waits for a pause, and only the end of twilight overrules it.
 */

export type ThemeChoice = 'auto' | 'day' | 'night'
export type Theme = 'day' | 'night'

export const THEME_CHOICES: readonly ThemeChoice[] = ['auto', 'day', 'night']

export function isThemeChoice(value: unknown): value is ThemeChoice {
  return typeof value === 'string' && (THEME_CHOICES as readonly string[]).includes(value)
}

/** The theme the sun asks for at a moment: light while it is above the horizon. */
export function sunTheme(at: Date, place: Place = readerPlace(at)): Theme {
  return sunAt(at, place).elevation >= 0 ? 'day' : 'night'
}

/** The theme for a choice at a moment. */
export function themeFor(choice: ThemeChoice, at: Date, place: Place = readerPlace(at)): Theme {
  return choice === 'auto' ? sunTheme(at, place) : choice
}

/** How long a reader has to be still before the theme may change under them. */
export const QUIET_MS = 45_000

export interface Moment {
  /** The sun's height now. */
  elevation: number
  /** How long ago the reader last touched anything. */
  stillMs: number
  /** The tab is not on screen, so nothing can be seen to change. */
  hidden: boolean
}

/**
 * The theme to show next, given the one on screen and the one the sun asks for.
 *
 * It holds the old one while somebody is working, for as long as twilight lasts:
 * a dim day palette is still a readable one. Past twilight it gives way, because
 * a white page in full dark is the glare this exists to spare.
 */
export function settleTheme(shown: Theme, wanted: Theme, moment: Moment): Theme {
  if (shown === wanted) return shown
  if (moment.hidden || moment.stillMs >= QUIET_MS) return wanted
  return Math.abs(moment.elevation) >= TWILIGHT_DEGREES ? wanted : shown
}

/** How deep into twilight the sun is: 0 outside it, 1 on the horizon. */
export function twilightDepth(elevation: number): number {
  return Math.max(0, 1 - Math.abs(elevation) / TWILIGHT_DEGREES)
}

type Hex = `#${string}`

/* Each surface from the theme's own value to the furthest it can go toward the
   other theme with every text colour still at WCAG AA on it. The starts repeat
   tokens.css, and the test holds the two together. */
export const TWILIGHT_SURFACES: Record<Theme, Record<string, readonly [Hex, Hex]>> = {
  night: {
    'bg-void': ['#010205', '#0a0e18'],
    'bg-base': ['#03040a', '#0e1320'],
    'bg-panel': ['#090b14', '#141a2a'],
    'bg-raised': ['#0f121e', '#191f30'],
    'bg-hover': ['#161a29', '#1e2639'],
    'bg-active': ['#1f2538', '#2a3350'],
  },
  day: {
    'bg-void': ['#e6edf6', '#d9e0ea'],
    'bg-base': ['#edf3fa', '#e0e6ee'],
    'bg-panel': ['#ffffff', '#ecf0f5'],
    'bg-raised': ['#f5f8fc', '#e4e9f0'],
    'bg-hover': ['#ebf1f8', '#dce3ec'],
    'bg-active': ['#dde6f2', '#d3dbe7'],
  },
}

function mix(from: Hex, to: Hex, amount: number): string {
  const channel = (hex: string, at: number) => parseInt(hex.slice(at, at + 2), 16)
  const out = [1, 3, 5].map((at) => {
    const value = Math.round(channel(from, at) + (channel(to, at) - channel(from, at)) * amount)
    return value.toString(16).padStart(2, '0')
  })
  return `#${out.join('')}`
}

/** The surfaces for a theme at a depth of twilight, as custom properties. */
export function twilightSurfaces(theme: Theme, depth: number): Record<string, string> {
  const out: Record<string, string> = {}
  for (const [name, [from, to]] of Object.entries(TWILIGHT_SURFACES[theme])) {
    out[`--${name}`] = mix(from, to, depth)
  }
  return out
}

/**
 * The light behind the panels: where it stands and how strong it is.
 *
 * The sun by day, warmer and stronger low on the horizon. The moon by night, as
 * bright as it is full and only while it is up: it rises about fifty minutes
 * later each day, which is its phase turned into an hour angle.
 */
export function skyGlow(at: Date, place: Place = readerPlace(at)): Record<string, string> {
  const sun = sunAt(at, place)
  if (sun.elevation > -TWILIGHT_DEGREES) {
    const depth = twilightDepth(sun.elevation)
    const hue = depth === 0 ? 'var(--accent-500)' : sun.rising ? 'var(--sky-dawn)' : 'var(--sky-dusk)'
    return {
      '--sky-x': `${(50 + 50 * Math.sin(sun.hourAngle)).toFixed(1)}%`,
      '--sky-y': `${Math.min(30, Math.max(-10, 28 - sun.elevation)).toFixed(1)}%`,
      '--sky-hue': hue,
      '--sky-strength': `${(7 + 7 * depth).toFixed(1)}%`,
    }
  }
  const phase = moonPhase(at)
  const hourAngle = sun.hourAngle - 2 * Math.PI * phase
  const up = Math.cos(hourAngle) > 0
  return {
    '--sky-x': `${(50 + 50 * Math.sin(hourAngle)).toFixed(1)}%`,
    '--sky-y': `${(12 - 22 * Math.cos(hourAngle)).toFixed(1)}%`,
    '--sky-hue': 'var(--lunar-500)',
    '--sky-strength': `${(up ? 2 + 7 * moonLight(phase) : 0).toFixed(1)}%`,
  }
}
