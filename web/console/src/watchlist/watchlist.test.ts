import { afterEach, describe, expect, it } from 'vitest'

import { MAX_WATCHLIST, readLocal, toggled, writeLocal } from './watchlist'

afterEach(() => window.localStorage.clear())

describe('toggled', () => {
  it('adds a new star last and takes an existing one away', () => {
    expect(toggled(['a', 'b'], 'c')).toEqual(['a', 'b', 'c'])
    expect(toggled(['a', 'b', 'c'], 'b')).toEqual(['a', 'c'])
  })

  it('stops at the cap the server holds it to', () => {
    const full = Array.from({ length: MAX_WATCHLIST }, (_, i) => `s${i}`)
    expect(toggled(full, 'one-more')).toEqual(full)
    expect(toggled(full, 's0')).toHaveLength(MAX_WATCHLIST - 1)
  })
})

describe('the browser copy', () => {
  it('round-trips', () => {
    writeLocal(['orders', 'payments'])
    expect(readLocal()).toEqual(['orders', 'payments'])
  })

  it('reads a broken value as an empty list', () => {
    window.localStorage.setItem('helios.watchlist', '{oops')
    expect(readLocal()).toEqual([])
    window.localStorage.setItem('helios.watchlist', '{"a":1}')
    expect(readLocal()).toEqual([])
    window.localStorage.setItem('helios.watchlist', '["ok", 3, ""]')
    expect(readLocal()).toEqual(['ok'])
  })
})
