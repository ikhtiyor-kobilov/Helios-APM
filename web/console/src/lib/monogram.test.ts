import { describe, expect, it } from 'vitest'
import { monogram } from './monogram'

describe('monogram', () => {
  it('takes the first two words of a name', () => {
    expect(monogram('Nodira Karimova')).toBe('NK')
    expect(monogram('release-bot')).toBe('RB')
  })

  it('leaves the domain out of an address', () => {
    expect(monogram('admin@sirius.local')).toBe('AD')
    expect(monogram('nodira.karimova@example.com')).toBe('NK')
  })

  it('has something to draw for an account called nothing', () => {
    expect(monogram('')).toBe('?')
  })
})
