import { describe, expect, it, vi, afterEach } from 'vitest'

import { loadPanel, redMeasure, stepFor } from './panels'
import type { DashboardPanel } from '../lib/api'
import { formatCount, formatRate } from '../lib/format'

/*
 * The panel data layer, through the property that keeps "no query language"
 * true at runtime: a panel asks one of the endpoints the console already calls,
 * with parameters the API named, and nothing it was not given.
 */

function jsonResponse(body: unknown): Response {
  return { ok: true, status: 200, statusText: '200', json: async () => body } as Response
}

let urls: string[]

function stub(body: unknown) {
  urls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      urls.push(String(input))
      return jsonResponse(body)
    }),
  )
}

function panel(overrides: Partial<DashboardPanel>): DashboardPanel {
  return {
    id: 1,
    position: 0,
    title: '',
    kind: 'red',
    params: {},
    chart: 'line',
    span: 12,
    ...overrides,
  }
}

const window = { from: '2026-09-08T10:00:00Z', to: '2026-09-08T11:00:00Z' }

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('stepFor', () => {
  it('keeps the bucket count near a chart-sized number', () => {
    // These are the steps the shell's own presets use for the same ranges: a
    // panel and a pillar page asked about the same hour should draw the same
    // buckets.
    expect(stepFor('2026-09-08T10:00:00Z', '2026-09-08T11:00:00Z')).toBe('30s')
    expect(stepFor('2026-09-01T10:00:00Z', '2026-09-08T10:00:00Z')).toBe('1h')
  })
})

describe('redMeasure', () => {
  it('falls back to latency for a measure nobody defined', () => {
    expect(redMeasure({ measure: 'calls' })).toBe('calls')
    expect(redMeasure({ measure: 'p999' })).toBe('latency')
    expect(redMeasure({})).toBe('latency')
  })
})

