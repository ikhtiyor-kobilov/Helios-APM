import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'

import { App } from '../App'

/*
 * The transaction page's breakdown, read out: the place that holds most of
 * the time, which side it is on and what to do. The numbers are production's,
 * edgeproof-robot demo.pass on 2026-11-27.
 */

const latency = { p50_ns: 317_000_000, p95_ns: 736_000_000, p99_ns: 985_000_000 }
const tx = { service: 'edgeproof-robot', name: 'demo.pass', calls: 17000, errors: 0, error_rate: 0, calls_per_sec: 0.2, latency }

function detailWith(hotspots: unknown[]) {
  return {
    service: tx.service,
    name: tx.name,
    range: { from: '', to: '' },
    sampled: 200,
    hotspots,
    snapshots: [],
    flow: [],
    errors: [],
  }
}

const hot = (over: Record<string, unknown>) => ({
  service: 'edgeproof-robot',
  operation: 'demo.strategy',
  kind: 'internal',
  calls: 5000,
  per_transaction: 1,
  errors: 0,
  self_ns: 0,
  avg_ns: 249_000_000,
  share: 0.69,
  ...over,
})

function stubApi(detail: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      let body: unknown = { range: { from: '', to: '' }, services: [] }
      if (url.startsWith('/api/v1/transactions/detail')) body = detail
      else if (url.startsWith('/api/v1/transactions/series')) body = { range: { from: '', to: '' }, step: '15m', points: [] }
      else if (url.startsWith('/api/v1/transactions/methods')) body = { methods: [] }
      else if (url.startsWith('/api/v1/transactions?')) body = { range: { from: '', to: '' }, transactions: [tx] }
      else if (url.startsWith('/api/v1/health')) body = { status: 'ok', version: 'test' }
      return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }),
  )
}

function renderFlow() {
  return render(
    <MemoryRouter initialEntries={['/transactions/view?service=edgeproof-robot&name=demo.pass&range=24h&tab=flow']}>
      <App />
    </MemoryRouter>,
  )
}

afterEach(() => vi.unstubAllGlobals())

beforeAll(async () => {
  await import('./TransactionView')
})

describe('where the time of a transaction goes, read out', () => {
  it('names a call repeated within each transaction, and opens the snapshots', async () => {
    stubApi(detailWith([hot({ per_transaction: 25 }), hot({ operation: 'demo.pass', share: 0.31 })]))
    const user = userEvent.setup()
    renderFlow()

    const note = await screen.findByRole('note')
    expect(note).toHaveTextContent('demo.strategy (edgeproof-robot) runs 25 times in each transaction and holds 69% of its time.')
    expect(note).toHaveTextContent(/Do it once per transaction/)

    await user.click(within(note).getByRole('link', { name: 'Transaction snapshots' }))
    expect(await screen.findByRole('tab', { name: /Transaction snapshots/, selected: true })).toBeInTheDocument()
  })

  it('names the other side a call waited on, and links to it', async () => {
    stubApi(detailWith([hot({ kind: 'client', backend: 'postgresql', operation: 'SELECT orders' })]))
    renderFlow()

    const note = await screen.findByRole('note')
    expect(note).toHaveTextContent('69% of the time is spent waiting on postgresql: SELECT orders.')
    expect(within(note).getByRole('link', { name: 'Open postgresql' }).getAttribute('href')).toMatch(/^\/databases\?.*backend=postgresql/)
  })

  it('says nothing when no place holds most of the time', async () => {
    stubApi(detailWith([hot({ share: 0.35 }), hot({ operation: 'b', share: 0.33 })]))
    renderFlow()

    expect(await screen.findByText('b')).toBeInTheDocument()
    expect(screen.queryByRole('note')).toBeNull()
  })
})
