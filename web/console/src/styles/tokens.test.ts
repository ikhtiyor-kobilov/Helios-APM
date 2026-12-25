import { readFileSync } from 'node:fs'

import { describe, expect, it } from 'vitest'

import { glob } from '../test/glob'

/*
 * The palette has two themes now, and the day one is the one nobody reviewing
 * a dark console in the evening will look at. So the promise tokens.css makes
 * — every text colour readable on every surface, in both — is checked here,
 * not by eye.
 */

const ROOT = `${process.cwd()}/src/`
const SOURCE = readFileSync(`${ROOT}styles/tokens.css`, 'utf8')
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

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x)
  return (hi! + 0.05) / (lo! + 0.05)
}

const SURFACES = ['bg-base', 'bg-panel', 'bg-raised', 'bg-hover']
const TEXT = [
  'fg', 'fg-muted', 'fg-faint', 'accent-100', 'accent-300', 'secondary-300', 'secondary-500',
  'ok', 'warn', 'error', 'crit', 'idle',
  'grade-normal', 'grade-slow', 'grade-very-slow', 'grade-stalled', 'grade-error', 'grade-4xx', 'grade-suspicious',
]

describe.each([
  ['night', NIGHT],
  ['day', DAY],
])('the %s palette', (_, palette) => {
  it.each(TEXT)('reads --%s on every surface at WCAG AA', (text) => {
    for (const surface of SURFACES) {
      expect(contrast(palette[text]!, palette[surface]!), `--${text} on --${surface}`).toBeGreaterThanOrEqual(4.5)
    }
  })

  it('puts readable text on the accent fill', () => {
    expect(contrast(palette['on-accent']!, palette['accent-500']!)).toBeGreaterThanOrEqual(4.5)
  })
})

describe('the day theme', () => {
  it('is light and overrides every surface and text colour', () => {
    expect(SOURCE.slice(DAY_AT)).toContain('color-scheme: light')
    for (const name of [...SURFACES, 'bg-void', 'fg', 'fg-muted', 'fg-faint']) {
      expect(DAY[name], name).not.toBe(NIGHT[name])
    }
  })
})

/*
 * A raw rgba() in a stylesheet is a colour with one theme baked in: a white
 * tint that lifts a row by night is invisible on a white panel by day. Tints
 * are mixed from --wash and shadows from --shadow-ink instead. White insets
 * (the lit top edge of a gold button) are the exception: they are white in
 * both themes.
 */
describe('stylesheets', () => {
  it('carry no theme-bound rgba() outside tokens.css', () => {
    const offenders: string[] = []
    for (const file of glob(ROOT, '.css')) {
      if (file === 'styles/tokens.css' || file.includes('login')) continue
      const lines = readFileSync(`${ROOT}${file}`, 'utf8').split('\n')
      lines.forEach((line, i) => {
        for (const [match] of line.matchAll(/rgba?\([^)]*\)/g)) {
          if (/rgba\(255,\s*255,\s*255,/.test(match)) continue
          offenders.push(`${file}:${i + 1} ${match}`)
        }
      })
    }
    expect(offenders).toEqual([])
  })
})
