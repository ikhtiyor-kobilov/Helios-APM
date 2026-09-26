import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Releases } from './Releases'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

function stub(body: Record<string, unknown>) {
  const fetchMock = vi.fn(async () => ({
    ok: true,
    status: 200,
    statusText: '200',
    json: async () => body,
  }))
  vi.stubGlobal('fetch', fetchMock as unknown as typeof fetch)
  return fetchMock
}

function show() {
  return render(
    <MemoryRouter initialEntries={['/services/checkout?range=24h']}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Releases service="checkout" refreshMs={0} />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const red = (calls: number, errors: number) => ({
  calls,
  errors,
  error_rate: calls ? errors / calls : 0,
  calls_per_sec: 1,
  latency: { p50_ns: 10e6, p95_ns: 40e6, p99_ns: 80e6 },
})

const release = (version: string, errors: number) => ({
  version,
  first_seen: new Date().toISOString(),
  last_seen: new Date().toISOString(),
  ...red(500, errors),
  operations: [{ name: 'POST /checkout', ...red(500, errors) }],
})

afterEach(() => vi.unstubAllGlobals())

describe('the releases panel', () => {
  it('says the newer build is worse and where', async () => {
    stub({
      releases: [release('v2.5.0', 40), release('v2.4.1', 1)],
      comparison: {
        base: 'v2.4.1',
        target: 'v2.5.0',
        verdict: 'regressed',
        operations: [
          {
            name: 'POST /checkout',
            base: red(500, 1),
            target: red(500, 40),
            verdict: 'regressed',
            reasons: ['failing 8.00% of calls, was 0.20%'],
          },
          { name: 'GET /new', target: red(100, 0), verdict: 'insufficient' },
        ],
      },
    })

    show()

    await waitFor(() => expect(screen.getAllByText('v2.5.0').length).toBeGreaterThan(0))
    expect(screen.getAllByText('Worse').length).toBe(2)
    expect(screen.getByText('failing 8.00% of calls, was 0.20%')).toBeInTheDocument()
    expect(screen.getByText('Only in the newer build')).toBeInTheDocument()
  })

  it('asks for the chosen pair when a side is changed', async () => {
    const fetchMock = stub({
      releases: [release('v3', 0), release('v2', 40), release('v1', 0)],
      comparison: { base: 'v2', target: 'v3', verdict: 'improved', operations: [] },
    })

    show()
    await userEvent.click(await screen.findByRole('combobox', { name: 'Before' }))
    await userEvent.click(await screen.findByRole('option', { name: /v1/ }))

    await waitFor(() => {
      const urls = fetchMock.mock.calls.map((call) => String((call as unknown[])[0]))
      expect(urls.some((url) => url.includes('base=v1') && url.includes('target=v3'))).toBe(true)
    })
  })

  it('says why there is nothing to compare with one build', async () => {
    stub({ releases: [release('v1', 0)], comparison: null })
    show()
    expect(await screen.findByText(/Only one build served calls/)).toBeInTheDocument()
  })
})
