import { describe, expect, it } from 'vitest'

import { catalogs } from '../i18n/catalogs'
import { translate } from '../i18n/i18n'
import type { Params } from '../i18n/i18n'
import { failureHeadline, failureMessage } from './failureText'

const t = (key: string, params?: Params) => translate(catalogs, 'en', key, params)

describe('a failure headline', () => {
  it('names a status-only failure by its status and its side of the call', () => {
    expect(failureHeadline(t, { advice: 'error_response', kind: 'server', http_statuses: [502] })).toBe('Answered HTTP 502')
    expect(failureHeadline(t, { advice: 'error_response', kind: 'client', http_statuses: [502, 503] })).toBe('Got HTTP 502, 503 back from a call')
  })

  it('names every other kind by its advice', () => {
    expect(failureHeadline(t, { advice: 'timeout', http_statuses: [504] })).toBe(t('advice.timeout.title'))
    expect(failureHeadline(t, {})).toBe(t('advice.unknown.title'))
  })
})

describe('a failure message', () => {
  it('takes the exception first, then the span status, then the log line', () => {
    expect(failureMessage({ type: 'KeyError', message: "'sku'", log_message: 'x' })).toEqual({ text: "'sku'", source: 'exception' })
    expect(failureMessage({ message: 'upstream returned 502', log_message: 'x' })).toEqual({ text: 'upstream returned 502', source: 'status' })
    expect(failureMessage({ log_message: 'payment declined' })).toEqual({ text: 'payment declined', source: 'log' })
    expect(failureMessage({})).toBeNull()
  })
})
