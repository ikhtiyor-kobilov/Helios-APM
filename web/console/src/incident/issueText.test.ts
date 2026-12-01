import { describe, expect, it } from 'vitest'

import { catalogs } from '../i18n/catalogs'
import { translate } from '../i18n/i18n'
import type { Params } from '../i18n/i18n'
import type { Issue } from '../lib/api'
import { issueRecorded, issueWithoutMessage } from './issueText'

const issue = (over: Partial<Issue>): Issue => ({
  fingerprint: 'f', service: 'runbook-web', occurrence_count: 3, first_seen: '', last_seen: '', ...over,
})

describe('an issue with no exception and no message', () => {
  const t = (key: string, params?: Params) => translate(catalogs, 'en', key, params)

  it('shows the line its request logged, marked as a log line', () => {
    expect(issueWithoutMessage(t, issue({ http_status: 500, endpoint: '/api/health', log_message: 'upstream answered 502' }))).toBe(
      'Log: upstream answered 502 · /api/health',
    )
  })

  it('names the status class it recorded and where the request went', () => {
    expect(issueWithoutMessage(t, issue({ http_status: 500, endpoint: '/api/health' }))).toBe('HTTP 5xx · /api/health')
  })

  it('names the dependency a client call went to before the endpoint', () => {
    expect(issueWithoutMessage(t, issue({ http_status: 500, dependency: 'payments', endpoint: 'GET' }))).toBe('HTTP 5xx · payments')
  })

  it('says only that it was marked failed when nothing else was recorded', () => {
    expect(issueWithoutMessage(t, issue({}))).toBe('Marked failed, no reason recorded')
  })
})

describe('what an issue recorded', () => {
  const t = (key: string, params?: Params) => translate(catalogs, 'en', key, params)

  it('reads the real message, never the shape that groups it', () => {
    expect(issueRecorded(t, issue({ exception: 'Error', message: 'connect ECONNREFUSED ?.?.?.?:?', sample_message: 'connect ECONNREFUSED 10.0.3.9:4000' })))
      .toBe('Error: connect ECONNREFUSED 10.0.3.9:4000')
    expect(issueRecorded(t, issue({ message: 'disk full' }))).toBe('disk full')
    expect(issueRecorded(t, issue({ exception: 'KeyError' }))).toBe('KeyError')
  })

  it('says what the spans recorded when they have no message', () => {
    expect(issueRecorded(t, issue({ http_status: 503, endpoint: '/api/health' }))).toBe('HTTP 5xx · /api/health')
  })
})
