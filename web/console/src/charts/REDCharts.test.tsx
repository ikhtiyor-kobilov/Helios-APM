import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

import { I18nProvider } from '../i18n/I18nProvider'
import { REDCharts } from './REDCharts'

/*
 * The usual-range switch: off, one read; on, the same read for each of the
 * past seven days, drawn as a band, and a bucket far above it named in words.
 */

vi.mock('../state/query', async () => {
  const { rangeById } = await import('../lib/timeRange')
  const range = rangeById('15m')
  return {
    useQueryState: () => ({ range, env: '', refresh: { id: 'off', label: 'Off', ms: 0 } }),
    useWindowResolver: () => () => ({ from: '2026-12-12T10:00:00.000Z', to: '2026-12-12T10:03:00.000Z' }),
    useOptionalQueryState: () => null,
  }
})

const DAY = 86_400_000

function point(at: number, rate: number) {
  return {
    timestamp: new Date(at).toISOString(),
    calls: rate * 60,
    errors: 0,
    error_rate: 0,
    calls_per_sec: rate,
    latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 3e6 },
  }
}

let asked: URL[]

function stub() {
  asked = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), 'http://h')
      asked.push(url)
      if (url.pathname.endsWith('/annotations')) return { ok: true, status: 200, json: async () => ({ annotations: [] }) } as Response
      const from = Date.parse(url.searchParams.get('from')!)
      const to = Date.parse(url.searchParams.get('to')!)
      // Today the last minute jumps to 100/s; on past days it sits at 10.
      const today = from > Date.parse('2026-12-12T00:00:00Z')
      const points = [0, 1, 2].map((i) => point(from + i * 60_000, today && i === 2 ? 100 : 10))
      return {
        ok: true,
        status: 200,
        json: async () => ({ service: 'orders', range: { from: new Date(from).toISOString(), to: new Date(to).toISOString() }, step_seconds: 60, points }),
      } as Response
    }),
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
  window.localStorage.clear()
})

describe('REDCharts usual range', () => {
  it('reads the past seven days only when switched on, and names the bucket outside it', async () => {
    stub()
    render(
      <I18nProvider initial="en">
        <REDCharts service="orders" subject="orders" />
      </I18nProvider>,
    )
    await waitFor(() => expect(asked.filter((u) => u.pathname.endsWith('/metrics/red'))).toHaveLength(1))

    await userEvent.click(screen.getByRole('button', { name: 'Usual range' }))

    await waitFor(() => expect(asked.filter((u) => u.pathname.endsWith('/metrics/red'))).toHaveLength(8))
    const backs = asked
      .filter((u) => u.pathname.endsWith('/metrics/red'))
      .slice(1)
      .map((u) => (Date.parse('2026-12-12T10:00:00.000Z') - Date.parse(u.searchParams.get('from')!)) / DAY)
    expect(backs.sort()).toEqual([1, 2, 3, 4, 5, 6, 7])
    expect(await screen.findByText(/^1 point outside the usual range/)).toBeInTheDocument()
    expect(window.localStorage.getItem('helios.baseline')).toBe('1')
  })
})
