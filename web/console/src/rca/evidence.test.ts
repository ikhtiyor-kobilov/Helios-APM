import { describe, expect, it } from 'vitest'

import { catalogs } from '../i18n/catalogs'
import { translate } from '../i18n/i18n'

import type { RCACause, RCAWeights } from '../lib/api'
import {
  causeSubject,
  confidenceOf,
  evidenceTerms,
  formatContribution,
  formatGap,
  formatLead,
  formatMetricValue,
} from './evidence'

const weights: RCAWeights = {
  correlation: 0.3,
  contribution: 0.35,
  lead_time: 0.2,
  change_proximity: 0.15,
}

function cause(overrides: Partial<RCACause> = {}): RCACause {
  return {
    kind: 'service',
    service: 'payment',
    hops: 1,
    score: 0.98,
    metric: 'latency_p99',
    summary: '',
    evidence: {
      correlation: 0.94,
      contribution: 0.87,
      lead_seconds: 60,
      change_proximity_seconds: 23,
      sample_count: 120,
      change_point: {
        index: 59,
        timestamp: '2026-09-02T14:21:00Z',
        direction: 1,
        before: 40_000_000,
        after: 290_000_000,
        magnitude: 62,
      },
      before: 40_000_000,
      after: 290_000_000,
      delta: 250_000_000,
      components: {
        correlation: 0.282,
        contribution: 0.3045,
        lead_time: 0.2,
        change_proximity: 0.1425,
      },
    },
    change: {
      id: 1,
      kind: 'deploy',
      service: 'payment',
      environment: 'production',
      version: 'v2.4.1',
      occurred_at: '2026-09-02T14:20:37Z',
    },
    ...overrides,
  }
}

/* These compose sentences out of parts and so take a translate function.
 * Bound to the English catalogue here, which is what the assertions read. */
const t = (key: string, params: Record<string, string | number> = {}) =>
  translate(catalogs, 'en', key, params)

describe('metric values', () => {
  it('renders each metric in its own unit', () => {
    // Latency is nanoseconds, an error rate is a fraction and a rate is per
    // second. One of them rendered as another is how a panel lies quietly.
    expect(formatMetricValue('latency_p99', 290_000_000)).toBe('290 ms')
    expect(formatMetricValue('error_rate', 0.042)).toBe('4.2%')
    expect(formatMetricValue('rate', 12.5)).toBe('12.5/s')
  })
})

describe('naming a candidate', () => {
  it('names a call by both of its ends', () => {
    // postgres emits no spans; the edge is the only thing that can name it.
    expect(causeSubject({ kind: 'call', client: 'payment', server: 'postgres' })).toBe('payment → postgres')
  })

  it('names a service, with its operation when there is one', () => {
    expect(causeSubject({ kind: 'service', service: 'payment' })).toBe('payment')
    expect(causeSubject({ kind: 'service', service: 'payment', operation: 'POST /charge' })).toBe(
      'payment POST /charge',
    )
  })
})

describe('confidence', () => {
  it('buckets a score into words an operator can act on', () => {
    expect(confidenceOf(0.86)).toBe('strong')
    expect(confidenceOf(0.55)).toBe('likely')
    expect(confidenceOf(0.12)).toBe('weak')
  })
})

describe('lead time', () => {
  it('says which side of the symptom the candidate moved on', () => {
    expect(formatLead(t, 45)).toBe('45s earlier')
    expect(formatLead(t, 60)).toBe('1m earlier')
    expect(formatLead(t, -240)).toBe('4m later')
    expect(formatLead(t, 0)).toBe('in the same bucket')
  })
})

describe('gaps', () => {
  it('renders seconds the way they are said out loud', () => {
    expect(formatGap(23)).toBe('23s')
    expect(formatGap(90)).toBe('1m 30s')
    expect(formatGap(120)).toBe('2m')
    expect(formatGap(3600)).toBe('1h')
    expect(formatGap(5400)).toBe('1h 30m')
  })
})

describe('contribution', () => {
  it('reports a share above the whole rather than hiding it', () => {
    // A downstream call can be slower than the request that only waited on
    // part of it. Clamping that to 100% would make the number a lie.
    expect(formatContribution(t, 1.4)).toBe('140% of the change')
    expect(formatContribution(t, 0.87)).toBe('87% of the change')
    expect(formatContribution(t, 0)).toBe('none of the change')
  })
})

describe('the evidence breakdown', () => {
  it('adds up to the score', () => {
    const subject = cause()
    const total = evidenceTerms(t, subject, weights).reduce((sum, term) => sum + term.points, 0)
    expect(total).toBeCloseTo(0.929, 6)
    expect(total).toBeCloseTo(
      subject.evidence.components.correlation +
        subject.evidence.components.contribution +
        subject.evidence.components.lead_time +
        subject.evidence.components.change_proximity,
      9,
    )
  })

  it('carries the number behind every term', () => {
    const terms = evidenceTerms(t, cause(), weights)
    expect(terms.map((term) => term.detail)).toEqual([
      'r = 0.94 over 120 buckets',
      '87% of the change',
      '1m earlier',
      'deploy payment@v2.4.1 23s away',
    ])
  })

  it('reports a share of each term budget for its bar', () => {
    const terms = evidenceTerms(t, cause(), weights)
    expect(terms[0]!.share).toBeCloseTo(0.94, 6)
    expect(terms[2]!.share).toBe(1)
  })

  it('says plainly when a term had nothing to work with', () => {
    // Without a change log the term scores zero. "Nothing was deployed" and
    // "nobody told us what was deployed" are different claims.
    const terms = evidenceTerms(t, 
      cause({
        change: undefined,
        evidence: {
          ...cause().evidence,
          change_proximity_seconds: undefined,
          change_point: undefined,
          components: { ...cause().evidence.components, change_proximity: 0, lead_time: 0 },
        },
      }),
      weights,
    )
    expect(terms[3]!.detail).toBe('no change logged nearby')
    expect(terms[3]!.points).toBe(0)
    expect(terms[2]!.detail).toBe('no regime shift of its own')
  })
})
