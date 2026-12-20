import { readFileSync } from 'node:fs'

import { describe, expect, it } from 'vitest'

import { glob } from '../test/glob'

/*
 * Nine breakpoints had grown (560 to 1200), so a panel folded at 720 beside
 * one that folded at 760, and nobody could say what "a phone" meant here.
 * The three that are allowed are listed in styles/tokens.css.
 */

const ROOT = `${process.cwd()}/src/`
const ALLOWED = new Set(['max-width: 700px', 'max-width: 900px', 'max-width: 1100px', 'min-width: 901px', 'min-width: 1101px'])

describe('breakpoints', () => {
  it('are the three the tokens name', () => {
    const strays: string[] = []
    for (const file of glob(ROOT, '.css')) {
      const css = readFileSync(`${ROOT}${file}`, 'utf8')
      for (const query of css.match(/@media[^{]*/g) ?? []) {
        for (const width of query.match(/(?:max|min)-width:\s*[\d.]+px/g) ?? []) {
          if (!ALLOWED.has(width.replace(/\s+/, ' '))) strays.push(`${file}: ${width}`)
        }
      }
    }
    expect(strays).toEqual([])
  })
})
