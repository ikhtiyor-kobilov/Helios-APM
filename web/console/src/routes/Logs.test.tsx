import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { QueryProvider } from '../state/query'
import { Logs } from './Logs'
import { pickOption } from '../test/select'

/*
 * The log page, through what it is for: filtering a window down to the lines
 * that matter, and getting from a pattern to the lines that took its shape.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let urls: string[]

function stub(handlers: { match: string; body: unknown }[]) {
  urls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      urls.push(url)
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
          permissions: ['telemetry:read'],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      for (const handler of handlers) {
        if (url.includes(handler.match)) return jsonResponse(200, handler.body)
      }
      return jsonResponse(200, {})
    }),
  )
}

function line(body: string, level = 'info', hash = '1234567890123456789') {
  return {
    timestamp: '2026-09-04T10:00:00Z',
    observed: '2026-09-04T10:00:00Z',
    trace_id: 'a'.repeat(32),
    span_id: 'b'.repeat(16),
    severity: level === 'error' ? 17 : 9,
    level,
    severity_text: level.toUpperCase(),
    service: 'checkout',
    environment: 'production',
    scope: 'app/logger',
    body,
    pattern_hash: hash,
    attributes: { pod: 'checkout-7' },
  }
}

function renderLogs() {
  return render(
    <MemoryRouter initialEntries={['/logs']}>
      <AuthProvider>
        <QueryProvider>
          <Logs />
        </QueryProvider>
      </AuthProvider>
    </MemoryRouter>,
  )
}

describe('Logs', () => {
  beforeEach(() => {
    stub([
      { match: '/logs/volume', body: { range: {}, step_seconds: 60, points: [] } },
      {
        match: '/logs/root-cause',
        body: {
          verdict: { kind: 'span', service: 'payments', operation: 'charge', message: 'card declined', confidence: 'high' },
          chain: [
            { span_id: '1', service: 'checkout', operation: 'POST /pay', kind: 'server', start: '', duration_ns: 1e6 },
            { span_id: '2', service: 'payments', operation: 'charge', kind: 'server', start: '', duration_ns: 1e6, exception: 'card declined' },
          ],
          missing: { code: 'no stack trace or code location on the line or its trace' },
        },
      },
      { match: '/logs/patterns', body: { range: {}, patterns: [] } },
      { match: '/logs?', body: { range: {}, lines: [line('payment 42 declined', 'error')] } },
      { match: '/services', body: { range: {}, services: [{ name: 'checkout' }] } },
    ])
  })

  afterEach(() => vi.unstubAllGlobals())

  it('shows the lines the window holds', async () => {
    renderLogs()

    expect(await screen.findByText('payment 42 declined')).toBeInTheDocument()
  })

  it('sends the level filter as a band, so warn3 still matches', async () => {
    renderLogs()
    await screen.findByText('payment 42 declined')

    await pickOption('Level', 'warn and above')

    await waitFor(() => {
      expect(urls.some((url) => url.includes('level=warn'))).toBe(true)
    })
  })

  it('keeps the pattern filter in the URL so a search can be shared', async () => {
    renderLogs()
    await screen.findByText('payment 42 declined')

    await userEvent.click(screen.getByText('payment 42 declined'))
    await userEvent.click(await screen.findByText('Show every line of this shape'))

    await waitFor(() => {
      expect(urls.some((url) => url.includes('pattern=1234567890123456789'))).toBe(true)
    })
  })

  it('offers the two views of one window', async () => {
    renderLogs()

    expect(await screen.findByRole('tab', { name: 'Stream' })).toBeInTheDocument()
    expect(screen.getByRole('tab', { name: 'Patterns' })).toBeInTheDocument()
  })

  /*
   * "Service" and "Level" beside it are wrapped in a `<label>` and are named.
   * The substring box is not — it is wrapped in a `<form>`, so Enter submits —
   * and its "Contains" was a bare `<span>` pointing at nothing. It sat in the
   * same filter row looking identical and was the only one of the three a
   * screen reader could not announce.
   */
  it('names the search box, like the two filters beside it', async () => {
    renderLogs()
    await screen.findByText('payment 42 declined')

    const search = screen.getByLabelText('Search')
    await userEvent.type(search, 'declined{Enter}')

    await waitFor(() => expect(urls.some((url) => url.includes('query=declined'))).toBe(true))
  })

  // The box is a search language: the API parses it, so the console sends it
  // whole rather than splitting it into parameters of its own.
  it('sends a typed search to the API as one query', async () => {
    renderLogs()
    await screen.findByText('payment 42 declined')

    await userEvent.type(screen.getByLabelText('Search'), 'service:checkout -healthcheck{Enter}')

    await waitFor(() =>
      expect(urls.some((url) => url.includes(`query=${encodeURIComponent('service:checkout -healthcheck').replace(/%20/g, '+')}`))).toBe(true),
    )
  })

  it('picks lines and asks where the first one started', async () => {
    renderLogs()
    await screen.findByText('payment 42 declined')

    await userEvent.click(screen.getByRole('checkbox', { name: 'Select this line' }))
    expect(screen.getByText('1 selected')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Find root cause' }))

    expect(await screen.findByText('The failure started in payments › charge')).toBeInTheDocument()
    expect(urls.some((url) => url.includes('/logs/root-cause'))).toBe(true)
    expect(screen.getByText('no stack trace or code location on the line or its trace')).toBeInTheDocument()
  })

  it('shows the root cause by the error as recorded, not a sentence about it', async () => {
    stub([
      {
        match: '/logs/root-cause',
        body: {
          verdict: {
            kind: 'unknown', service: 'billing-web', confidence: 'low',
            message: 'connect ECONNREFUSED 10.0.3.9:4000',
            plain: { key: 'say.failure.refused', args: { target: '10.0.3.9:4000' } },
          },
        },
      },
      { match: '/logs/volume', body: { range: {}, step_seconds: 60, points: [] } },
      { match: '/logs/patterns', body: { range: {}, patterns: [] } },
      { match: '/logs?', body: { range: {}, lines: [line('api report failed: connect ECONNREFUSED 10.0.3.9:4000', 'error')] } },
      { match: '/services', body: { range: {}, services: [{ name: 'checkout' }] } },
    ])
    renderLogs()
    await screen.findByText('api report failed: connect ECONNREFUSED 10.0.3.9:4000')
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select this line' }))
    await userEvent.click(screen.getByRole('button', { name: 'Find root cause' }))

    expect(await screen.findByText('connect ECONNREFUSED 10.0.3.9:4000', { selector: '.lrc-message' })).toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/refused the connection/)
  })

  it('filters by an attribute value, in the URL, and lets it go again', async () => {
    renderLogs()
    await screen.findByText('payment 42 declined')

    await userEvent.click(screen.getByText('payment 42 declined'))
    await userEvent.click(await screen.findByRole('button', { name: 'checkout-7' }))

    await waitFor(() => {
      expect(urls.some((url) => url.includes('/logs?') && url.includes('attr=pod%3Dcheckout-7'))).toBe(true)
    })
    await userEvent.click(screen.getByRole('button', { name: 'Remove filter: pod = checkout-7' }))
    await waitFor(() => {
      expect(urls.filter((url) => url.includes('/logs?')).at(-1)).not.toContain('attr=')
    })
  })

  it('narrows the pattern list to shapes that are new, and says so in the URL', async () => {
    renderLogs()
    await screen.findByText('payment 42 declined')

    await userEvent.click(screen.getByRole('tab', { name: 'Patterns' }))
    await userEvent.click(await screen.findByRole('button', { name: 'Only new' }))

    await waitFor(() => {
      expect(urls.some((url) => url.includes('/logs/patterns') && url.includes('new=true'))).toBe(true)
    })
  })
})

