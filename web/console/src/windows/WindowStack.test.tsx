import { describe, expect, it } from 'vitest'

import { opensInWindow, toParts, windowLocation } from './WindowStack'

describe('windows', () => {
  it('carries what is shared and keeps what is the window own', () => {
    const at = windowLocation('/errors?service=orders', '?app=shop&range=1h&w=/errors&page=3')
    expect(at.pathname).toBe('/errors')
    const search = new URLSearchParams(at.search)
    expect(search.get('service')).toBe('orders')
    expect(search.get('app')).toBe('shop')
    expect(search.get('range')).toBe('1h')
    // The stack and the page underneath's own state are not this window's.
    expect(search.has('w')).toBe(false)
    expect(search.has('page')).toBe(false)
  })

  it('reads every shape a navigator is handed', () => {
    expect(toParts('/traces/ab?x=1', { pathname: '/errors' })).toEqual({ pathname: '/traces/ab', search: '?x=1' })
    expect(toParts({ search: '?q=1' }, { pathname: '/errors' })).toEqual({ pathname: '/errors', search: '?q=1' })
    expect(toParts('?q=1', { pathname: '/errors' })).toEqual({ pathname: '/errors', search: '?q=1' })
  })

  it('opens what is a thing, and goes to what is a place', () => {
    for (const path of ['/errors', '/problem', '/services/orders', '/traces/ab12', '/transactions/view', '/tiers']) {
      expect(opensInWindow(path), path).toBe(true)
    }
    for (const path of ['/applications', '/applications/shop', '/map', '/admin/users', '/setup', '/']) {
      expect(opensInWindow(path), path).toBe(false)
    }
  })
})
