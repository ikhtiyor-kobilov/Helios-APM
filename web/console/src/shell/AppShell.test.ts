import { readFileSync } from 'node:fs'
import { describe, expect, it } from 'vitest'

import { usesWindow } from './AppShell'

describe('the window controls', () => {
  it('stand over pages that read a window, and not over the console\'s own', () => {
    expect(usesWindow('/applications')).toBe(true)
    expect(usesWindow('/services/checkout')).toBe(true)
    expect(usesWindow('/incidents')).toBe(true)
    expect(usesWindow('/admin/registry')).toBe(false)
    expect(usesWindow('/setup')).toBe(false)
    expect(usesWindow('/account')).toBe(false)
    // A prefix of a word is not the page.
    expect(usesWindow('/administrators')).toBe(true)
  })
})

/*
 * Only the content column scrolls. `.shell` is as tall as the viewport through
 * a chain of `height: 100%` from html down, and one wrapper in that chain
 * without a height lets the grid grow to its content instead: then the whole
 * document scrolls, and the rail, the header and the window controls scroll
 * away with the page.
 */
describe('the shell', () => {
  const css = readFileSync(`${process.cwd()}/src/shell/shell.css`, 'utf8').replace(/\/\*[\s\S]*?\*\//g, '')

  function declarations(selector: string): string {
    const match = css.match(new RegExp(`(?:^|\\})\\s*${selector.replace('.', '\\.')}\\s*\\{([^}]*)\\}`))
    return match?.[1] ?? ''
  }

  it('holds the viewport through every wrapper, so the page scrolls inside it', () => {
    expect(declarations('.shell-under-windows')).toMatch(/height:\s*100%/)
    expect(declarations('.shell')).toMatch(/height:\s*100%/)
    expect(declarations('.shell-main')).toMatch(/overflow(-y)?:\s*auto/)
  })
})
