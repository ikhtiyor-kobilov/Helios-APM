import { describe, expect, it } from 'vitest'

import { tvOrder, tvPage } from './tvLayout'

const services = [
  { name: 'b', health: 'ok' as const, calls: 10 },
  { name: 'a', health: 'ok' as const, calls: 50 },
  { name: 'c', health: 'error' as const, calls: 1 },
  { name: 'd', health: 'idle' as const, calls: 0 },
]

describe('tvOrder', () => {
  it('puts the worst first, then the busiest', () => {
    expect(tvOrder(services, []).map((s) => s.name)).toEqual(['c', 'a', 'b', 'd'])
  })

  it('shows only the starred, keeping a silent one as idle', () => {
    expect(tvOrder(services, ['b', 'ghost']).map((s) => `${s.name}:${s.health}`)).toEqual(['b:ok', 'ghost:idle'])
  })
})

describe('tvPage', () => {
  it('pages and wraps around', () => {
    const items = [1, 2, 3, 4, 5]
    expect(tvPage(items, 2, 0)).toEqual({ items: [1, 2], page: 0, pages: 3 })
    expect(tvPage(items, 2, 2)).toEqual({ items: [5], page: 2, pages: 3 })
    expect(tvPage(items, 2, 3)).toEqual({ items: [1, 2], page: 0, pages: 3 })
    expect(tvPage([], 2, 5)).toEqual({ items: [], page: 0, pages: 1 })
  })
})
