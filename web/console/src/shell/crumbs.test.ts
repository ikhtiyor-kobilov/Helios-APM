import { describe, expect, it } from 'vitest'

import { UNASSIGNED_APP } from '../lib/app'
import { crumbs } from './crumbs'

describe('crumbs', () => {
  it('puts a section inside its application, carrying the query', () => {
    expect(crumbs('/tiers', '?app=shop&range=1h')).toEqual([
      { label: 'nav.applications', to: '/applications?range=1h' },
      { label: 'shop', literal: true, to: '/applications/shop?range=1h&app=shop' },
      { label: 'nav.tiers' },
    ])
  })

  it('names the one thing open: a service, a trace, a transaction', () => {
    expect(crumbs('/services/checkout', '?range=1h')).toEqual([
      { label: 'nav.services', to: '/services?range=1h' },
      { label: 'checkout', literal: true },
    ])
    expect(crumbs('/transactions/view', '?app=shop&service=orders&name=GET%20%2Forders%2F%7Bid%7D')).toEqual([
      { label: 'nav.applications', to: '/applications' },
      { label: 'shop', literal: true, to: '/applications/shop?app=shop' },
      { label: 'nav.transactions', to: '/transactions?app=shop' },
      { label: 'GET /orders/{id}', literal: true },
    ])
  })

  it('names the trace comparison, not the word in its path', () => {
    expect(crumbs('/traces/compare', '?range=1h&a=d0ca4c14')).toEqual([
      { label: 'nav.traces', to: '/traces?range=1h' },
      { label: 'compare.title' },
    ])
  })

  it('carries the window, never a filter one page set', () => {
    expect(crumbs('/services/checkout', '?range=6h&env=prod&q=pay&tier=x')[0]).toEqual({ label: 'nav.services', to: '/services?range=6h&env=prod' })
  })

  it('ends at the application on its own overview', () => {
    expect(crumbs('/applications/shop', '?app=shop')).toEqual([
      { label: 'nav.applications', to: '/applications' },
      { label: 'shop', literal: true },
    ])
  })

  it('names the unassigned services by their catalogue word, not the tilde id', () => {
    expect(crumbs('/errors', `?app=${UNASSIGNED_APP}`)[1]).toMatchObject({ label: 'shell.app.unassigned' })
  })

  it('draws nothing where there is no trail to draw', () => {
    expect(crumbs('/setup', '')).toEqual([])
    expect(crumbs('/applications', '')).toEqual([{ label: 'nav.applications' }])
  })
})
