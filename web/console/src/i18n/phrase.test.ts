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

  it('says an anomaly with its unit as a word', () => {
    const phrase: Phrase = {
      key: 'say.anomaly',
      args: { subject: 'checkout', metric: 'p95', current: '900', ratio_x: 3, deviation: 4.2, unit: '@say.unit.sigma', baseline: '300' },
    }
    expect(sayPhrase('uz', phrase)).toBe('checkout p95: 900, odatdagi qiymat 300 (3×), ogʻish 4,2 σ')
    expect(sayPhrase('en', phrase)).toBe('checkout p95 is 900 (3× its baseline), 4.2 σ from a baseline of 300')
  })

  it('says a HELIOS metric by name with its unit, not as nanoseconds', () => {
    const phrase: Phrase = {
      key: 'say.anomaly',
      args: {
        subject: 'gateway',
        metric: '@say.rca.metric.latency_p99',
        current_ns: 42709400,
        ratio_x: 4.6,
        deviation: 12.7,
        unit: '@say.unit.sigma',
        baseline_ns: 9300000,
      },
    }
    const uz = sayPhrase('uz', phrase)
    expect(uz).toContain('p99 javob vaqti')
    expect(uz).toMatch(/42[.,]7 ms/)
    expect(uz).toContain('4,6×')
    expect(uz).toContain('12,7 σ')
    expect(uz).not.toContain('42709400')
    expect(sayPhrase('en', phrase)).toBe('gateway p99 latency is 42.7 ms (4.6× its baseline), 12.7 σ from a baseline of 9.3 ms')
  })

  it('says a ratio anomaly’s multiple once, with no “deviation 1 times”', () => {
    const phrase: Phrase = {
      key: 'say.anomaly.ratio',
      args: { subject: 'gateway', metric: '@say.rca.metric.rate', current_rate: 46, ratio_x: 4.6, baseline_rate: 10 },
    }
    expect(sayPhrase('uz', phrase)).toBe('gateway soʻrovlar oqimi: 46.0/s, odatdagi qiymat 10.0/s (4,6×)')
    expect(sayPhrase('uz', phrase)).not.toContain('baravar')
  })

  it('says a measured rise with its span in words, and no arrival time', () => {
    const phrase: Phrase = {
      key: 'say.prediction',
      args: { subject: 'order', metric: 'pool_utilisation', first: '71', current: '94', rise: '345', ceiling: '100', span_ns: 240e9, r2: 0.99 },
    }
    expect(sayPhrase('uz', phrase)).toBe(
      'order pool_utilisation: oxirgi 4 daqiqa ichida 71dan 94gacha oʻsdi, soatiga 345, toʻgʻri chiziq boʻylab (moslik R²=0,99); chegarasi 100',
    )
  })

  it('writes the decimal mark of the locale, whatever Intl knows', () => {
    const phrase: Phrase = { key: 'say.anomaly.noBaseline', args: { subject: 's', metric: 'm', current: '1', deviation: 2.25, unit: '@say.unit.sigma' } }
    expect(sayPhrase('ru', phrase)).toContain('2,3')
    expect(sayPhrase('en', phrase)).toContain('2.3')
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
    expect(sayPhrase('uz', first)).toContain('ulanishlar poolʼi tugab qoldi')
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
    expect(said).toContain('payment: p99 javob vaqti')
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
