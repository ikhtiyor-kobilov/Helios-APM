import { describe, expect, it } from 'vitest'

import { isTimelineMetric, stepFor } from './MapTimeline'

/*
 * The bucket width. Getting this wrong is not a cosmetic problem: too fine and
 * a day's chart is 1440 points into 700 pixels and a request twenty times
 * larger than the picture it draws; too coarse and an incident is one bucket.
 */

describe('stepFor', () => {
  it('scales the bucket to the window', () => {
    const hour = { from: '2026-09-16T11:00:00Z', to: '2026-09-16T12:00:00Z' }
    const day = { from: '2026-09-15T12:00:00Z', to: '2026-09-16T12:00:00Z' }

    expect(stepFor(hour)).toBe('1m')
    expect(stepFor(day)).toBe('30m')
  })

  it('never asks for something finer than the rollup stores', () => {
    // service_ops_1m is per minute. Nothing finer exists to ask for, and
    // asking anyway would get a minute back under a wrong label.
    expect(stepFor({ from: '2026-09-16T11:59:00Z', to: '2026-09-16T12:00:00Z' })).toBe('1m')
  })

  it('survives a window that is backwards or unparseable', () => {
    expect(stepFor({ from: '2026-09-16T12:00:00Z', to: '2026-09-16T11:00:00Z' })).toBe('1m')
    expect(stepFor({ from: 'nonsense', to: 'also nonsense' })).toBe('1m')
  })
})

describe('isTimelineMetric', () => {
  it('refuses anything the URL made up', () => {
    expect(isTimelineMetric('errors')).toBe(true)
    expect(isTimelineMetric('cpu')).toBe(false)
    expect(isTimelineMetric(null)).toBe(false)
  })
})
