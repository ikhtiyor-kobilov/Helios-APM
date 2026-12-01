import { describe, expect, it } from 'vitest'

import { catalogs } from '../i18n/catalogs'
import { translate } from '../i18n/i18n'
import type { Params } from '../i18n/i18n'
import { causeText, failureHeadline, failureMessage, shownPlace } from './failureText'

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

  // The row's message is its key: `?` for every number. A user read
  // "ECONNREFUSED ?.?.?.?:?" and asked what the question marks were.
  it('shows the real message the row kept, not the key that groups it', () => {
    const row = { type: 'TypeError', message: 'connect ECONNREFUSED ?.?.?.?:?', sample_message: 'connect ECONNREFUSED 10.0.3.9:4000' }
    expect(failureMessage(row)).toEqual({ text: 'connect ECONNREFUSED 10.0.3.9:4000', source: 'exception' })
    expect(failureMessage({ type: 'KeyError', message: "'sku'" })?.text).toBe("'sku'")
  })
})

describe('a cause', () => {
  it('reads as its real message, with the type once', () => {
    expect(causeText({ type: 'ECONNREFUSED', message: 'connect ECONNREFUSED ?.?.?.?:?', sample_message: 'connect ECONNREFUSED 10.0.3.9:4000' })).toBe(
      'connect ECONNREFUSED 10.0.3.9:4000',
    )
    expect(causeText({ type: 'ResponseError', message: 'WRONGTYPE Operation', sample_message: '' })).toBe('ResponseError: WRONGTYPE Operation')
    expect(causeText({ type: 'Timeout' })).toBe('Timeout')
    expect(causeText({ message: 'too many clients' })).toBe('too many clients')
  })
})

describe('where a failure was thrown', () => {
  it("shows a runtime's frame by its file and line, and the application's own frame whole", () => {
    expect(shownPlace('node:net:2083 · TCPConnectWrap.afterConnect [as oncomplete]', true)).toBe('node:net:2083')
    expect(shownPlace('src/pay.ts:42 · charge', false)).toBe('src/pay.ts:42 · charge')
    expect(shownPlace('src/pay.ts:42 · charge')).toBe('src/pay.ts:42 · charge')
  })
})
