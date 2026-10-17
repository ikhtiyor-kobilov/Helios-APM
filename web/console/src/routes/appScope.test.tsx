import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { App } from '../App'

/*
 * Which requests carry the selected application.
 *
 * The application narrows the lists of its own sections — that is the whole
 * point of picking one. It must not narrow anything else: a service page, an
 * event log or a dashboard opened while an application is selected asks about
 * what it names, and narrowing it would empty it for any service outside the
 * selection.
 */

const requests: string[] = []
const tails: string[] = []

function body(url: string): unknown {
  if (url.startsWith('/api/v1/health')) return { status: 'ok', version: 'test', pillars: { logs: true, metrics: true } }
  if (url.startsWith('/api/v1/applications'))
    return { range: { from: '', to: '' }, applications: [{ name: 'shop', services: ['checkout'] }], unassigned: [] }
  if (url.startsWith('/api/v1/alerts')) return { alerts: [] }
  if (url.startsWith('/api/v1/silences')) return { silences: [] }
  if (url.startsWith('/api/v1/slos')) return { slos: [] }
  if (url.startsWith('/api/v1/metrics/names')) return { names: ['http.server.duration'] }
  if (url.startsWith('/api/v1/metrics/series')) return { series: [] }
  if (url.startsWith('/api/v1/changes')) return { range: { from: '', to: '' }, changes: [] }
  if (url.startsWith('/api/v1/logs')) return { lines: [], range: { from: '', to: '' }, patterns: [], buckets: [] }
  if (url.startsWith('/api/v1/traces')) return { range: { from: '', to: '' }, traces: [] }
  return { range: { from: '', to: '' }, services: [] }
}

beforeEach(() => {
  requests.length = 0
  tails.length = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      requests.push(url)
      return new Response(JSON.stringify(body(url)), { status: 200, headers: { 'Content-Type': 'application/json' } })
    }),
  )
  vi.stubGlobal(
    'EventSource',
    class {
      constructor(url: string) {
        tails.push(url)
      }
      addEventListener() {}
      close() {}
    },
  )
})
afterEach(() => vi.unstubAllGlobals())

function open(path: string) {
  render(
    <MemoryRouter initialEntries={[path]}>
      <App />
    </MemoryRouter>,
  )
}

function asked(prefix: string): URL[] {
  return requests.filter((url) => url.startsWith(prefix)).map((url) => new URL(url, 'http://x'))
}

async function waitAsked(prefix: string): Promise<URL[]> {
  await vi.waitFor(() => expect(asked(prefix).length).toBeGreaterThan(0), { timeout: 5000 })
  return asked(prefix)
}

describe("an application's sections ask about the application", () => {
  it('narrows the alerts', async () => {
    open('/alerts?app=shop')
    expect((await waitAsked('/api/v1/alerts')).every((url) => url.searchParams.get('app') === 'shop')).toBe(true)
  })

  it('narrows the SLOs', async () => {
    open('/slos?app=shop')
    expect((await waitAsked('/api/v1/slos')).every((url) => url.searchParams.get('app') === 'shop')).toBe(true)
  })

  it('narrows the traces', async () => {
    open('/traces?app=shop')
    expect((await waitAsked('/api/v1/traces')).every((url) => url.searchParams.get('app') === 'shop')).toBe(true)
  })

  it("narrows the metric pickers, not only the chart", async () => {
    open('/metrics?app=shop')
    expect((await waitAsked('/api/v1/metrics/names')).every((url) => url.searchParams.get('app') === 'shop')).toBe(true)
  })

  it('narrows the live tail', async () => {
    open('/logs?app=shop')
    fireEvent.click(await screen.findByRole('checkbox', { name: /live/i }))
    await vi.waitFor(() => expect(tails.length).toBeGreaterThan(0), { timeout: 5000 })
    expect(new URL(tails.at(-1)!, 'http://x').searchParams.get('app')).toBe('shop')
  })
})

describe('everything else asks about what it names', () => {
  it('leaves a service page whole', async () => {
    open('/services/checkout?app=shop')
    const service = await waitAsked('/api/v1/services/checkout')
    expect(service.some((url) => url.searchParams.has('app'))).toBe(false)
  })

  it('leaves the event log whole', async () => {
    open('/events?app=shop')
    const changes = await waitAsked('/api/v1/changes')
    expect(changes.some((url) => url.searchParams.has('app'))).toBe(false)
  })
})

