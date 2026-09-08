import { describe, expect, it, vi, afterEach } from 'vitest'

import { loadPanel, redMeasure, stepFor } from './panels'
import type { DashboardPanel } from '../lib/api'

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
    expect(data.series[0]?.values).toEqual([4e6])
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
    expect(data.series[0]?.values).toEqual([0.25])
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
