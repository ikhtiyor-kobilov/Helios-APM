import { describe, expect, it } from 'vitest'

import { catalogs } from '../i18n/catalogs'
import { translate } from '../i18n/i18n'
import type { Params } from '../i18n/i18n'
import type { Issue } from '../lib/api'
import { issueWithoutException } from './issueText'

const issue = (over: Partial<Issue>): Issue => ({
  fingerprint: 'f', service: 'runbook-web', occurrence_count: 3, first_seen: '', last_seen: '', ...over,
})

describe('an issue with no exception and no message', () => {
  const t = (key: string, params?: Params) => translate(catalogs, 'en', key, params)

  it('names the status class it recorded and where the request went', () => {
    expect(issueWithoutException(t, issue({ http_status: 500, endpoint: '/api/health' }))).toBe('No exception, HTTP 5xx · /api/health')
  })

  it('names the dependency a client call went to before the endpoint', () => {
    expect(issueWithoutException(t, issue({ http_status: 500, dependency: 'payments', endpoint: 'GET' }))).toBe('No exception, HTTP 5xx · payments')
  })

  it('says nothing was recorded when nothing was', () => {
    expect(issueWithoutException(t, issue({}))).toBe('No exception and no message')
  })
})
