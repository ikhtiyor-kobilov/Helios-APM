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

  it('narrows to one service from the URL', async () => {
    stub([failure({}), failure({ service: 'cart', type: 'KeyError' })])
    show('/errors?range=1h&service=cart')
    await waitFor(() => expect(screen.getByText('KeyError')).toBeInTheDocument())
    expect(screen.queryByText('TimeoutError')).not.toBeInTheDocument()
  })
})
