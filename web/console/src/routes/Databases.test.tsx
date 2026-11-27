import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Databases } from './Databases'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * The databases page: which statement the time goes to, how many times a
 * request makes it, and what changed.
 */

function stub(body: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const hit = String(input).includes('/databases') ? body : {}
      return { ok: true, status: 200, statusText: '200', json: async () => hit }
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

const statement = (text: string, extra: Record<string, unknown>) => ({
  service: 'checkout', dependency: 'orders-db', statement: text, calls: 4000, errors: 0, traces: 100,
  p95_ns: 3e6, baseline_calls: 200, baseline_errors: 0, baseline_traces: 100, baseline_p95_ns: 3e6,
  first_at: '2026-10-11T10:00:00Z', calls_per_request: 40, error_rate: 0, sample_trace: 'abc',
  slow: 0, very_slow: 0, stalled: 0,
  ...extra,
})

function show(path = '/databases?range=1h') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Databases />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the databases page', () => {
  it('finds the loop and says what changed', async () => {
    stub({
      range: { from: '', to: '' }, baseline: { from: '', to: '' },
      databases: [{
        name: 'orders-db', technology: 'postgresql', connection_type: 'db', calls: 9000, errors: 0, error_rate: 0,
        calls_per_sec: 2.5, latency: { p50_ns: 1e6, p95_ns: 3e6, p99_ns: 9e6 }, total_ns: 27e9,
        callers: ['checkout'], pool_utilisation: 0.9, saturated: true,
      }],
      statements: [
        statement('SELECT * FROM items WHERE order_id = ?', { verdicts: ['amplified'], calls_ratio: 20 }),
        statement('INSERT INTO audit VALUES (?)', { calls: 100, calls_per_request: 1 }),
      ],
    })
    const user = userEvent.setup()
    show('/databases?range=1h&tab=statements')

    await waitFor(() => expect(screen.getByTitle('SELECT * FROM items WHERE order_id = ?')).toBeInTheDocument())
    // Forty per request is flagged as a loop.
    expect(screen.getByTitle(/repeated within one request/)).toHaveTextContent('40.0×')
    // The pool is full, and the database table on the dashboard says so.
    await user.click(screen.getByRole('tab', { name: /Dashboard/ }))
    const dbs = screen.getByRole('table', { name: 'Databases' })
    expect(within(dbs).getByText('90%')).toHaveClass('cell-bad')
    expect(within(dbs).getByRole('link', { name: 'orders-db' })).toHaveAttribute('href', expect.stringContaining('backend=orders-db'))

    await user.click(screen.getByRole('tab', { name: /Statements/ }))
    await user.click(screen.getByRole('button', { name: /more calls per request/ }))
    expect(screen.queryByText('INSERT INTO audit VALUES (?)')).not.toBeInTheDocument()
  })

  it('says what to instrument when there is nothing', async () => {
    stub({ range: { from: '', to: '' }, baseline: { from: '', to: '' }, databases: [], statements: [] })
    show()
    await waitFor(() => expect(screen.getByText('No database calls in this window')).toBeInTheDocument())
  })

  it('grades each statement’s calls and copies its text for the DBA', async () => {
    stub({
      range: { from: '', to: '' }, baseline: { from: '', to: '' }, databases: [],
      statements: [
        statement('SELECT * FROM stock WHERE sku = ?', { slow: 120, very_slow: 8, stalled: 1 }),
        statement('SELECT 1', {}),
      ],
    })
    show('/databases?range=1h&tab=statements')
    const table = await screen.findByRole('table', { name: 'Statements' })
    expect(within(table).getAllByRole('columnheader', { name: /Slow calls/ })).toHaveLength(1)
    expect(within(table).getAllByText('120 slow').length).toBeGreaterThan(0)
    expect(within(table).getAllByText('8 very slow').length).toBeGreaterThan(0)
    expect(within(table).getAllByText('1 stalled').length).toBeGreaterThan(0)
    // One per statement; the ungraded one says so with a dash, not zeros.
    expect(within(table).getAllByRole('button', { name: 'Copy' }).length).toBeGreaterThanOrEqual(2)
    expect(within(table).queryByText('0 slow')).not.toBeInTheDocument()
  })
})
