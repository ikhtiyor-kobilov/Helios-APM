import { describe, expect, it } from 'vitest'

import type { ErrorClass } from '../lib/api'
import { addressOf, hasFacet, isLive, sideOf, statusClass, sumTrends, transactionLabel, worstStatus } from './facets'

const row = (over: Partial<ErrorClass>): ErrorClass => ({
  service: 's',
  operation: 'GET /',
  occurrences: 1,
  first_seen: '',
  last_seen: '',
  sample_trace: 'a',
  ...over,
})

describe('error facets', () => {
  it('files a row only under what it recorded', () => {
    const both = row({ type: 'TimeoutError', http_statuses: [404, 503] })
    expect(hasFacet(both, 'exception')).toBe(true)
    expect(hasFacet(both, '5xx')).toBe(true)
    expect(hasFacet(both, '4xx')).toBe(true)
    expect(hasFacet(both, 'log')).toBe(false)
    // A logged error's exception type is the line's, not a thrown one.
    const logged = row({ source: 'log', type: 'KeyError' })
    expect(hasFacet(logged, 'log')).toBe(true)
    expect(hasFacet(logged, 'exception')).toBe(false)
  })

  it('names the side of the call and the worst status', () => {
    expect(sideOf(row({ kind: 'client' }))).toBe('client')
    expect(sideOf(row({ kind: 'unspecified' }))).toBe('internal')
    expect(sideOf(row({ source: 'log', kind: 'server' }))).toBe('log')
    expect(worstStatus(row({ http_statuses: [404, 502] }))).toBe(502)
    expect(worstStatus(row({}))).toBe(0)
    expect(statusClass(503)).toContain('is-5xx')
    expect(statusClass(404)).toContain('is-4xx')
  })

  it('reads a method-only transaction with its path', () => {
    expect(transactionLabel({ name: 'GET', path: '/orders' })).toBe('GET /orders')
    expect(transactionLabel({ name: 'POST /checkout/{id}', path: '/checkout/8' })).toBe('POST /checkout/{id}')
    expect(transactionLabel({ name: 'GET' })).toBe('GET')
  })

  it('prefers the recorded URL to the called address', () => {
    expect(addressOf(row({ url: 'http://a/b', target: 'a:80/b' }))).toBe('http://a/b')
    expect(addressOf(row({ target: 'a:80/b' }))).toBe('a:80/b')
    expect(addressOf(row({}))).toBe('')
  })

  it('reads live from the newest slice and adds trends slice by slice', () => {
    expect(isLive(row({ trend: [3, 0, 1] }))).toBe(true)
    expect(isLive(row({ trend: [3, 1, 0] }))).toBe(false)
    expect(isLive(row({}))).toBe(false)
    expect(sumTrends([row({ trend: [1, 2, 3] }), row({ trend: [0, 1, 1] }), row({})])).toEqual([1, 3, 4])
  })
})
