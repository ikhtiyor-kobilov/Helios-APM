import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'

import { I18nProvider } from '../i18n/I18nProvider'
import type { ChangeEvent } from '../lib/api'
import { DeployCompare } from './DeployCompare'

const deploy: ChangeEvent = { id: 9, kind: 'deploy', service: 'orders', environment: 'prod', version: 'v2', occurred_at: '2026-12-12T10:00:00Z' }

let asked: URL[]

function stub(silentBefore = false) {
  asked = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = new URL(String(input), 'http://h')
      asked.push(url)
      const after = url.searchParams.get('from') === '2026-12-12T10:00:00.000Z'
      if (silentBefore && !after && url.pathname.endsWith('/services/orders')) {
        return { ok: false, status: 404, statusText: '404', json: async () => ({ error: { code: 'not_found', message: 'not found' } }) } as Response
      }
      const body = url.pathname.endsWith('/metrics/red')
        ? { service: 'orders', range: { from: url.searchParams.get('from'), to: url.searchParams.get('to') }, step_seconds: 60, points: [] }
        : {
            name: 'orders',
            calls: 1800,
            errors: after ? 90 : 18,
            error_rate: after ? 0.05 : 0.01,
            calls_per_sec: after ? 1.51 : 0.917,
            latency: { p50_ns: 1e6, p95_ns: after ? 80e6 : 40e6, p99_ns: 1e8 },
          }
      return { ok: true, status: 200, json: async () => body } as Response
    }),
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe('DeployCompare', () => {
  it('reads the half hour before against the half hour after, in the deploy’s environment', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: new Date('2026-12-12T12:00:00Z') })
    stub()
    render(
      <I18nProvider initial="en">
        <DeployCompare change={deploy} />
      </I18nProvider>,
    )
    const p95 = (await screen.findByRole('rowheader', { name: 'p95' })).closest('tr')!
    expect(within(p95).getByText('40 ms')).toBeInTheDocument()
    expect(within(p95).getByText('80 ms')).toBeInTheDocument()
    expect(within(p95).getByText('+100%')).toHaveAttribute('data-verdict', 'bad')
    expect(screen.getByRole('columnheader', { name: '30 min after' })).toBeInTheDocument()
    expect(asked.every((url) => url.searchParams.get('env') === 'prod')).toBe(true)
  })

  // 2026-12-23: "55/min" stood beside "1.51/s", which reads as a fall.
  it('writes the two request rates in one unit', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: new Date('2026-12-12T12:00:00Z') })
    stub()
    render(
      <I18nProvider initial="en">
        <DeployCompare change={deploy} />
      </I18nProvider>,
    )
    const before = await screen.findByText('55/min')
    expect(within(before.closest('tr')!).getByText('91/min')).toBeInTheDocument()
  })

  it('reads a service that sent nothing before the deploy as no traffic, not as an error', async () => {
    vi.useFakeTimers({ toFake: ['Date'], now: new Date('2026-12-12T12:00:00Z') })
    stub(true)
    render(
      <I18nProvider initial="en">
        <DeployCompare change={deploy} />
      </I18nProvider>,
    )
    const p95 = (await screen.findByRole('rowheader', { name: 'p95' })).closest('tr')!
    expect(within(p95).getByText('—')).toBeInTheDocument()
    expect(within(p95).getByText('80 ms')).toBeInTheDocument()
    expect(screen.getByText(/sent nothing in the half hour before/)).toBeInTheDocument()
  })

  it('says it is too soon in the first five minutes, and asks nothing', () => {
    vi.useFakeTimers({ toFake: ['Date'], now: new Date('2026-12-12T10:02:00Z') })
    stub()
    render(
      <I18nProvider initial="en">
        <DeployCompare change={deploy} />
      </I18nProvider>,
    )
    expect(screen.getByText(/too soon to compare/)).toBeInTheDocument()
    expect(asked).toHaveLength(0)
  })
})
