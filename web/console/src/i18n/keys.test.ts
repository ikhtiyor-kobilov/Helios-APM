import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

import type { StatementVerdict } from '../lib/api/incidents'
import { en } from './locales/en'

/*
 * Every key the console names in source is in the English catalogue.
 *
 * A missing key renders as itself — "incidents.title" in a page heading —
 * and nothing else catches it: the catalogue tests compare catalogues with
 * each other, not with what the code asks for. Literal keys only; a key built
 * from a template is checked where its parts are listed.
 */

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return name === 'locales' ? [] : sources(path)
    return /\.tsx?$/.test(name) && !/\.test\.tsx?$/.test(name) ? [path] : []
  })
}

describe('catalogue coverage', () => {
  it('has every key the source asks for', () => {
    const known = new Set(Object.keys(en).map((key) => key.replace(/\.(one|few|many|other)$/, '')))
    const missing: string[] = []
    for (const file of sources(join(__dirname, '..'))) {
      const text = readFileSync(file, 'utf8')
      for (const match of text.matchAll(/\b(?:t|tn|tx)\(\s*'([a-zA-Z0-9_.]+)'/g)) {
        if (!known.has(match[1]!)) missing.push(`${file.split('/src/')[1]}: ${match[1]}`)
      }
    }
    expect(missing).toEqual([])
  })
})

describe('keys built from server enums', () => {
  // A Record over the union fails typecheck when the API grows a verdict the
  // catalogue has not heard of; "repeated" rendered as its raw key that way.
  const verdicts: Record<StatementVerdict, true> = { slower: true, amplified: true, repeated: true, failing: true, new: true }
  it('names every statement verdict', () => {
    const missing = Object.keys(verdicts).filter((v) => !(`inv.statements.verdict.${v}` in en))
    expect(missing).toEqual([])
  })
})
