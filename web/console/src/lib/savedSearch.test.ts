import { describe, expect, it } from 'vitest'

import { savedHref, savedQuery, withSaved } from './savedSearch'

describe('saved searches', () => {
  it('keeps the filters and a relative window, never an absolute one', () => {
    expect(savedQuery('?service=checkout&level=error&range=1h')).toBe('service=checkout&level=error&range=1h')
    expect(savedQuery('?q=timeout&range=abs&from=2026-12-20T10%3A00&to=2026-12-20T11%3A00')).toBe('q=timeout')
    expect(savedQuery('')).toBe('')
  })

  it('replaces a search of the same name on the same page', () => {
    const a = { name: 'errors', path: '/logs' as const, query: 'level=error' }
    const b = { name: 'errors', path: '/traces' as const, query: 'status=error' }
    const list = withSaved(withSaved([a], b), { ...a, query: 'level=error&service=orders' })
    expect(list).toEqual([b, { ...a, query: 'level=error&service=orders' }])
  })

  it('builds the link back', () => {
    expect(savedHref({ name: 'x', path: '/logs', query: 'q=1' })).toBe('/logs?q=1')
    expect(savedHref({ name: 'x', path: '/traces', query: '' })).toBe('/traces')
  })
})
