import { describe, expect, it } from 'vitest'

import { failureSearch, findProblemRow } from './problemLink'
import type { ErrorClass } from '../lib/api'

const row = (over: Partial<ErrorClass>): ErrorClass =>
  ({
    service: 'orders',
    operation: 'GET /product/{id}',
    kind: 'server',
    type: 'redis.exceptions.ResponseError',
    message: 'WRONGTYPE',
    occurrences: 1,
    first_seen: '',
    last_seen: '',
    sample_trace: '',
    ...over,
  }) as ErrorClass

describe('failureSearch', () => {
  const now = Date.parse('2026-11-27T12:00:00Z')
  const hourAgo = '2026-11-27T11:00:00Z'

  it('keeps the page window when the failure is inside it, without the application', () => {
    const got = new URLSearchParams(failureSearch('?range=1h&env=prod&app=shop', '2026-11-27T11:30:00Z', hourAgo, now))
    expect(got.get('range')).toBe('1h')
    expect(got.get('env')).toBe('prod')
    expect(got.has('app')).toBe(false)
  })

  it('starts the window just before an older failure', () => {
    const got = new URLSearchParams(failureSearch('?range=1h', '2026-11-26T09:00:00Z', hourAgo, now))
    expect(got.get('range')).toBe('abs')
    expect(got.get('from')).toBe('2026-11-26T08:55:00.000Z')
    expect(got.get('to')).toBe('2026-11-27T12:00:00.000Z')
  })

  it('never asks for more than the API keeps', () => {
    const got = new URLSearchParams(failureSearch('?range=1h', '2026-11-01T00:00:00Z', hourAgo, now))
    expect(got.get('from')).toBe('2026-11-20T12:00:00.000Z')
  })
})

describe('findProblemRow', () => {
  const server = row({ also_on: ['HGETALL'] })
  const other = row({ service: 'billing' })

  it('finds the row by its whole key', () => {
    expect(findProblemRow([other, server], { service: 'orders', operation: 'GET /product/{id}', type: server.type ?? '', message: 'WRONGTYPE' })).toBe(server)
  })

  // The errors page folds a client span that failed the same way into its
  // server span's row: the span's own operation is then one of the row's
  // also_on, and that row is its card.
  it('finds the row a span was folded into', () => {
    expect(findProblemRow([other, server], { service: 'orders', operation: 'HGETALL', type: server.type ?? '', message: 'WRONGTYPE' })).toBe(server)
  })

  it('finds nothing for another failure', () => {
    expect(findProblemRow([server], { service: 'orders', operation: 'HGETALL', type: 'TimeoutError', message: 'WRONGTYPE' })).toBeUndefined()
    expect(findProblemRow([server], { service: 'billing', operation: 'GET /product/{id}', type: server.type ?? '', message: 'WRONGTYPE' })).toBeUndefined()
  })
})
