import { beforeAll, describe, expect, it } from 'vitest'

import { loadCatalog } from './catalogs'
import { sayPhrase, type Phrase } from './phrase'

/*
 * The engine's sentences, said in each language. What matters is what a
 * native reader notices: the right word form after a number, a span in words
 * rather than "3m", a nested sentence, and English when the key is unknown.
 */

beforeAll(async () => {
  await loadCatalog('uz')
  await loadCatalog('ru')
})

const blast: Phrase = {
  key: 'say.blast.errors',
  args: { services: 3, endpoints: 21, errors: 5, timeouts: 0 },
}

describe('sayPhrase', () => {
  it('picks the Russian word form by the count', () => {
    expect(sayPhrase('ru', blast)).toBe('3 сервиса, 21 эндпоинт, 5 ошибок')
    expect(sayPhrase('en', blast)).toBe('3 services and 21 endpoints, 5 errors')
  })

  it('says a span in the reader’s words and a moment on the reader’s clock', () => {
    const phrase: Phrase = { key: 'say.term.firstAnomaly.late', args: { gap_ns: 200e9 } }
    expect(sayPhrase('uz', phrase)).toContain('3 daqiqa 20 soniya')
    expect(sayPhrase('ru', phrase)).toContain('3 мин 20 с')
    expect(sayPhrase('en', phrase)).toContain('3m 20s')
  })

  it('renders terms, nested sentences and lists of them', () => {
    const phrase: Phrase = {
      key: 'say.statement',
      args: {
        service: 'payments',
        dependency: 'postgres',
        statement: 'SELECT ?',
        verdicts: [
          { key: 'say.statement.slower', args: { from_ns: 5e6, to_ns: 340e6, ratio_x: 68 } },
          { key: 'say.statement.failing', args: { rate_ratio: 0.25 } },
        ],
      },
    }
    expect(sayPhrase('uz', phrase)).toBe(
      'payments → postgres: SELECT ? — p95 5 ms → 340 ms (68×); chaqiruvlarning 25% qismi xato bilan tugayapti',
    )
    const first: Phrase = {
      key: 'say.firstBad.failure',
      args: { subject: 'payments → postgres', event: '@say.event.connection_pool_exhaustion', at: '2026-09-06T10:02:00Z' },
    }
    expect(sayPhrase('uz', first)).toContain('ulanishlar puli tugab qoldi')
  })

  it('falls back to the English beside it when the key is unknown', () => {
    expect(sayPhrase('uz', { key: 'say.from.a.newer.api' }, 'as the API wrote it')).toBe('as the API wrote it')
    expect(sayPhrase('uz', undefined, 'no phrase at all')).toBe('no phrase at all')
  })
})
