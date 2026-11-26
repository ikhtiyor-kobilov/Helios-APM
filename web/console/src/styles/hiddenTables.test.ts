import { readFileSync, readdirSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

/*
 * A table is never the element that is visually hidden.
 *
 * .sr-only sizes its element to 1px, and a table ignores that: it is as tall
 * as its rows. Absolutely placed, a 24-hour chart's table stood 2 400px tall
 * and the transaction page scrolled through a blank stretch below its last
 * panel (prod, 2026-11-26). The table goes inside a hidden box instead. jsdom
 * has no layout to measure, so the rule is read from the source.
 */

function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return sources(path)
    return /\.tsx$/.test(name) && !/\.test\.tsx$/.test(name) ? [path] : []
  })
}

describe('hidden tables', () => {
  it('hides a table by the box around it, never by its own class', () => {
    const offenders: string[] = []
    for (const file of sources(join(__dirname, '..'))) {
      const text = readFileSync(file, 'utf8')
      if (/<table[^>]*className="[^"]*\b(sr-only|visually-hidden)\b/.test(text)) offenders.push(file.split(/[\\/]src[\\/]/)[1]!)
    }
    expect(offenders).toEqual([])
  })
})
