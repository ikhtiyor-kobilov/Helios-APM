import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Errors } from './Errors'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * Errors: every service's failures as a list beside the selected one's
 * detail (what it said, where, when), with slow requests and slow SQL in
 * their own tabs.
 */

const calls: string[] = []

function stub(errors: unknown[], extra: { exceptions?: unknown[]; requests?: Record<string, unknown[]>; statements?: unknown[] } = {}) {
  calls.length = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      const category = new URL(url, 'http://x').searchParams.get('category') ?? ''
      const body = url.includes('/errors/exceptions')
        ? { range: { from: '', to: '' }, exceptions: extra.exceptions ?? [] }
        : url.includes('/errors')
          ? { range: { from: '2026-12-02T08:00:00Z', to: '2026-12-02T09:00:00Z' }, errors }
          : url.includes('/requests')
            ? { range: { from: '', to: '' }, requests: extra.requests?.[category] ?? [] }
            : url.includes('/databases')
              ? { range: { from: '', to: '' }, databases: [], statements: extra.statements ?? [] }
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

const list = () => screen.findByRole('list', { name: 'Failures, most frequent first' })
const detail = () => screen.getByRole('article')

describe('the errors page', () => {
  it('shows where a failure happened: service, transaction, endpoint, URL, host, status and line', async () => {
    stub([
      failure({
        kind: 'client', operation: 'POST', type: 'httpx.ReadTimeout', message: 'timed out', http_statuses: [504],
        url: 'http://payments:7000/charge', hosts: ['web-2'], location: 'orders.py:12 · place',
        transaction: { service: 'gateway', name: 'POST /checkout/{id}' }, trend: [0, 0, 3, 37],
      }),
      failure({ service: 'cart', type: '', message: '', operation: 'GET /cart', occurrences: 2, sample_trace: '00000000', advice: 'no_detail', logs: 'none' }),
    ])
    show('/errors?range=1h&app=shop')

    const rows = await list()
    expect(within(rows).getByRole('button', { name: /httpx\.ReadTimeout/ })).toHaveAttribute('aria-pressed', 'true')
    // The row says where in one line: side, service, endpoint and URL, transaction, host.
    expect(within(rows).getByText('POST · http://payments:7000/charge')).toBeInTheDocument()
    expect(within(rows).getByText('POST /checkout/{id}')).toBeInTheDocument()
    expect(within(rows).getByText('web-2')).toBeInTheDocument()

    // The first row is open beside the list, every fact labelled.
    const open = detail()
    expect(within(open).getByText('timed out', { selector: 'pre' })).toBeInTheDocument()
    expect(within(open).getByText('http://payments:7000/charge')).toBeInTheDocument()
    expect(within(open).getByRole('link', { name: /POST \/checkout\/\{id\}/ }).getAttribute('href')).toContain('/transactions/view')
    expect(within(open).getByText('orders.py:12 · place')).toBeInTheDocument()
    expect(within(open).getByText('Still happening')).toBeInTheDocument()
    expect(within(open).getByRole('link', { name: 'Open the trace' }).getAttribute('href')).toContain('/traces/abc123')
    // The logs link opens that request's own lines.
    expect(within(open).getByRole('link', { name: 'Open the logs' }).getAttribute('href')).toContain('trace_id=abc123')
    expect(calls.some((url) => url.includes('/errors') && url.includes('app=shop'))).toBe(true)

    // A row without a kept trace has no trace link, and says what it lacks.
    fireEvent.click(within(rows).getByRole('button', { name: /GET \/cart/ }))
    const other = detail()
    expect(within(other).queryByRole('link', { name: 'Open the trace' })).not.toBeInTheDocument()
    expect(within(other).getByText('the span recorded no URL')).toBeInTheDocument()
    expect(within(other).getByText('not sent (no host.name)')).toBeInTheDocument()
    expect(within(other).getByText(/The service sent no logs in this window/)).toBeInTheDocument()
    expect(within(other).getByRole('link', { name: 'Open the logs' }).getAttribute('href')).toContain('level=error')
  })

  it('says what a failure with no exception recorded, in what it did record', async () => {
    stub([
      failure({
        service: 'billing-api', operation: 'GET', type: '', message: '', kind: 'client', advice: 'error_response',
        http_statuses: [502], target: '203.0.113.50:443/api/health', logs: 'untraced', occurrences: 9,
      }),
      failure({
        service: 'billing-web', operation: 'GET /api/health', type: '', message: '', kind: 'server', advice: 'error_response',
        http_statuses: [502], log_message: 'upstream answered 502 after 10012 ms', occurrences: 5,
      }),
    ])
    show('/errors?range=1h')

    const rows = await list()
    // The headline is the status, on the side of the call it was on.
    expect(within(rows).getByText('Got HTTP 502 back from a call')).toBeInTheDocument()
    expect(within(rows).getByText('Answered HTTP 502')).toBeInTheDocument()
    // The request's own log line is the message, tagged as a log line.
    const logged = within(rows).getByText('upstream answered 502 after 10012 ms')
    expect(within(logged).getByText('log')).toBeInTheDocument()

    const open = detail()
    expect(within(open).getByText('203.0.113.50:443/api/health')).toBeInTheDocument()
    expect(within(open).getByText(/The service's logs carry no trace id/)).toBeInTheDocument()

    fireEvent.click(within(rows).getByRole('button', { name: /Answered HTTP 502/ }))
    expect(within(detail()).getByRole('heading', { name: 'Error log' })).toBeInTheDocument()
    expect(within(detail()).getByText('upstream answered 502 after 10012 ms', { selector: 'pre' })).toBeInTheDocument()
  })

  it('filters by what was recorded, and narrows to one service from the URL', async () => {
    stub([
      failure({}),
      failure({ service: 'cart', type: '', message: '', operation: 'GET /cart', kind: 'server', advice: 'error_response', http_statuses: [503] }),
      failure({ service: 'cart', type: 'KeyError', operation: 'GET /cart/item' }),
    ])
    show('/errors?range=1h')
    const rows = await list()
    fireEvent.click(screen.getByRole('button', { name: /HTTP 5xx/ }))
    expect(within(rows).getAllByRole('button')).toHaveLength(1)
    expect(within(rows).getByText('Answered HTTP 503')).toBeInTheDocument()
  })

  it('narrows to one service from the URL', async () => {
    stub([failure({}), failure({ service: 'cart', type: 'KeyError' })])
    show('/errors?range=1h&service=cart')
    await waitFor(() => expect(screen.getAllByText('KeyError').length).toBeGreaterThan(0))
    expect(screen.queryByText('TimeoutError')).not.toBeInTheDocument()
  })

  // Prod, billing-web: the rows read "ECONNREFUSED ?.?.?.?:?", a Node frame
  // "TCPConnectWrap.afterConnect [as oncomplete]", and "because of billing-web"
  // on a billing-web row.
  it('shows a network failure as recorded, and its symptoms only when asked', async () => {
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

    const rows = await list()
    expect(within(rows).getAllByRole('button')).toHaveLength(1)
    expect(within(detail()).getByText('connect ECONNREFUSED 10.0.3.9:4000', { selector: 'pre' })).toBeInTheDocument()
    expect(within(detail()).getByText('node:net:2083')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('checkbox', { name: /Show symptoms too \(1\)/ }))
    fireEvent.click(within(rows).getByRole('button', { name: /TypeError/ }))
    expect(within(detail()).getByText(/connect ECONNREFUSED 10\.0\.3\.9:4000/, { selector: 'code' })).toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/\?\.\?|TCPConnectWrap|because of billing-web|refused the connection/)
  })

  // A classic APM counts an ERROR line as an error of its own, with no failed
  // span behind it: named by what the line said, by the logger that wrote it.
  it('lists an error only a log said, named by its line and its logger', async () => {
    stub([
      failure({
        service: 'worker', operation: 'billing', source: 'log', type: undefined,
        message: 'charge ? declined by bank', sample_message: 'charge 8412 declined by bank', occurrences: 2,
      }),
    ])
    show('/errors?range=1h')

    const rows = await list()
    expect(within(rows).getByText('charge 8412 declined by bank')).toBeInTheDocument()
    expect(within(rows).getByText('Log line')).toBeInTheDocument()
    expect(within(detail()).getByText('Logger')).toBeInTheDocument()
    expect(within(detail()).getByText('billing')).toBeInTheDocument()
  })

  // A classic APM's Exceptions tab: one row per type and service over every
  // endpoint, with its rate; a logged error by its logger.
  it('lists exceptions by type and service in their own tab', async () => {
    const now = new Date().toISOString()
    stub([failure({})], {
      exceptions: [
        { service: 'orders', type: 'TimeoutError', occurrences: 120, per_minute: 2, operations: 3, first_seen: now, last_seen: now, sample_message: 'deadline exceeded' },
        { service: 'worker', logger: 'billing', source: 'log', occurrences: 4, per_minute: 0.07, operations: 1, first_seen: now, last_seen: now },
      ],
    })
    show('/errors?range=1h&tab=exceptions')

    const timeout = await screen.findByRole('link', { name: 'TimeoutError' })
    expect(timeout.getAttribute('href')).toContain('q=TimeoutError')
    expect(screen.getByText('3 endpoints')).toBeInTheDocument()
    expect(screen.getByText('2.00')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'log · billing' })).toBeInTheDocument()
    expect(calls.some((url) => url.includes('/errors/exceptions'))).toBe(true)
  })

  it('lists slow requests, slowest first, against their own threshold', async () => {
    const at = '2026-12-02T08:30:00Z'
    stub([failure({})], {
      requests: {
        slow: [{ trace_id: 't1', ts: at, service: 'orders', operation: 'GET /orders', duration_ns: 900e6, status: 'ok', category: 'slow', slow_ns: 300e6, http_status: 200 }],
        stalled: [{ trace_id: 't2', ts: at, service: 'cart', operation: 'POST /cart', duration_ns: 31e9, status: 'error', category: 'stalled', http_status: 504, message: 'upstream timeout' }],
      },
    })
    show('/errors?range=1h&tab=slow')

    const table = await screen.findByRole('table', { name: 'Slow requests' })
    const links = within(table).getAllByRole('link')
    expect(links[0]).toHaveTextContent('POST /cart')
    expect(links[0]!.getAttribute('href')).toContain('/traces/t2')
    expect(within(table).getByText('504')).toBeInTheDocument()
    expect(within(table).getByText('upstream timeout')).toBeInTheDocument()
    expect(within(table).getByText('slow above 300 ms')).toBeInTheDocument()
    expect(['slow', 'very_slow', 'stalled'].every((c) => calls.some((url) => url.includes(`category=${c}`)))).toBe(true)
  })

  it('lists slow SQL statements, the ones with stalled calls first', async () => {
    const statement = (over: Record<string, unknown>) => ({
      service: 'orders', dependency: 'postgres', statement: 'SELECT 1', calls: 10, errors: 0, traces: 5, p95_ns: 5e6,
      baseline_calls: 0, baseline_errors: 0, baseline_traces: 0, baseline_p95_ns: 0, first_at: '', slow: 0, very_slow: 0, stalled: 0,
      calls_per_request: 1, error_rate: 0, ...over,
    })
    stub([failure({})], {
      statements: [statement({ statement: 'SELECT * FROM orders WHERE id = ?', p95_ns: 90e6 }), statement({ statement: 'UPDATE stock SET n = n - ?', stalled: 2 })],
    })
    show('/errors?range=1h&tab=sql')

    const table = await screen.findByRole('table')
    const rows = within(table).getAllByRole('row')
    expect(rows[1]).toHaveTextContent('UPDATE stock')
    expect(screen.getByRole('link', { name: 'All databases' }).getAttribute('href')).toContain('/databases')
  })
})
