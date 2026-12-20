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

function stub(body: Record<string, unknown>, memory: unknown[] = []) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => ({
      ok: true,
      status: 200,
      statusText: '200',
      // The heap verdicts are their own read; everything else is the list.
      json: async () => (String(url).includes('/memory') ? { step_seconds: 360, instances: memory } : body),
    })) as unknown as typeof fetch,
  )
}

function show(calls?: number) {
  return render(
    <MemoryRouter initialEntries={['/services/checkout?range=1h']}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Instances service="checkout" refreshMs={0} calls={calls} />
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
    show(10_500)

    await waitFor(() =>
      expect(screen.getByText('No instance reported itself in this window')).toBeInTheDocument(),
    )
    // The fact, from the service's own count, and the one attribute that
    // fixes it. Not "most SDKs set it": the Node, Python and Go SDKs do not
    // (prod: webshop and billing-api, thousands of calls, no instance).
    expect(screen.getByText(/None of the 10.5k requests in this window carried service.instance.id/)).toBeInTheDocument()
    expect(screen.getByText(/OTEL_RESOURCE_ATTRIBUTES=service.instance.id=/)).toBeInTheDocument()
    expect(screen.queryByText(/most SDKs|usually/)).not.toBeInTheDocument()
  })

  it('says a quiet service took no requests, not that its spans lack an id', async () => {
    stub({ instances: [] })
    show(0)

    await waitFor(() => expect(screen.getByText('The service took no requests in this window.')).toBeInTheDocument())
    expect(screen.queryByText(/service.instance.id/)).not.toBeInTheDocument()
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

  it('says which process is leaking, from its heap floor', async () => {
    const floors = Array.from({ length: 10 }, (_, i) => ({ timestamp: new Date(Date.now() - (10 - i) * 360e3).toISOString(), bytes: 2e8 + i * 4e6 }))
    stub(
      { instances: [instance({ id: 'checkout-leaky' }), instance({ id: 'checkout-calm' })] },
      [
        { instance: 'checkout-leaky', metric: 'jvm.memory.used', floors, verdict: 'leak', slope_bytes_per_hour: 4e7, growth: 0.18, fit: 0.97 },
        { instance: 'checkout-calm', metric: 'jvm.memory.used', floors, verdict: 'stable', slope_bytes_per_hour: 0, growth: 0, fit: 1 },
      ],
    )
    show()
    expect(await screen.findByText('Leaking')).toBeInTheDocument()
    expect(screen.getByText('Leaking').closest('tr')).toHaveTextContent('checkout-leaky')
    expect(screen.getByText('Stable').closest('tr')).toHaveTextContent('checkout-calm')
  })

  // prod edgeproof-bot: the floor fell from 243 to 172 MiB, and the tooltip
  // said "the floor rose —, 2.07 MiB an hour": a negative change printed as a
  // dash, the slope's sign dropped. And a date the limit "would be reached"
  // is a forecast; the cell says where the floor stands against the limit.
  it('states the floor it measured, falling or rising, and no forecast', async () => {
    const at = (i: number) => new Date(Date.now() - (10 - i) * 360e3).toISOString()
    const falling = Array.from({ length: 10 }, (_, i) => ({ timestamp: at(i), bytes: (243 - i * 7.9) * 1024 ** 2 }))
    stub({ instances: [instance({ id: 'bot' })] }, [
      {
        instance: 'bot', metric: 'process.memory.usage', floors: falling, verdict: 'stable',
        slope_bytes_per_hour: -2.07 * 1024 ** 2, growth: -0.29, fit: 0.49,
        limit_bytes: 512 * 1024 ** 2,
      },
    ])
    show()
    const cell = (await screen.findByText('Stable')).closest('td')!
    expect(cell.title).toBe('Floor 243 MiB → 172 MiB over the window (−29%), −2.07 MiB an hour (fit 0.49) · limit 512 MiB, the floor is 34% of it')
  })

  it('marks a process that stopped reporting before the window ended', async () => {
    // A restart leaves the old container in the list until it ages out of the
    // window; without the mark it reads like a live, idle replica.
    stub({
      instances: [
        instance({ id: 'orders-new' }),
        instance({ id: 'orders-old', last_seen: new Date(Date.now() - 20 * 60_000).toISOString() }),
      ],
    })

    show()

    const old = (await screen.findByText('orders-old')).closest('tr')!
    expect(old).toHaveClass('instances-stopped')
    expect(old).toHaveTextContent('stopped')
    expect(screen.getByText('orders-new').closest('tr')).not.toHaveClass('instances-stopped')
  })
})
