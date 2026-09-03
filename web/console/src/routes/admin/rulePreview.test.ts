import { describe, expect, it } from 'vitest'

import { describePreview, formatMetric, previewRule } from './rulePreview'
import type { AlertRule, REDPoint } from '../../lib/api'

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

  it('refuses slo_burn rather than inventing an answer for phase 13', () => {
    expect(previewRule(rule({ kind: 'slo_burn' }), [point(2000)], 60).supported).toBe(false)
  })
})

describe('describePreview', () => {
  it('says what a quiet rule would have done', () => {
    expect(describePreview(rule(), { episodes: 0, worst: null, approximate: false, supported: true })).toBe(
      'would not have fired',
    )
  })

  it('names the worst value in the metric’s own unit', () => {
    expect(describePreview(rule(), { episodes: 1, worst: 2.4e9, approximate: false, supported: true })).toBe(
      'once, worst 2.40s',
    )
  })

  it('marks an approximation as one', () => {
    const deviation = rule({ kind: 'baseline_deviation', definition: { metric: 'error_rate', sigma: 3 } })
    expect(describePreview(deviation, { episodes: 3, worst: 0.042, approximate: true, supported: true })).toBe(
      '≈ 3 times, worst 4.20%',
    )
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
