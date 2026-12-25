import { readFileSync } from 'node:fs'

import { describe, expect, it } from 'vitest'

import {
  QUIET_MS,
  TWILIGHT_SURFACES,
  isThemeChoice,
  settleTheme,
  skyGlow,
  themeFor,
  twilightDepth,
  twilightSurfaces,
} from './skyclock'
import type { Place } from './sky'

const TASHKENT: Place = { lat: 41.3, lon: 69.3 }
const at = (hours: number, minutes = 0) => new Date(Date.UTC(2026, 9, 16, hours - 5, minutes))

describe('the theme', () => {
  it('is light while the sun is up when left to the sky', () => {
    expect(themeFor('auto', at(12), TASHKENT)).toBe('day')
    expect(themeFor('auto', at(7, 30), TASHKENT)).toBe('day')
    expect(themeFor('auto', at(6), TASHKENT)).toBe('night')
    expect(themeFor('auto', at(18, 30), TASHKENT)).toBe('night')
    expect(themeFor('auto', at(2), TASHKENT)).toBe('night')
  })

  it('is what the reader chose when they chose', () => {
    expect(themeFor('day', at(2), TASHKENT)).toBe('day')
    expect(themeFor('night', at(12), TASHKENT)).toBe('night')
  })

  it('accepts only the three choices from storage', () => {
    expect(isThemeChoice('auto')).toBe(true)
    expect(isThemeChoice('night')).toBe(true)
    expect(isThemeChoice('dark')).toBe(false)
    expect(isThemeChoice(null)).toBe(false)
  })
})

describe('changing the theme under a reader', () => {
  const working = { elevation: -2, stillMs: 1_000, hidden: false }

  it('waits while somebody is working, through twilight', () => {
    expect(settleTheme('day', 'night', working)).toBe('day')
  })

  it('goes at the first pause', () => {
    expect(settleTheme('day', 'night', { ...working, stillMs: QUIET_MS })).toBe('night')
  })

  it('goes at once when the tab is not on screen', () => {
    expect(settleTheme('day', 'night', { ...working, hidden: true })).toBe('night')
  })

  it('stops waiting when twilight ends', () => {
    expect(settleTheme('day', 'night', { ...working, elevation: -6 })).toBe('night')
    expect(settleTheme('night', 'day', { ...working, elevation: 6 })).toBe('day')
  })

  it('has nothing to do when the two agree', () => {
    expect(settleTheme('night', 'night', working)).toBe('night')
  })
})

describe('twilight', () => {
  it('is deepest on the horizon and over six degrees away', () => {
    expect(twilightDepth(0)).toBe(1)
    expect(twilightDepth(3)).toBe(0.5)
    expect(twilightDepth(-3)).toBe(0.5)
    expect(twilightDepth(6)).toBe(0)
    expect(twilightDepth(40)).toBe(0)
  })

  it('starts each surface where the theme has it', () => {
    expect(twilightSurfaces('night', 0)['--bg-panel']).toBe('#090b14')
    expect(twilightSurfaces('day', 0)['--bg-panel']).toBe('#ffffff')
  })

  it('walks each surface to its end', () => {
    expect(twilightSurfaces('night', 1)['--bg-panel']).toBe('#141a2a')
    expect(twilightSurfaces('day', 1)['--bg-panel']).toBe('#ecf0f5')
    expect(twilightSurfaces('day', 0.5)['--bg-panel']).toBe('#f6f8fa')
  })
})

/* The promise tokens.css makes, kept at the far end of twilight: a surface that
   walks further than this has text on it nobody can read. */
describe('the surfaces at the deepest twilight', () => {
  const SOURCE = readFileSync(`${process.cwd()}/src/styles/tokens.css`, 'utf8')
  const DAY_AT = SOURCE.indexOf(":root[data-theme='day']")

  function hexes(block: string): Record<string, string> {
    const out: Record<string, string> = {}
    for (const [, name, value] of block.matchAll(/--([a-z0-9-]+):\s*(#[0-9a-f]{6})\b/g)) out[name!] = value!
    return out
  }
  const NIGHT = hexes(SOURCE.slice(0, DAY_AT))
  const DAY = { ...NIGHT, ...hexes(SOURCE.slice(DAY_AT)) }

  function luminance(hex: string): number {
    const [r, g, b] = [1, 3, 5].map((i) => {
      const c = parseInt(hex.slice(i, i + 2), 16) / 255
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
    })
    return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!
  }
  const contrast = (a: string, b: string) => {
    const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x)
    return (hi! + 0.05) / (lo! + 0.05)
  }

  const SURFACES = ['bg-base', 'bg-panel', 'bg-raised', 'bg-hover']
  const TEXT = [
    'fg', 'fg-muted', 'fg-faint', 'accent-100', 'accent-300', 'secondary-300', 'secondary-500',
    'ok', 'warn', 'error', 'crit', 'idle',
    'grade-normal', 'grade-slow', 'grade-very-slow', 'grade-stalled', 'grade-error', 'grade-4xx', 'grade-suspicious',
  ]

  it.each([
    ['night', NIGHT],
    ['day', DAY],
  ] as const)('reads every text colour at WCAG AA in the %s theme', (theme, palette) => {
    for (const surface of SURFACES) {
      const hex = TWILIGHT_SURFACES[theme][surface]![1]
      for (const text of TEXT) {
        expect(contrast(palette[text]!, hex), `--${text} on --${surface}`).toBeGreaterThanOrEqual(4.5)
      }
    }
  })

  it.each([
    ['night', NIGHT],
    ['day', DAY],
  ] as const)('starts from what tokens.css says in the %s theme', (theme, palette) => {
    for (const [surface, [from]] of Object.entries(TWILIGHT_SURFACES[theme])) {
      expect(from, surface).toBe(palette[surface])
    }
  })
})

describe('the light behind the panels', () => {
  it('stands east in the morning and west in the afternoon', () => {
    expect(parseFloat(skyGlow(at(9), TASHKENT)['--sky-x']!)).toBeLessThan(50)
    expect(parseFloat(skyGlow(at(16), TASHKENT)['--sky-x']!)).toBeGreaterThan(50)
  })

  it('is the sun by day and warmer low down', () => {
    expect(skyGlow(at(12), TASHKENT)['--sky-hue']).toBe('var(--accent-500)')
    expect(skyGlow(at(17, 50), TASHKENT)['--sky-hue']).toBe('var(--sky-dusk)')
    expect(skyGlow(at(6, 50), TASHKENT)['--sky-hue']).toBe('var(--sky-dawn)')
  })

  it('is the moon by night', () => {
    expect(skyGlow(at(23), TASHKENT)['--sky-hue']).toBe('var(--lunar-500)')
  })
})