describe('loadPanel', () => {
  it('asks the RED endpoint with the panel’s own parameters', async () => {
    stub({
      service: 'checkout',
      range: { from: window.from, to: window.to },
      step_seconds: 30,
      points: [
        {
          timestamp: window.from,
          calls: 10,
          errors: 1,
          error_rate: 0.1,
          calls_per_sec: 2,
          latency: { p50_ns: 1e6, p95_ns: 4e6, p99_ns: 9e6 },
        },
      ],
    })

    const data = await loadPanel(panel({ params: { service: 'checkout', operation: 'GET /pay' } }), window)

    expect(urls[0]).toContain('/metrics/red')
    expect(urls[0]).toContain('service=checkout')
    expect(urls[0]).toContain('operation=GET+%2Fpay')
    // p95 in the one bucket with calls; the quiet ones have no latency at all.
    expect(data.series[0]?.values[0]).toBe(4e6)
    expect(data.series[0]?.values.slice(1).every((v) => v === null)).toBe(true)
    expect(data.empty).toBe(false)
  })

  it('draws the measure the panel names, not always latency', async () => {
    stub({
      service: 'checkout',
      range: { from: window.from, to: window.to },
      step_seconds: 30,
      points: [
        {
          timestamp: window.from,
          calls: 10,
          errors: 1,
          error_rate: 0.25,
          calls_per_sec: 2,
          latency: { p50_ns: 1e6, p95_ns: 4e6, p99_ns: 9e6 },
        },
      ],
    })

    const data = await loadPanel(panel({ params: { service: 'checkout', measure: 'errors' } }), window)
    // The whole window at the series' step: one reported bucket, 119 quiet ones.
    expect(data.series[0]?.values).toHaveLength(120)
    expect(data.series[0]?.values[0]).toBe(0.25)
  })

  it('places a RED panel on the window grid and reads its headline from the last real bucket', async () => {
    const red = (at: string, rate: number) => ({
      timestamp: at, calls: 1, errors: 0, error_rate: 0, calls_per_sec: rate,
      latency: { p50_ns: 1, p95_ns: 2, p99_ns: 3 },
    })
    stub({
      service: 'checkout', range: window, step_seconds: 600,
      points: [red('2026-09-08T10:00:00Z', 1), red('2026-09-08T10:30:00Z', 3)],
    })

    const data = await loadPanel(panel({ params: { service: 'checkout', measure: 'calls' } }), window)
    expect(data.timestamps).toHaveLength(6)
    expect(data.series[0]?.values).toEqual([1, 0, 0, 3, 0, 0])
    expect(data.stat?.value).toBe(formatRate(3))
  })

  it('keeps each metric line on its own buckets when one started late', async () => {
    stub({
      name: 'heap', unit: 'By', kind: 'gauge', aggregation: 'avg', range: window, step_seconds: 1200, truncated: false,
      lines: [
        { labels: { pod: 'a' }, points: [{ timestamp: '2026-09-08T10:00:00Z', value: 1 }, { timestamp: '2026-09-08T10:20:00Z', value: 2 }] },
        { labels: { pod: 'b' }, points: [{ timestamp: '2026-09-08T10:40:00Z', value: 9 }] },
      ],
    })

    const data = await loadPanel(panel({ kind: 'metric', params: { name: 'heap' } }), window)
    expect(data.timestamps).toHaveLength(3)
    expect(data.series.map((s) => s.values)).toEqual([[1, 2, null], [null, null, 9]])
    expect(data.stat?.value).toBe(formatCount(2))
  })

  it('reads a request panel per minute at the step it asked for, not the distance between two buckets', async () => {
    const bucket = (ts: string, calls: number) => ({
      ts, calls, normal: calls, slow: 0, very_slow: 0, stalled: 0, errors: 0,
      http_5xx: 0, http_4xx: 0, suspicious: 0, duration_sum_ns: 0, p95_ns: 0,
    })
    stub({
      range: window,
      totals: bucket('', 60),
      // 30 calls in each of two 30s buckets five minutes apart: 60/min while busy.
      series: [bucket('2026-09-08T10:00:00Z', 30), bucket('2026-09-08T10:05:00Z', 30)],
    })

    const data = await loadPanel(panel({ kind: 'requests', params: { measure: 'load' } }), window)
    expect(data.timestamps).toHaveLength(120)
    expect(data.series[0]?.values[0]).toBe(60)
    expect(data.series[0]?.values[1]).toBe(0)
  })

  it('asks for nothing at all when a required parameter is missing', async () => {
    stub({})
    // A panel with no service would otherwise become an unfiltered query
    // across the estate, which is the one request a dashboard must not make by
    // accident.
    const data = await loadPanel(panel({ params: {} }), window)
    expect(urls).toEqual([])
    expect(data.empty).toBe(true)
  })

  it('reads a count of zero incidents as an answer, not an absence', async () => {
    stub({ incidents: [] })
    const data = await loadPanel(
      panel({ kind: 'incident_counts', chart: 'stat', params: { status: 'open' } }),
      window,
    )
    expect(data.empty).toBe(false)
    expect(data.stat?.value).toBe('0')
  })

  it('turns log patterns into rows a table and a bar can both draw', async () => {
    stub({
      range: { from: window.from, to: window.to },
      patterns: [
        {
          hash: 'a',
          template: 'timeout talking to <ip>',
          sample: 'timeout talking to 10.0.0.2',
          service: 'checkout',
          environment: 'production',
          count: 42,
          errors: 42,
          level: 'error',
          last_seen: window.to,
        },
      ],
    })

    const data = await loadPanel(
      panel({ kind: 'log_patterns', chart: 'table', params: { service: 'checkout', limit: '5' } }),
      window,
    )
    expect(urls[0]).toContain('/logs/patterns')
    expect(urls[0]).toContain('limit=5')
    expect(data.rows[0]?.label).toBe('timeout talking to <ip>')
    expect(data.rows[0]?.value).toBe('42')
  })
})
