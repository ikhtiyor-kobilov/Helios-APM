import { describe, expect, it } from 'vitest'

import { describePreview, formatMetric, previewLogRule, previewRule, previewSyntheticRule } from './rulePreview'
import type { AlertRule, LogVolumePoint, REDPoint, SyntheticResult } from '../../lib/api'
import { translate } from '../../i18n/i18n'
import { en } from '../../i18n/locales/en'
import { uz } from '../../i18n/locales/uz'

const t = (key: string, params?: Record<string, string | number>) => translate({ en }, 'en', key, params)

function point(p99Ms: number, calls = 100): REDPoint {
  return {
    timestamp: '2026-09-03T00:00:00Z',
    calls,
    errors: 0,
    error_rate: 0,
    calls_per_sec: calls / 60,
    latency: { p50_ns: p99Ms * 1e6 * 0.4, p95_ns: p99Ms * 1e6 * 0.8, p99_ns: p99Ms * 1e6 },
  }
}

function rule(overrides: Partial<AlertRule> = {}): AlertRule {
  return {
    id: 1,
    name: 'checkout p99',
    kind: 'threshold',
    service: 'checkout',
    environment: 'production',
    severity: 'warning',
    enabled: true,
    for_seconds: 300,
    escalate_after_seconds: 900,
    resolve_after_seconds: 0,
    repeat_every_seconds: 0,
    definition: { metric: 'latency_p99', comparator: '>', threshold: 1e9 },
    channel_ids: [],
    escalation_channel_ids: [],
    ...overrides,
  }
}

describe('previewRule', () => {
  it('ignores a spike shorter than the for window, which is the point of that window', () => {
    // One minute over the bound at a one-minute resolution, against a rule that
    // asks for five.
    const points = [point(200), point(200), point(2000), point(200), point(200)]

    expect(previewRule(rule(), points, 60).episodes).toBe(0)
  })

  it('counts one episode per run that held for the whole window', () => {
    const over = [point(2000), point(2000), point(2000), point(2000), point(2000)]
    const under = [point(200), point(200)]
    const points = [...over, ...under, ...over]

    const preview = previewRule(rule(), points, 60)
    expect(preview.episodes).toBe(2)
    expect(preview.worst).toBe(2e9)
  })

  it('marks where each episode began, as a share of the span', () => {
    const over = [point(2000), point(2000), point(2000), point(2000), point(2000)]
    const under = [point(200), point(200)]
    const preview = previewRule(rule(), [...over, ...under, ...over], 60)
    expect(preview.marks).toEqual([0, 7 / 12])
  })

  it('says "the last 7 days" for a week replay', () => {
    const over = [point(2000), point(2000), point(2000), point(2000), point(2000)]
    const preview = { ...previewRule(rule(), over, 60), days: 7 }
    expect(describePreview(t, rule(), preview)).toMatch(/1× in the last 7 days/)
  })

  it('counts an episode that is still breaching at the end of the window', () => {
    const points = [point(200), point(2000), point(2000), point(2000), point(2000), point(2000)]

    expect(previewRule(rule(), points, 60).episodes).toBe(1)
  })

  it('does not treat an empty bucket as a zero, or every `below` rule would fire nightly', () => {
    const quiet = [point(0, 0), point(0, 0), point(0, 0), point(0, 0), point(0, 0)]
    const below = rule({ definition: { metric: 'latency_p99', comparator: '<', threshold: 1e9 } })

    expect(previewRule(below, quiet, 60).episodes).toBe(0)
  })

  it('fires a heartbeat on exactly those empty buckets', () => {
    const points = [point(200), point(0, 0), point(0, 0), point(0, 0), point(200)]
    const heartbeat = rule({ kind: 'heartbeat', for_seconds: 120, definition: { stale_after_seconds: 120 } })

    const preview = previewRule(heartbeat, points, 60)
    expect(preview.episodes).toBe(1)
    // There is no value to report: the breach is the absence of one.
    expect(preview.worst).toBeNull()
  })

  it('flags a baseline preview as approximate, because it is not the seasonal model', () => {
    const flat = Array.from({ length: 20 }, () => point(200))
    const spike = [point(5000), point(5000), point(5000), point(5000), point(5000)]
    const deviation = rule({ kind: 'baseline_deviation', definition: { metric: 'latency_p99', sigma: 1.5 } })

    const preview = previewRule(deviation, [...flat, ...spike], 60)
    expect(preview.approximate).toBe(true)
    expect(preview.episodes).toBe(1)
  })

})

