import { describe, expect, it } from 'vitest'

import { widerRange } from './WidenRange'

describe('widerRange', () => {
  it('goes to a day from anything shorter, then to the week', () => {
    expect(widerRange('15m', 15 * 60)).toBe('24h')
    expect(widerRange('12h', 12 * 60 * 60)).toBe('24h')
    expect(widerRange('24h', 24 * 60 * 60)).toBe('7d')
    expect(widerRange('2d', 2 * 24 * 60 * 60)).toBe('7d')
  })

  /* The week is all the API keeps, and a fixed window was chosen on purpose. */
  it('offers nothing past the week or from a fixed window', () => {
    expect(widerRange('7d', 7 * 24 * 60 * 60)).toBeNull()
    expect(widerRange('abs', 60 * 60)).toBeNull()
  })
})
