import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Transactions } from './Transactions'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * The business transaction list: every entry point, narrowed by the filters
 * in the URL.
 */

const calls: string[] = []

function stub(transactions: unknown[]) {
  calls.length = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      const body = url.includes('/transactions') ? { range: { from: '', to: '' }, transactions } : {}
      return { ok: true, status: 200, statusText: '200', json: async () => body }
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

const red = { calls: 100, errors: 0, error_rate: 0, calls_per_sec: 1, latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 3e6, max_ns: 4e6 } }

function show(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Transactions />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the business transaction list', () => {
  it('asks for the selected application and narrows by the problem in the URL', async () => {
    stub([
      { service: 'orders', name: 'POST /orders', ...red, errors: 2, error_rate: 0.02 },
      { service: 'orders', name: 'GET /orders/{id}', ...red },
    ])
    show('/transactions?range=1h&app=shop&problem=failed')

    await waitFor(() => expect(screen.getByText('POST /orders')).toBeInTheDocument())
    expect(screen.queryByText('GET /orders/{id}')).not.toBeInTheDocument()
    expect(calls.some((url) => url.includes('/transactions') && url.includes('app=shop'))).toBe(true)
  })

  it('says so when the filters leave nothing, rather than showing an empty table', async () => {
    stub([{ service: 'orders', name: 'GET /orders/{id}', ...red }])
    show('/transactions?range=1h&problem=regressed')
    await waitFor(() => expect(screen.getByText('No transaction matches these filters')).toBeInTheDocument())
  })

  it('says there is nothing when the window has no transactions', async () => {
    stub([])
    show('/transactions?range=1h')
    await waitFor(() => expect(screen.getByText('No traced transaction starts here')).toBeInTheDocument())
  })
})
