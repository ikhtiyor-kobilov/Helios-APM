import { describe, expect, it } from 'vitest'

import { CHORD_MS, chordTarget, isTyping, nextRowIndex } from './shortcuts'

describe('chordTarget', () => {
  it('maps g-then-letter to its page while the chord is fresh', () => {
    expect(chordTarget(1000, 't', 1500)?.path).toBe('/traces')
    expect(chordTarget(1000, 'T', 1500)?.path).toBe('/traces')
  })

  it('refuses without g, after the timeout, or for an unknown letter', () => {
    expect(chordTarget(null, 't', 1500)).toBeNull()
    expect(chordTarget(1000, 't', 1000 + CHORD_MS + 1)).toBeNull()
    expect(chordTarget(1000, 'z', 1500)).toBeNull()
  })
})

describe('isTyping', () => {
  it('knows a field, a dropdown and a dialog from the page', () => {
    document.body.innerHTML =
      '<input id="i"><div role="combobox"><span id="c"></span></div><div role="dialog"><button id="d"></button></div><button id="b"></button>'
    expect(isTyping(document.getElementById('i'))).toBe(true)
    expect(isTyping(document.getElementById('c'))).toBe(true)
    expect(isTyping(document.getElementById('d'))).toBe(true)
    expect(isTyping(document.getElementById('b'))).toBe(false)
    expect(isTyping(null)).toBe(false)
  })
})

describe('nextRowIndex', () => {
  it('starts at an end and stops at the other', () => {
    expect(nextRowIndex(3, -1, 1)).toBe(0)
    expect(nextRowIndex(3, -1, -1)).toBe(2)
    expect(nextRowIndex(3, 2, 1)).toBe(2)
    expect(nextRowIndex(3, 0, -1)).toBe(0)
    expect(nextRowIndex(3, 1, 1)).toBe(2)
    expect(nextRowIndex(0, -1, 1)).toBe(-1)
  })
})
