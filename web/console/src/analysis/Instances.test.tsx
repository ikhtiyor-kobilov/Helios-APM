import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Instances } from './Instances'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * The panel that finds the one pod in twenty that is broken — the case every
 * other number on the service page averages away.
 */

function stub(body: Record<string, unknown>) {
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

function show() {
  return render(
    <MemoryRouter initialEntries={['/services/checkout?range=1h']}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Instances service="checkout" refreshMs={0} />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

function instance(over: Record<string, unknown> = {}) {
  return {
    id: 'checkout-7d9f',
    version: 'v2.4.1',
    calls: 900,
    errors: 0,
    error_rate: 0,
    calls_per_sec: 0.25,
    latency: { p50_ns: 20e6, p95_ns: 60e6, p99_ns: 90e6 },
    last_seen: new Date().toISOString(),
    ...over,
  }
}

afterEach(() => vi.unstubAllGlobals())

describe('the instances panel', () => {
  it('shows each process with the build it is running', async () => {
    // A half-applied deploy is two versions in one list, and the failing half
    // is usually all of one of them.
    stub({
      instances: [
        instance({ id: 'checkout-7d9f', version: 'v2.5.0', errors: 90, error_rate: 0.1 }),
        instance({ id: 'checkout-2ab1', version: 'v2.4.1' }),
      ],
    })

    show()

    await waitFor(() => expect(screen.getByText('checkout-7d9f')).toBeInTheDocument())
    expect(screen.getByText('v2.5.0')).toBeInTheDocument()
    expect(screen.getByText('10%')).toBeInTheDocument()
  })

  it('explains an empty list rather than implying the service has no processes', async () => {
    stub({ instances: [] })
    show()

    await waitFor(() =>
      expect(screen.getByText('No instance reported itself in this window')).toBeInTheDocument(),
    )
    // And says what makes one appear, which is one resource attribute.
    expect(screen.getByText(/service.instance.id/)).toBeInTheDocument()
  })

  it('shows why a slow instance is slow when its runtime reports metrics', async () => {
    stub({
      instances: [
        instance({
          id: 'checkout-hot',
          resources: {
            cpu_mean: 0.5,
            cpu_peak: 0.95,
            heap_used_bytes: 900 * 1024 * 1024,
            heap_limit_bytes: 1000 * 1024 * 1024,
            gc_share: 0.2,
            threads: 180,
          },
        }),
        instance({ id: 'checkout-quiet' }),
      ],
    })

    show()

    await waitFor(() => expect(screen.getByText('checkout-hot')).toBeInTheDocument())
    expect(screen.getByRole('columnheader', { name: 'CPU' })).toBeInTheDocument()
    expect(screen.getByText('95%').closest('td')).toHaveClass('cell-bad')
    expect(screen.getByText('90%').closest('td')).toHaveClass('cell-bad')
    expect(screen.getByText('20%').closest('td')).toHaveClass('cell-bad')
    expect(screen.getByText('180')).toBeInTheDocument()
    // The instance that sends nothing reads as unknown, not as idle.
    const quiet = screen.getByText('checkout-quiet').closest('tr')!
    expect(quiet.querySelectorAll('.cell-empty')).toHaveLength(4)
  })

  it('adds no resource columns when nothing reports them', async () => {
    stub({ instances: [instance()] })
    show()

    await waitFor(() => expect(screen.getByText('checkout-7d9f')).toBeInTheDocument())
    expect(screen.queryByRole('columnheader', { name: 'CPU' })).not.toBeInTheDocument()
  })
})
