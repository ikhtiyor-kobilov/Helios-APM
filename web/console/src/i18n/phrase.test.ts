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

  it('says an error budget’s burn windows in words', () => {
    const phrase: Phrase = {
      key: 'alert.burn',
      args: {
        objective: 'checkout availability',
        long_x: 20,
        lookback_ns: 3600e9,
        short_x: 30,
        lookback_short_ns: 300e9,
        days: 30,
        left_ratio: 0.42,
      },
    }
    expect(sayPhrase('uz', phrase)).toBe(
      'checkout availability xato byudjetini oxirgi 1 soat davomida 20× tezlikda sarflamoqda (oxirgi 5 daqiqa davomida 30×); 30 kunlik byudjetning 42% qismi qoldi',
    )
    expect(sayPhrase('ru', phrase)).toContain('за последние 1 ч')
    expect(sayPhrase('en', phrase)).toContain('20× over 1h (30× over 5m); 42% of the 30-day budget is left')
  })

  it('says an anomaly with its unit as a word', () => {
    const phrase: Phrase = {
      key: 'say.anomaly',
      args: { subject: 'checkout', metric: 'p95', current: '900', ratio_x: 3, deviation: 4.2, unit: '@say.unit.sigma', baseline: '300' },
    }
    expect(sayPhrase('uz', phrase)).toBe('checkout p95: 900 — odatdagi 300 ning 3×, 4,2 σ og‘ish')
    expect(sayPhrase('en', phrase)).toBe('checkout p95 is 900 (3× its baseline), 4.2 σ from a baseline of 300')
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
    expect(sayPhrase('uz', first)).toContain('ulanishlar pool’i tugab qoldi')
  })

  it('falls back to the English beside it when the key is unknown', () => {
    expect(sayPhrase('uz', { key: 'say.from.a.newer.api' }, 'as the API wrote it')).toBe('as the API wrote it')
    expect(sayPhrase('uz', undefined, 'no phrase at all')).toBe('no phrase at all')
  })
})

/* The root-cause answer as Go sends it: sentences inside sentences, a value
   whose unit is in its argument's name, and clauses joined in order. */
describe('the root-cause answer', () => {
  const value = (name: string, v: number): Phrase => ({ key: 'say.rca.value', args: { [name]: v } })
  const summary: Phrase = {
    key: 'say.rca.summary',
    args: {
      parts: [
        {
          key: 'say.rca.rose',
          args: { subject: 'payment', metric: '@say.rca.metric.latency_p99', before: value('value_ns', 40e6), after: value('value_ns', 290e6) },
        },
        { key: 'say.rca.correlation', args: { correlation: 0.93, buckets: 60 } },
        { key: 'say.rca.contribution', args: { share_ratio: 0.8, service: 'checkout' } },
      ],
    },
  }

  it('says every clause, with its numbers, in Uzbek', () => {
    const said = sayPhrase('uz', summary)
    expect(said).toContain('payment: p99 kechikish')
    expect(said).toContain('oshdi')
    expect(said).toContain('290 ms')
    // Numbers in the reader's own convention: a decimal comma in Uzbek.
    expect(said).toContain('korrelyatsiya 0,9')
    expect(said).toContain('80%')
    expect(said.endsWith('.')).toBe(true)
  })

  it('picks the Russian form for the number of buckets', () => {
    expect(sayPhrase('ru', { key: 'say.rca.correlation', args: { correlation: 0.9, buckets: 60 } })).toBe('корреляция 0,9 по 60 интервалам')
  })
})
