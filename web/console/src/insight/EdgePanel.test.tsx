import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { EdgeCharts } from './EdgePanel'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * A picked line of the map says how many of its calls were slow, very slow
 * or stalled, against what that line normally costs.
 */

function stub(body: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({ ok: true, status: 200, statusText: '200', json: async () => body })) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

const series = (grades: unknown) => ({
  service: 'checkout', operation: '-> orders-db', range: { from: '', to: '' }, step_seconds: 60,
  points: [{ timestamp: '2026-10-21T10:00:00Z', calls: 10, errors: 0, calls_per_sec: 1, error_rate: 0, latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 3e6 } }],
  ...(grades ? { grades } : {}),
})

function show() {
  return render(
    <MemoryRouter initialEntries={['/map?range=1h']}>
      <I18nProvider initial="en">
        <QueryProvider>
          <EdgeCharts client="checkout" server="orders-db" />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('a picked edge', () => {
  it('counts its calls by grade against its own median', async () => {
    stub(series({ normal: 900, slow: 120, very_slow: 8, stalled: 1, failed: 3, baseline_ns: 4e6, slow_ns: 12e6, very_slow_ns: 20e6, stalled_ns: 40e6 }))
    show()
    expect(await screen.findByText('120 slow')).toBeInTheDocument()
    expect(screen.getByText('8 very slow')).toBeInTheDocument()
    expect(screen.getByText('1 stalled')).toBeInTheDocument()
    expect(screen.getByText('3 failed')).toBeInTheDocument()
    expect(screen.getByText(/normally 4(\.0)? ?ms/)).toBeInTheDocument()
  })

  it('does not call everything normal when there is no history to grade against', async () => {
    stub(series({ normal: 50, slow: 0, very_slow: 0, stalled: 0, failed: 0, baseline_ns: 0, slow_ns: 0, very_slow_ns: 0, stalled_ns: 0 }))
    show()
    expect(await screen.findByText('not graded yet')).toBeInTheDocument()
    expect(screen.queryByText('50 normal')).not.toBeInTheDocument()
  })
})
