import { describe, expect, it } from 'vitest'

import { translate } from '../i18n/i18n'
import { en } from '../i18n/locales/en'
import { sampleLabel } from './sampleLabel'

const t = (key: string, params?: Record<string, string | number>) => translate({ en }, 'en', key, params)
const now = new Date('2026-11-26T14:35:00Z')

describe('sampleLabel', () => {
  // prod, edgeproof-robot demo.pass: the header said p50 319 ms over 24 hours,
  // the flow 842 ms per transaction over the newest 200 traces, ten minutes of
  // a slow hour. Saying when the sample started is what reconciles the two.
  it('says the sample is the newest traces and when they started', () => {
    expect(
      sampleLabel(t, { sampled: 200, sample_from: '2026-11-26T14:25:00Z', sample_to: '2026-11-26T14:34:00Z' }, now),
    ).toBe('The 200 newest traces, started 10m ago … 1m ago')
  })

  it('keeps the bare count when the server does not say when', () => {
    expect(sampleLabel(t, { sampled: 20 }, now)).toBe('Over a sample of 20 traces')
  })
})
