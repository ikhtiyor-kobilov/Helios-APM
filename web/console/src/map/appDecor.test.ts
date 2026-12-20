import { describe, expect, it } from 'vitest'

import type { TopologyNode } from '../lib/api'
import { appDecor } from './appDecor'

const t = (key: string, vars?: Record<string, unknown>) =>
  key === 'map.dbCount' ? `${String(vars?.count)} databases` : 'Unassigned'

describe('appDecor', () => {
  const nodes = [
    { name: 'checkout', application: 'shop' },
    { name: 'ledger', application: 'billing', boundary: true },
    { name: 'batch', application: '~unassigned', boundary: true },
    { name: 'postgresql', databases: ['orders', 'users'] },
    { name: 'redis', databases: ['a', 'b', 'c'] },
  ] as TopologyNode[]
  const { labels, lit, muted } = appDecor(nodes, t)

  it("names another application's service by its application", () => {
    expect(labels.get('ledger')).toBe('ledger · billing')
    expect(labels.get('batch')).toBe('batch · Unassigned')
  })

  it('names an engine-named database by what it holds', () => {
    expect(labels.get('postgresql')).toBe('postgresql · orders, users')
    // Three names is "more than two": the query reads one past what is shown.
    expect(labels.get('redis')).toBe('redis · 3 databases')
  })

  it("leaves the application's own services as they are", () => {
    expect(labels.has('checkout')).toBe(false)
  })

  it('lights everything that is not the boundary', () => {
    expect(lit).toEqual(['checkout', 'postgresql', 'redis'])
    expect(muted).toEqual(['ledger', 'batch'])
  })

  it('dims a retired service and says so, even one of its own', () => {
    const decor = appDecor(nodes, (key) => (key === 'map.retired' ? 'retired' : 'Unassigned'), new Set(['checkout']))
    expect(decor.labels.get('checkout')).toBe('checkout · retired')
    expect(decor.muted).toContain('checkout')
    expect(decor.lit).not.toContain('checkout')
  })
})
