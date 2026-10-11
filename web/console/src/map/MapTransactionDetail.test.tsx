import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { MapTransactionDetail, splitTransactionKey } from './MapTransactionDetail'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * The panel that says which four seconds of a four-second checkout are the
 * ones worth looking at.
 */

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

describe('splitTransactionKey', () => {
  it('splits on the first separator only', () => {
    // A transaction name can contain anything a span name can, including the
    // separator. Splitting on all of them truncates the name.
    expect(splitTransactionKey('checkout|GET /a|b')).toEqual({
      service: 'checkout',
      name: 'GET /a|b',
    })
  })

  it('refuses a key that is missing half of itself', () => {
    expect(splitTransactionKey('checkout')).toBeNull()
    expect(splitTransactionKey('|GET /a')).toBeNull()
    expect(splitTransactionKey('checkout|')).toBeNull()
  })
})

describe('the transaction breakdown', () => {
  it('shows nothing at all when no transaction is selected', () => {
    const { container } = show(<MapTransactionDetail selected={null} refreshMs={0} />)
    expect(container.firstChild).toBeNull()
  })

  it('says where the time goes, per transaction rather than in total', async () => {
    stubFetch({
      service: 'checkout',
      name: 'POST /checkout',
      sampled: 200,
      hotspots: [
        {
          service: 'orders-db',
          operation: 'SELECT orders',
          kind: 'client',
          backend: 'orders-db',
          calls: 8000,
          per_transaction: 40,
          errors: 0,
          self_ns: 420e9,
          avg_ns: 2.1e9,
          share: 0.62,
        },
      ],
      snapshots: [],
    })

    show(<MapTransactionDetail selected="checkout|POST /checkout" refreshMs={0} />)

    await waitFor(() => expect(screen.getByText('SELECT orders')).toBeInTheDocument())
    // Forty calls per checkout is a loop. The total — eight thousand — only
    // says the database is busy, which it always is.
    expect(screen.getByText('40.0×')).toBeInTheDocument()
    expect(screen.getByText('2.1 s')).toBeInTheDocument()
    // The sample size, because a breakdown over two hundred traces is a
    // different claim from one over two.
    expect(screen.getByText('Over a sample of 200 traces')).toBeInTheDocument()
  })

  it('links a snapshot to the trace and says why it was kept', async () => {
    stubFetch({
      service: 'checkout',
      name: 'POST /checkout',
      sampled: 10,
      hotspots: [],
      snapshots: [
        {
          trace_id: 'abc123',
          start: '2026-09-16T04:00:00Z',
          duration_ns: 9e9,
          span_count: 40,
          error_count: 1,
          reason: 'failed',
        },
      ],
    })

    show(<MapTransactionDetail selected="checkout|POST /checkout" refreshMs={0} />)

    const link = await screen.findByRole('link', { name: /failed/ })
    expect(link).toHaveAttribute('href', '/traces/abc123')
  })

  it('opens the transaction’s own page, leaving the map’s selection behind', async () => {
    stubFetch({ service: 'checkout', name: 'POST /checkout', sampled: 0, hotspots: [], snapshots: [] })

    show(<MapTransactionDetail selected="checkout|POST /checkout" refreshMs={0} />)

    const link = await screen.findByRole('link', { name: 'Open the transaction' })
    const href = link.getAttribute('href')!
    const params = new URLSearchParams(href.split('?')[1])
    expect(href.startsWith('/transactions/view?')).toBe(true)
    expect(params.get('service')).toBe('checkout')
    expect(params.get('name')).toBe('POST /checkout')
    expect(params.has('tx')).toBe(false)
  })

  it('explains an empty sample rather than drawing an empty breakdown', async () => {
    // The measurements go back forty-five days and the traces behind them
    // seven, so a window past the trace retention has numbers and no traces.
    stubFetch({ service: 'checkout', name: 'POST /checkout', sampled: 0, hotspots: [], snapshots: [] })

    show(<MapTransactionDetail selected="checkout|POST /checkout" refreshMs={0} />)

    await waitFor(() =>
      expect(screen.getByText('No traces of this transaction in the window')).toBeInTheDocument(),
    )
  })
})