// A log rule has no RED series to be replayed on; it was replayed as a
// baseline rule over latency and printed an answer about something else.
describe('previewLogRule', () => {
  const lines = (...totals: number[]): LogVolumePoint[] =>
    totals.map((total, i) => ({ timestamp: new Date(Date.UTC(2026, 10, 27, 0, i * 5)).toISOString(), total, errors: total, warnings: 0 }))
  const logRule = (comparator: '>' | '<', threshold: number, forSeconds = 300) =>
    rule({ kind: 'log_match', for_seconds: forSeconds, definition: { comparator, threshold, search: 'prisma:error' } })

  it('counts the runs of five-minute buckets over the threshold, as approximate', () => {
    const preview = previewLogRule(logRule('>', 10), lines(0, 12, 40, 3, 0, 11), 300)
    expect(preview).toEqual({ episodes: 2, worst: 40, approximate: true, supported: true, marks: [1 / 6, 5 / 6] })
  })

  it('needs the run to last the rule’s for window', () => {
    expect(previewLogRule(logRule('>', 10, 600), lines(12, 0, 15, 20), 300).episodes).toBe(1)
  })

  it('fires a below rule on silence, as the evaluator does', () => {
    expect(previewLogRule(logRule('<', 1), lines(3, 0, 0, 2), 300)).toEqual({ episodes: 1, worst: 0, approximate: true, supported: true, marks: [0.25] })
  })

  it('is not replayed on the RED series', () => {
    expect(previewRule(logRule('>', 10), [point(900), point(1200)], 60).supported).toBe(false)
    expect(previewRule(rule({ kind: 'health' }), [point(900)], 60).supported).toBe(false)
  })

  it('names the worst count in lines', () => {
    expect(describePreview(t, logRule('>', 10), { episodes: 2, worst: 40, approximate: true, supported: true })).toBe(
      '≈ 2× in the last day, worst 40 lines in 5 min',
    )
  })
})

// The evaluator does not judge a p99 of fewer than 100 calls in its
// five-minute window (alerting.minCallsFor), so neither does the replay.
describe('a percentile of too few calls', () => {
  it('does not fire a p99 rule on a service taking seven calls a minute', () => {
    const quiet = [point(10, 7), point(10, 7), point(2000, 7), point(2000, 7), point(2000, 7), point(2000, 7), point(2000, 7)]
    expect(previewRule(rule({ for_seconds: 60 }), quiet, 60).episodes).toBe(0)
  })

  it('fires once the window holds a hundred', () => {
    const busy = [point(10, 30), point(10, 30), point(2000, 30), point(2000, 30), point(2000, 30), point(2000, 30)]
    expect(previewRule(rule({ for_seconds: 60 }), busy, 60).episodes).toBe(1)
  })
})

