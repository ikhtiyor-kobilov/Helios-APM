import { describe, expect, it } from 'vitest'

import { groupPalette, moveHighlight, rankPalette } from './palette'
import type { PaletteItem } from './palette'

const items: PaletteItem[] = [
  { id: 'p1', group: 'pages', label: 'Logs', keywords: ['/logs'] },
  { id: 'p2', group: 'pages', label: 'Service map', keywords: ['/map', 'topology'] },
  { id: 's1', group: 'services', label: 'checkout' },
  { id: 's2', group: 'services', label: 'log-shipper' },
  { id: 'a1', group: 'actions', label: 'Declare an incident' },
]

describe('rankPalette', () => {
  it('puts the closest match first when two are equally strong', () => {
    // Both start with "log"; the query covers more of "Logs", so it is the
    // closer answer.
    const ranked = rankPalette(items, 'log')
    // "topology" contains the query too, and lands last: a keyword substring
    // is the weakest match there is.
    expect(ranked.map((item) => item.label)).toEqual(['Logs', 'log-shipper', 'Service map'])
  })

  it('puts a prefix match above a substring one', () => {
    const ranked = rankPalette(
      [
        { id: 'a', group: 'services', label: 'payments-log' },
        { id: 'b', group: 'services', label: 'logistics' },
      ],
      'log',
    )
    expect(ranked[0]!.label).toBe('logistics')
  })

  it('finds an item by a keyword it does not display', () => {
    expect(rankPalette(items, 'topology').map((item) => item.label)).toEqual(['Service map'])
  })

  it('ranks a label match above a keyword match of the same strength', () => {
    const ranked = rankPalette(
      [
        { id: 'a', group: 'services', label: 'maps-api' },
        { id: 'b', group: 'pages', label: 'Service map', keywords: ['/map'] },
      ],
      'map',
    )
    expect(ranked[0]!.label).toBe('maps-api')
  })

  it('keeps the caller’s order for an empty query', () => {
    expect(rankPalette(items, '   ').map((item) => item.id)).toEqual(['p1', 'p2', 's1', 's2', 'a1'])
  })

  it('returns nothing rather than everything when nothing matches', () => {
    expect(rankPalette(items, 'zzz')).toEqual([])
  })
})

describe('groupPalette', () => {
  it('keeps the three groups in a fixed order and drops the empty ones', () => {
    const grouped = groupPalette(rankPalette(items, 'log'))
    expect(grouped.map((section) => section.group)).toEqual(['pages', 'services'])
  })
})

describe('moveHighlight', () => {
  it('wraps at both ends', () => {
    expect(moveHighlight(0, -1, 3)).toBe(2)
    expect(moveHighlight(2, 1, 3)).toBe(0)
    expect(moveHighlight(0, 1, 0)).toBe(0)
  })
})