describe('Logs live tail', () => {
  class FakeSource {
    static all: FakeSource[] = []
    listeners = new Map<string, ((event: MessageEvent) => void)[]>()
    constructor(public url: string) {
      FakeSource.all.push(this)
    }
    addEventListener(name: string, fn: (event: MessageEvent) => void) {
      this.listeners.set(name, [...(this.listeners.get(name) ?? []), fn])
    }
    removeEventListener() {}
    close() {}
    emit(name: string, data: unknown) {
      for (const fn of this.listeners.get(name) ?? []) fn({ data: JSON.stringify(data) } as MessageEvent)
    }
  }

  afterEach(() => {
    FakeSource.all = []
    vi.unstubAllGlobals()
  })

  it('pauses: holds the lines shown, counts what arrives, and shows it on resume', async () => {
    stub([
      { match: '/logs/volume', body: { range: {}, step_seconds: 60, points: [] } },
      { match: '/logs?', body: { range: {}, lines: [] } },
    ])
    vi.stubGlobal('EventSource', FakeSource)
    renderLogs()
    await userEvent.click(await screen.findByRole('checkbox', { name: 'Live tail' }))
    const tail = () => FakeSource.all.find((source) => source.url.includes('/logs/tail'))!
    await waitFor(() => expect(tail()).toBeDefined())

    act(() => tail().emit('logs', { lines: [{ ...line('first'), timestamp: '2026-09-04T10:00:01Z' }] }))
    expect(await screen.findByText('first')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Pause' }))
    act(() => tail().emit('logs', { lines: [{ ...line('second'), timestamp: '2026-09-04T10:00:02Z' }] }))
    expect(await screen.findByRole('button', { name: 'Resume (+1 new)' })).toBeInTheDocument()
    expect(screen.queryByText('second')).not.toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: 'Resume (+1 new)' }))
    expect(await screen.findByText('second')).toBeInTheDocument()
  })
})
