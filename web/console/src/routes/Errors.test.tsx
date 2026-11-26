import { render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Errors } from './Errors'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * Errors & exceptions: every service's kinds of failure in one table.
 */

const calls: string[] = []

function stub(errors: unknown[]) {
  calls.length = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      const body = url.includes('/errors') ? { range: { from: '', to: '' }, errors } : {}
      return { ok: true, status: 200, statusText: '200', json: async () => body }
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

const failure = (over: Record<string, unknown>) => ({
  service: 'orders', operation: 'POST /orders', type: 'TimeoutError', message: 'deadline exceeded',
  occurrences: 40, first_seen: new Date().toISOString(), last_seen: new Date().toISOString(), sample_trace: 'abc123',
  ...over,
})

function show(path: string) {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Errors />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the errors page', () => {
  it('lists failures for the selected application, with a trace only where one was kept', async () => {
    stub([
      failure({ location: 'orders.py:12 · place' }),
      failure({ service: 'cart', type: '', operation: 'GET /cart', occurrences: 2, sample_trace: '00000000' }),
    ])
    show('/errors?range=1h&app=shop')

    const table = await screen.findByRole('table', { name: 'Errors & exceptions' })
    expect(within(table).getByText('TimeoutError')).toBeInTheDocument()
    // Where in the code it was thrown, beside what was thrown.
    expect(within(table).getByText('orders.py:12 · place')).toBeInTheDocument()
    // No exception type: the row names the operation instead of a blank.
    expect(within(table).getAllByText('GET /cart').length).toBeGreaterThan(0)
    expect(within(table).getAllByRole('link', { name: 'Open a trace' })).toHaveLength(1)
    expect(calls.some((url) => url.includes('/errors') && url.includes('app=shop'))).toBe(true)
  })

  it('says what a failure with no exception recorded, and does not call it a code error', async () => {
    // As on production: a client that recorded only the 502 it got back, and
    // a server span marked failed with nothing else.
    stub([
      failure({
        service: 'billing-api', operation: 'GET', type: '', message: '', kind: 'client', advice: 'error_response',
        http_statuses: [502], target: '203.0.113.50:443/api/health',
      }),
      failure({ service: 'edge', operation: 'GET /', type: '', message: '', kind: 'server', advice: 'no_detail', occurrences: 3 }),
    ])
    show('/errors?range=1h')

    const table = await screen.findByRole('table', { name: 'Errors & exceptions' })
    expect(within(table).getByText('An error response, no exception recorded')).toBeInTheDocument()
    expect(
      within(table).getByText(/No exception was recorded, so there is no code line\. The span recorded HTTP 502\. It called 65\.108\.33\.50:443\/api\/health\./),
    ).toBeInTheDocument()
    expect(within(table).getByText('Marked failed, no reason recorded')).toBeInTheDocument()
    expect(within(table).getByText(/the span is only marked failed/)).toBeInTheDocument()
    expect(within(table).queryByText('An exception with no rule yet')).not.toBeInTheDocument()
  })

  it('narrows to one service from the URL', async () => {
    stub([failure({}), failure({ service: 'cart', type: 'KeyError' })])
    show('/errors?range=1h&service=cart')
    await waitFor(() => expect(screen.getByText('KeyError')).toBeInTheDocument())
    expect(screen.queryByText('TimeoutError')).not.toBeInTheDocument()
  })
})
