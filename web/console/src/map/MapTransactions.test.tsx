import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { MapTransactions, sortTransactions, transactionKey, worstTransaction } from './MapTransactions'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import type { BusinessTransaction } from '../lib/api'

/*
 * The one table on this page that is not about services.
 *
 * Its whole reason to exist is that a screen of healthy services can sit above
 * a support queue full of complaints: eight services at 99.9% multiply out to
 * one failed checkout in a hundred and twenty, and no service's own number
 * says so.
 */

function tx(over: Partial<BusinessTransaction> = {}): BusinessTransaction {
  return {
    service: 'checkout',
    name: 'POST /checkout',
    calls: 1000,
    errors: 0,
    error_rate: 0,
    calls_per_sec: 1.1,
    latency: { p50_ns: 20e6, p95_ns: 90e6, p99_ns: 200e6 },
    services: ['checkout', 'payment'],
    spans_per_call: 12,
    ...over,
  }
}

describe('sortTransactions', () => {
  it('ranks failures by how many, not by what share', () => {
    // A test endpoint failing every call must not sit above the one costing
    // real customers real orders.
    const rows = sortTransactions(
      [
        tx({ name: 'GET /healthz', calls: 4, errors: 4, error_rate: 1 }),
        tx({ name: 'POST /checkout', calls: 10_000, errors: 300, error_rate: 0.03 }),
      ],
      'failing',
    )
    expect(rows[0]!.name).toBe('POST /checkout')
  })

  it('orders by requests and by tail when asked for those instead', () => {
    const rows = [
      tx({ name: 'a', calls: 10, latency: { p50_ns: 1, p95_ns: 900e6, p99_ns: 1e9 } }),
      tx({ name: 'b', calls: 9000, latency: { p50_ns: 1, p95_ns: 10e6, p99_ns: 12e6 } }),
    ]
    expect(sortTransactions(rows, 'busiest')[0]!.name).toBe('b')
    expect(sortTransactions(rows, 'slowest')[0]!.name).toBe('a')
  })

  it('does not reorder the caller’s array', () => {
    const rows = [tx({ name: 'a', calls: 1 }), tx({ name: 'b', calls: 2 })]
    sortTransactions(rows, 'busiest')
    expect(rows[0]!.name).toBe('a')
  })
})

describe('worstTransaction', () => {
  it('grades by health first, so a small broken thing beats a big healthy one', () => {
    const worst = worstTransaction([
      tx({ name: 'GET /cart', calls: 90_000 }),
      tx({ name: 'POST /checkout', calls: 100, errors: 40, error_rate: 0.4 }),
    ])
    expect(worst?.name).toBe('POST /checkout')
  })
})

describe('transactionKey', () => {
  it('identifies a transaction by both halves of its name', () => {
    // Two services can both have a `GET /health`, and they are two rows.
    expect(transactionKey({ service: 'checkout', name: 'GET /health' })).not.toBe(
      transactionKey({ service: 'payment', name: 'GET /health' }),
    )
  })
})

function show(ui: React.ReactNode) {
  return render(
    <MemoryRouter initialEntries={['/map?range=1h']}>
      <I18nProvider initial="en">
        <QueryProvider>{ui}</QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

function stubFetch(body: Record<string, unknown>) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({
      ok: true,
      status: 200,
      statusText: '200',
      json: async () => body,
    })) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('the transactions table', () => {
  const props = {
    selected: null,
    onSelect: () => {},
    onHover: () => {},
    sort: 'busiest' as const,
    onSort: () => {},
    refreshMs: 0,
  }

  it('shows what was asked for, how much of it failed and how long it took', async () => {
    stubFetch({ transactions: [tx({ errors: 30, error_rate: 0.03 })] })
    show(<MapTransactions {...props} />)

    await waitFor(() => expect(screen.getByText('POST /checkout')).toBeInTheDocument())
    expect(screen.getByText('1k')).toBeInTheDocument()
    expect(screen.getByText('3.0%')).toBeInTheDocument()
    expect(screen.getByText('90 ms')).toBeInTheDocument()
    // The path, which is the fact that makes this a transaction rather than a
    // row about one service.
    expect(screen.getByText('2 services · 12 spans')).toBeInTheDocument()
  })

  it('hands the path up on hover so the map can light it', async () => {
    const user = userEvent.setup()
    const seen: (string[] | null)[] = []
    stubFetch({ transactions: [tx()] })
    show(<MapTransactions {...props} onHover={(services) => seen.push(services)} />)

    await waitFor(() => expect(screen.getByText('POST /checkout')).toBeInTheDocument())
    await user.hover(screen.getByText('POST /checkout'))
    expect(seen.at(-1)).toEqual(['checkout', 'payment'])
  })

  it('says the path is gone rather than claiming a transaction touched nothing', async () => {
    // Past the trace retention the rollup still has the numbers and nothing
    // has the path. A "0 services" cell would read as a broken transaction.
    stubFetch({ transactions: [tx({ services: undefined, spans_per_call: undefined })] })
    show(<MapTransactions {...props} />)

    await waitFor(() => expect(screen.getByText('POST /checkout')).toBeInTheDocument())
    expect(screen.getByText('older than the traces')).toBeInTheDocument()
    expect(screen.queryByText('0 services · 0 spans')).not.toBeInTheDocument()
  })

  it('shows how the calls went, not only where the tail was', async () => {
    stubFetch({
      transactions: [
        tx({
          calls: 1000,
          health: {
            normal: 900,
            slow: 50,
            very_slow: 20,
            stalled: 10,
            failed: 20,
            baseline_ns: 100e6,
            slow_ns: 300e6,
            very_slow_ns: 500e6,
            stalled_ns: 1000e6,
          },
        }),
      ],
    })
    show(<MapTransactions {...props} />)

    await waitFor(() => expect(screen.getByText('POST /checkout')).toBeInTheDocument())
    // The label carries the counts, because a bar nobody can read the numbers
    // off is decoration, and it carries the baseline, because "slow" is three
    // times what this transaction usually costs and means nothing without it.
    const bar = screen.getByLabelText(/slow: 50/)
    expect(bar).toHaveAccessibleName(/failed: 20/)
    expect(bar).toHaveAccessibleName(/normally 100 ms/)
  })

  it('says a transaction is ungraded rather than drawing an empty bar', async () => {
    stubFetch({ transactions: [tx({ health: undefined })] })
    show(<MapTransactions {...props} />)

    await waitFor(() => expect(screen.getByText('POST /checkout')).toBeInTheDocument())
    expect(screen.getByText('not graded yet')).toBeInTheDocument()
  })

  it('explains an empty window rather than showing an empty table', async () => {
    stubFetch({ transactions: [] })
    show(<MapTransactions {...props} />)

    await waitFor(() =>
      expect(screen.getByText('No completed transactions in this window')).toBeInTheDocument(),
    )
  })
})