// A synthetic rule is judged on the share of its check's runs that passed in
// the evaluator's five-minute window, so that is what it is replayed on.
describe('previewSyntheticRule', () => {
  const from = new Date(Date.UTC(2026, 10, 27, 0, 0))
  // One run a minute from midnight; `pattern` is pass (.) or fail (x).
  const runs = (pattern: string): SyntheticResult[] =>
    [...pattern]
      .map((c, i) => ({ check_id: 4, at: new Date(from.getTime() + (i + 1) * 60_000).toISOString(), ok: c === '.', duration_ms: 80 }))
      .reverse() // the API's order, newest first
  const syntheticRule = (threshold: number, forSeconds = 120) =>
    rule({ kind: 'synthetic', for_seconds: forSeconds, definition: { check_id: 4, threshold } })

  it('fires once the window’s pass share stays under the floor for the for window', () => {
    // From the third failure on, the five-minute window is at most 2/5 passed.
    const preview = previewSyntheticRule(syntheticRule(0.9), runs('.....xxxx.....'), from, false)
    expect(preview).toEqual({ episodes: 1, worst: 0.2, approximate: true, supported: true })
  })

  // One failure stays in the five-minute window for four more runs, so it
  // breaches for four minutes: a two-minute rule fires on it, a five-minute
  // one does not. The evaluator reads the same window.
  it('holds one failure for the window, and needs the for window on top', () => {
    expect(previewSyntheticRule(syntheticRule(0.9, 120), runs('.....x.....'), from, false).episodes).toBe(1)
    expect(previewSyntheticRule(syntheticRule(0.9, 300), runs('.....x.....'), from, false).episodes).toBe(0)
  })

  it('reads no floor as every run must pass, as the evaluator does', () => {
    expect(previewSyntheticRule(syntheticRule(0, 0), runs('....x....'), from, false).episodes).toBe(1)
  })

  it('says the check never ran rather than that the rule would not fire', () => {
    const preview = previewSyntheticRule(syntheticRule(0.9), [], from, false)
    expect(describePreview(t, syntheticRule(0.9), preview)).toBe('the check recorded no run in the last day')
  })

  it('says from when when the API stopped before the day began', () => {
    const preview = previewSyntheticRule(syntheticRule(0.9), runs('.....xxxx.....'), from, true)
    expect(preview.since).toBe(new Date(from.getTime() + 60_000).toISOString())
    expect(describePreview(t, syntheticRule(0.9), preview)).toMatch(/^≈ 1× since .+, worst 20% passed$/)
  })
})

describe('describePreview', () => {
  it('says what a quiet rule would have done', () => {
    expect(describePreview(t, rule(), { episodes: 0, worst: null, approximate: false, supported: true })).toBe(
      'would not have fired',
    )
  })

  it('names the worst value in the metric’s own unit', () => {
    expect(describePreview(t, rule(), { episodes: 1, worst: 2.4e9, approximate: false, supported: true })).toBe(
      '1× in the last day, worst 2.40s',
    )
  })

  it('marks an approximation as one', () => {
    const deviation = rule({ kind: 'baseline_deviation', definition: { metric: 'error_rate', sigma: 3 } })
    expect(describePreview(t, deviation, { episodes: 3, worst: 0.042, approximate: true, supported: true })).toBe(
      '≈ 3× in the last day, worst 4.20%',
    )
  })

  // The sentence was English on every locale, and its numbers had a point.
  it('says the replay in the reader’s language, with its decimal mark', () => {
    document.documentElement.lang = 'uz'
    try {
      const tz = (key: string, params?: Record<string, string | number>) => translate({ en, uz }, 'uz', key, params)
      expect(describePreview(tz, rule(), { episodes: 2, worst: 2.4e9, approximate: false, supported: true })).toBe(
        'oxirgi kunda 2 marta, eng yomoni 2,40s',
      )
    } finally {
      document.documentElement.lang = ''
    }
  })
})

describe('formatMetric', () => {
  it('renders each metric in the unit it is stored in', () => {
    expect(formatMetric('latency_p99', 850_000_000)).toBe('850ms')
    expect(formatMetric('latency_p50', 2_400_000_000)).toBe('2.40s')
    expect(formatMetric('error_rate', 0.031)).toBe('3.10%')
    expect(formatMetric('rate', 12.34)).toBe('12.3/s')
  })
})
