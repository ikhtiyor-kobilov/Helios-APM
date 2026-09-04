import { describe, expect, it } from 'vitest'

import { formatMetricValue } from './Metrics'

/*
 * Only the value formatter is unit-tested here. It is the part with a decision
 * in it: bytes and seconds are unreadable raw, and every other unit is shown as
 * the exporter sent it rather than converted by a guess.
 */

describe('formatMetricValue', () => {
  it('scales bytes to the unit a person reads', () => {
    expect(formatMetricValue(512, 'By')).toBe('512 B')
    expect(formatMetricValue(4 * 1024 * 1024 * 1024, 'By')).toBe('4.0 GiB')
  })

  it('shows sub-second durations in milliseconds', () => {
    expect(formatMetricValue(0.0032, 's')).toBe('3.2 ms')
    expect(formatMetricValue(2.5, 's')).toBe('2.50 s')
  })

  it('leaves a unit it does not understand alone', () => {
    // Inventing a conversion for an unknown unit would be worse than the raw
    // number: the reader can at least check the raw one against the exporter.
    expect(formatMetricValue(0.42, 'ratio')).toBe('0.42')
    expect(formatMetricValue(1500, '{requests}')).toBe('1500')
  })

  it('renders a value that is not a number as an em dash', () => {
    expect(formatMetricValue(Number.NaN, '')).toBe('—')
  })
})
