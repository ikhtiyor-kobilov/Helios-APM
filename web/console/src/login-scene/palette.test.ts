import { afterEach, describe, expect, it } from 'vitest'

import { ECLIPSE_TOKENS, eclipsePalette, parseHex } from './palette'

describe('parseHex', () => {
  it('reads the long and the short form into 0..1 channels', () => {
    expect(parseHex('#ff8000')).toEqual([1, 128 / 255, 0])
    expect(parseHex(' #fff ')).toEqual([1, 1, 1])
  })

  it('refuses anything else rather than guessing a colour', () => {
    expect(parseHex('')).toBeNull()
    expect(parseHex('rgba(0, 0, 0, 0.1)')).toBeNull()
    expect(parseHex('#12345')).toBeNull()
    expect(parseHex('#zzzzzz')).toBeNull()
  })
})

describe('eclipsePalette', () => {
  const root = document.documentElement

  afterEach(() => {
    for (const name of Object.values(ECLIPSE_TOKENS)) root.style.removeProperty(name)
  })

  it('takes every colour from the tokens', () => {
    for (const name of Object.values(ECLIPSE_TOKENS)) root.style.setProperty(name, '#000000')
    root.style.setProperty(ECLIPSE_TOKENS.core, '#ffffff')

    const palette = eclipsePalette()
    expect(palette).not.toBeNull()
    expect(palette!.core).toEqual([1, 1, 1])
    expect(palette!.void).toEqual([0, 0, 0])
  })

  it('gives up when a token is missing, so the page falls back instead of inventing one', () => {
    for (const name of Object.values(ECLIPSE_TOKENS)) root.style.setProperty(name, '#000000')
    root.style.removeProperty(ECLIPSE_TOKENS.span)

    expect(eclipsePalette()).toBeNull()
  })
})
