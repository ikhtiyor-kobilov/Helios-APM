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

function stub(errors: unknown[], exceptions: unknown[] = []) {
  calls.length = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      const body = url.includes('/errors/exceptions')
        ? { range: { from: '', to: '' }, exceptions }
        : url.includes('/errors')
          ? { range: { from: '', to: '' }, errors }
          : {}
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

  it('says what a failure with no exception recorded, in what it did record', async () => {
    // As on production: a client that recorded only the 502 it got back, a
    // server that answered 502 and logged why, and a span marked failed with
    // nothing else.
    stub([
      failure({
        service: 'billing-api', operation: 'GET', type: '', message: '', kind: 'client', advice: 'error_response',
        http_statuses: [502], target: '203.0.113.50:443/api/health', logs: 'untraced',
      }),
      failure({
        service: 'billing-web', operation: 'GET /api/health', type: '', message: '', kind: 'server', advice: 'error_response',
        http_statuses: [502], log_message: 'upstream answered 502 after 10012 ms', occurrences: 5,
      }),
      failure({ service: 'edge', operation: 'GET /', type: '', message: '', kind: 'server', advice: 'no_detail', logs: 'none', occurrences: 3 }),
    ])
    show('/errors?range=1h')

    const table = await screen.findByRole('table', { name: 'Errors & exceptions' })
    // The headline is the status, on the side of the call it was on.
    expect(within(table).getByRole('link', { name: 'Got HTTP 502 back from a call' })).toBeInTheDocument()
    expect(within(table).getByRole('link', { name: 'Answered HTTP 502' })).toBeInTheDocument()
    // The request's own log line is the message, tagged as a log line.
    const logged = within(table).getByText('upstream answered 502 after 10012 ms')
    expect(within(logged).getByText('log')).toBeInTheDocument()
    // With no line, the row says why.
    expect(within(table).getByText(/It called 65\.108\.33\.50:443\/api\/health\. The service's logs carry no trace id/)).toBeInTheDocument()
    expect(within(table).getByText('Marked failed, no reason recorded')).toBeInTheDocument()
    expect(within(table).getByText(/The service sent no logs in this window/)).toBeInTheDocument()
    // What was not recorded is not the headline.
    expect(within(table).queryByText(/No exception/)).not.toBeInTheDocument()
    expect(within(table).queryByText('An exception with no rule yet')).not.toBeInTheDocument()
  })

  it('narrows to one service from the URL', async () => {
    stub([failure({}), failure({ service: 'cart', type: 'KeyError' })])
    show('/errors?range=1h&service=cart')
    await waitFor(() => expect(screen.getByText('KeyError')).toBeInTheDocument())
    expect(screen.queryByText('TimeoutError')).not.toBeInTheDocument()
  })

  // Prod, billing-web: the rows read "ECONNREFUSED ?.?.?.?:?", a Node frame
  // "TCPConnectWrap.afterConnect [as oncomplete]", and "because of billing-web"
  // on a billing-web row.
  it('shows a network failure as recorded, without the runtime internals or its own service as the cause', async () => {
    const refused = { key: 'say.failure.refused.at', args: { target: 'api:4000', address: '10.0.3.9:4000' } }
    stub([
      failure({
        service: 'billing-web', operation: 'GET', kind: 'client', type: 'ECONNREFUSED',
        message: 'connect ECONNREFUSED ?.?.?.?:?', sample_message: 'connect ECONNREFUSED 10.0.3.9:4000', plain: refused,
        location: 'node:net:2083 · TCPConnectWrap.afterConnect [as oncomplete]', in_library: true, occurrences: 4,
      }),
      failure({
        service: 'billing-web', operation: 'fetch GET http://api:4000/api/health/report', kind: 'client', type: 'TypeError', message: 'fetch failed',
        occurrences: 6,
        caused_by: {
          service: 'billing-web', type: 'ECONNREFUSED', message: 'connect ECONNREFUSED ?.?.?.?:?',
          sample_message: 'connect ECONNREFUSED 10.0.3.9:4000', plain: refused, share: 0.67,
        },
      }),
    ])
    show('/errors?range=7d')

    // Named by its type, its real message word for word under it.
    expect(await screen.findByText('connect ECONNREFUSED 10.0.3.9:4000', { selector: '.cell-clamp' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'ECONNREFUSED' })).toBeInTheDocument()
    expect(screen.getByText('node:net:2083')).toBeInTheDocument()
    expect(screen.getByText('The cause of 67% of these, found in their traces: connect ECONNREFUSED 10.0.3.9:4000')).toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/\?\.\?|TCPConnectWrap|because of billing-web|refused the connection/)
  })

  // a classic APM counts an ERROR line as an error of its own, with no failed
  // span behind it: named by what the line said, by the logger that wrote it.
  it('lists an error only a log said, named by its line and its logger', async () => {
    stub([
      failure({
        service: 'worker', operation: 'billing', source: 'log', type: undefined,
        message: 'charge ? declined by bank', sample_message: 'charge 8412 declined by bank', occurrences: 2,
      }),
    ])
    show('/errors?range=1h')

    expect(await screen.findByRole('link', { name: 'charge 8412 declined by bank' })).toBeInTheDocument()
    expect(screen.getByText('log · billing')).toBeInTheDocument()
  })

  // a classic APM's Exceptions tab: one row per type and service over every
  // endpoint, with its rate; a logged error by its logger.
  it('lists exceptions by type and service in their own tab', async () => {
    const now = new Date().toISOString()
    stub(
      [failure({})],
      [
        { service: 'orders', type: 'TimeoutError', occurrences: 120, per_minute: 2, operations: 3, first_seen: now, last_seen: now, sample_message: 'deadline exceeded' },
        { service: 'worker', logger: 'billing', source: 'log', occurrences: 4, per_minute: 0.07, operations: 1, first_seen: now, last_seen: now },
      ],
    )
    show('/errors?range=1h&tab=exceptions')

    const timeout = await screen.findByRole('link', { name: 'TimeoutError' })
    expect(timeout.getAttribute('href')).toContain('q=TimeoutError')
    expect(screen.getByText('3 endpoints')).toBeInTheDocument()
    expect(screen.getByText('2.00')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'log · billing' })).toBeInTheDocument()
    expect(calls.some((url) => url.includes('/errors/exceptions'))).toBe(true)
  })
})
