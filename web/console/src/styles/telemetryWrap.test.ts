import { readFileSync } from 'node:fs'

import { describe, expect, it } from 'vitest'

/*
 * Telemetry text has to be allowed to break inside a word.
 *
 * A log body is JSON with no spaces, an operation is a URL, an error is a host
 * name and a path. One such word can be wider than a phone, and a word that
 * cannot break sets the narrowest width of everything around it: on a phone
 * the log root-cause panel pushed its window sideways, with the Close button
 * off the screen. jsdom has no layout, so no rendering test sees it. What is
 * visible is the declaration that prevents it, and this asserts it is there
 * for each element that prints text the console did not write.
 */

const ROOT = `${process.cwd()}/src/`

/** Stylesheet, the selector of the element that prints telemetry text. */
const PRINTS_TELEMETRY: [string, string][] = [
  ['routes/logs.css', '.lrc'],
  ['routes/trace.css', '.trace-detail-message'],
  ['ui/primitives.css', '.page-title'],
  ['ui/primitives.css', '.state-hint'],
  ['rca/rca.css', '.rca-term-detail'],
  ['routes/now.css', '.now-detail'],
  ['routes/changes.css', '.deploy-verdict-op'],
  ['ui/Confirm.css', '.confirm-body'],
]

function declarations(file: string, selector: string): string {
  const css = readFileSync(ROOT + file, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const rule = new RegExp(`(?:^|\\n)${escaped}\\s*\\{([^{}]*)\\}`).exec(css)
  if (!rule) throw new Error(`${file} has no rule for ${selector}`)
  return rule[1]
}

describe('elements that print telemetry text', () => {
  it.each(PRINTS_TELEMETRY)('%s %s breaks a word wider than the screen', (file, selector) => {
    expect(declarations(file, selector)).toMatch(/overflow-wrap:\s*anywhere/)
  })
})
