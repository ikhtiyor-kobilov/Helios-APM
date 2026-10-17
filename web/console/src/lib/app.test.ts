import { describe, expect, it } from 'vitest'

import { UNASSIGNED_APP, appTarget, isStaleApp, serviceMapTarget, withoutApp } from './app'

describe('appTarget', () => {
  it('opens an application on its overview and keeps the rest of the question', () => {
    expect(appTarget('shop', '?range=1h&env=prod')).toEqual({
      pathname: '/applications/shop',
      search: '?range=1h&env=prod&app=shop',
    })
  })

  it('leaves the application for the list of them', () => {
    expect(appTarget('', '?range=1h&app=shop')).toEqual({ pathname: '/applications', search: '?range=1h' })
  })

  it('sends the unassigned services to the services list, which has a page for them', () => {
    // There is no /applications/~unassigned: the unassigned group is not an
    // application, only a selection.
    expect(appTarget(UNASSIGNED_APP, '')).toEqual({ pathname: '/services', search: '?app=%7Eunassigned' })
  })

  it('encodes a name that is not a plain word', () => {
    expect(appTarget('a b', '').pathname).toBe('/applications/a%20b')
  })
})

describe('withoutApp', () => {
  it('drops only the application', () => {
    expect(withoutApp('?app=x&env=prod')).toBe('?env=prod')
  })

  it('answers an empty search when nothing else is left', () => {
    expect(withoutApp('?app=x')).toBe('')
  })
})

describe('serviceMapTarget', () => {
  it("opens a service on its own application's map, whatever was selected", () => {
    expect(serviceMapTarget('checkout', 'shop', '?app=other&range=1h')).toEqual({
      pathname: '/map',
      search: '?app=shop&range=1h&service=checkout',
    })
  })

  it('drops a selection it cannot vouch for while the owner is unknown', () => {
    expect(serviceMapTarget('checkout', null, '?app=other&range=1h')).toEqual({
      pathname: '/map',
      search: '?range=1h&service=checkout',
    })
  })
})

describe('isStaleApp', () => {
  const known = { applications: [{ name: 'shop' }], unassigned: ['batch'] }

  it('keeps an application that exists', () => {
    expect(isStaleApp('shop', known)).toBe(false)
  })

  it('drops one nobody reports any more — a retired app, another environment, an old link', () => {
    expect(isStaleApp('gone', known)).toBe(true)
  })

  it('keeps the unassigned services while there are any', () => {
    expect(isStaleApp(UNASSIGNED_APP, known)).toBe(false)
    expect(isStaleApp(UNASSIGNED_APP, { applications: [], unassigned: [] })).toBe(true)
  })

  it('has nothing to drop without a selection', () => {
    expect(isStaleApp('', known)).toBe(false)
  })
})
