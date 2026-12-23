import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { ProblemView } from './ProblemView'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * A WRONGTYPE problem: the read failed, a write elsewhere broke the key. With
 * the code connected the page names the line that wrote it.
 */

const calls: string[] = []

function stub(writers: unknown) {
  calls.length = 0
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      calls.push(url)
      let body: unknown = {}
      if (url.includes('/errors/cache-writers')) body = writers
      else if (url.includes('/errors/source')) body = { available: false, reason: 'not_configured' }
      else if (url.includes('/errors?')) body = { range: { from: '', to: '' }, errors: [wrongType] }
      return { ok: true, status: 200, statusText: '200', json: async () => body }
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

const wrongType = {
  service: 'orders',
  operation: 'HGETALL',
  kind: 'client',
  type: 'redis.exceptions.ResponseError',
  message: 'WRONGTYPE Operation against a key holding the wrong kind of value',
  advice: 'cache_wrong_type',
  location: 'app.py:48 · product',
  file: '/app/app.py',
  line: 48,
  occurrences: 12,
  first_seen: new Date().toISOString(),
  last_seen: new Date().toISOString(),
  sample_trace: 'abc123',
}

function show() {
  const search = new URLSearchParams({ service: 'orders', operation: 'HGETALL', type: wrongType.type, message: wrongType.message, range: '1h' })
  return render(
    <MemoryRouter initialEntries={[`/problem?${search.toString()}`]}>
      <I18nProvider initial="en">
        <QueryProvider>
          <ProblemView />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('a cache WRONGTYPE problem', () => {
  it('names the line in the code that wrote the key as another type', async () => {
    stub({
      writers: [{ command: 'SET', operation: 'POST /checkout', type: 'string', calls: 3999, last_seen: '' }],
      read_type: 'hash',
      code: {
        key: 'product:*',
        files: 4,
        writes: [{ path: 'orders/app.py', line: 106, command: 'SET', text: 'cache.set(f"product:{it[\'product\']}", "dirty")' }],
      },
    })
    show()

    expect(await screen.findByText('orders/app.py:106')).toBeInTheDocument()
    expect(screen.getByText('Lines in the code that write product:* as another type')).toBeInTheDocument()
    expect(screen.getByText(/Files searched in the code of this service: 4\./)).toBeInTheDocument()
    // The failing line goes with the request, so the API can read its key.
    const asked = new URL(calls.find((url) => url.includes('/errors/cache-writers'))!, 'http://x')
    expect(asked.searchParams.get('file')).toBe('/app/app.py')
    expect(asked.searchParams.get('line')).toBe('48')
    expect(asked.searchParams.get('read')).toBe('HGETALL')
  })

  it('says why the code was not searched when the key is in a variable', async () => {
    stub({ writers: [], read_type: 'hash', code: { reason: 'no_key', files: 0, writes: null } })
    show()

    expect(await screen.findByText(/passes its key through a variable/)).toBeInTheDocument()
  })

  it('says nothing more when the code is not connected: the code panel already does', async () => {
    stub({ writers: [], read_type: 'hash', code: { reason: 'not_configured', files: 0, writes: null } })
    show()

    expect(await screen.findByText(/no write of another type was seen/)).toBeInTheDocument()
    expect(screen.queryByText(/Lines in the code/)).toBeNull()
  })
})

/*
 * A card opened from a trace: the failure can be rarer than the hundred most
 * frequent rows of the window, and the trace's span can be a call the errors
 * page folded into its endpoint's row.
 */
describe('a card opened from one failed span', () => {
  it('asks for the service alone when the row is not in the window list, and finds the row the span was folded into', async () => {
    calls.length = 0
    const endpoint = { ...wrongType, operation: 'GET /product/{id}', kind: 'server', also_on: ['HGETALL'], advice: 'unknown' }
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        calls.push(url)
        let body: unknown = {}
        if (url.includes('/errors/source')) body = { available: false, reason: 'not_configured' }
        else if (url.includes('/errors?')) {
          const own = new URL(url, 'http://x').searchParams.get('service') === 'orders'
          body = { range: { from: '', to: '' }, errors: own ? [endpoint] : [] }
        }
        return { ok: true, status: 200, statusText: '200', json: async () => body }
      }) as unknown as typeof fetch,
    )
    show()

    expect(await screen.findByText('GET /product/{id}', { selector: 'code' })).toBeInTheDocument()
    expect(screen.queryByText(/not in the selected time range/)).toBeNull()
    const asked = calls.filter((url) => url.includes('/errors?')).map((url) => new URL(url, 'http://x').searchParams.get('service'))
    expect(asked).toEqual([null, 'orders'])
  })
})

/* A line number belongs to one release, and the branch may have moved on. */
describe('the code beside a failure', () => {
  const open = async (excerpt: object) => {
    calls.length = 0
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        calls.push(url)
        let body: unknown = {}
        if (url.includes('/errors/source')) body = { available: true, path: 'app.py', line: 2, start: 1, lines: ['a', 'b'], ...excerpt }
        else if (url.includes('/errors?')) body = { range: { from: '', to: '' }, errors: [{ ...wrongType, file: 'app.py', line: 2, service_version: '1.4.2' }] }
        return { ok: true, status: 200, statusText: '200', json: async () => body }
      }) as unknown as typeof fetch,
    )
    show()
    await screen.findByText('app.py', { selector: '.source-head code' })
  }

  it('asks for the release that failed and names it', async () => {
    await open({ ref: 'v1.4.2', release: true })
    expect(calls.find((url) => url.includes('/errors/source'))).toContain('version=1.4.2')
    expect(screen.getByText('code of the release that failed: v1.4.2')).toBeInTheDocument()
  })

  it('says so when nobody checked the code against the release', async () => {
    await open({ ref: 'main', release: false })
    expect(screen.getByText(/Not checked against the release that failed/)).toBeInTheDocument()
  })
})

/*
 * billing-web's fetch failed because the API refused the connection. The row
 * and its cause are keyed by shapes, `?` for every number; the card reads the
 * real messages, as the user asked "what are the question marks".
 */
describe('a card for a symptom of a failure further down', () => {
  it('names the cause and the failure by their real messages', async () => {
    const fetchFailed = {
      ...wrongType,
      service: 'orders',
      operation: 'HGETALL',
      type: 'TypeError',
      message: 'fetch failed ?',
      sample_message: 'fetch failed 7',
      advice: 'request_failed',
      caused_by: {
        service: 'orders',
        type: 'ECONNREFUSED',
        message: 'connect ECONNREFUSED ?.?.?.?:?',
        sample_message: 'connect ECONNREFUSED 10.0.3.9:4000',
        plain: { key: 'say.failure.refused.at', args: { target: 'api:4000', address: '10.0.3.9:4000' } },
        share: 0.67,
      },
    }
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        let body: unknown = {}
        if (url.includes('/errors/source')) body = { available: false, reason: 'not_configured' }
        else if (url.includes('/errors?')) body = { range: { from: '', to: '' }, errors: [fetchFailed] }
        return { ok: true, status: 200, statusText: '200', json: async () => body }
      }) as unknown as typeof fetch,
    )
    const search = new URLSearchParams({ service: 'orders', operation: 'HGETALL', type: 'TypeError', message: 'fetch failed ?', range: '1h' })
    render(
      <MemoryRouter initialEntries={[`/problem?${search.toString()}`]}>
        <I18nProvider initial="en">
          <QueryProvider>
            <ProblemView />
          </QueryProvider>
        </I18nProvider>
      </MemoryRouter>,
    )

    // The cause as its span recorded it, word for word: no sentence about it.
    expect(await screen.findByText('connect ECONNREFUSED 10.0.3.9:4000')).toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/refused the connection/)
    // The cause is a deeper span of this same service: not "start at orders",
    // which is this card.
    expect(screen.getByText('The cause of 67% of these was found in their traces:')).toBeInTheDocument()
    expect(screen.getByText('fetch failed 7')).toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/\?\.\?|failed \?/)
  })

  it('leads with the error as the service recorded it, and keeps the advice for that code', async () => {
    const refused = {
      ...wrongType,
      operation: 'GET',
      kind: 'client',
      type: 'ECONNREFUSED',
      message: 'connect ECONNREFUSED ?.?.?.?:?',
      sample_message: 'connect ECONNREFUSED 10.0.3.9:4000',
      plain: { key: 'say.failure.refused.at', args: { target: 'api:4000', address: '10.0.3.9:4000' } },
      advice: 'connection_refused',
      location: 'node:net:2083 · TCPConnectWrap.afterConnect [as oncomplete]',
      in_library: true,
      file: undefined,
      line: undefined,
    }
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        let body: unknown = {}
        if (url.includes('/errors?')) body = { range: { from: '', to: '' }, errors: [refused] }
        return { ok: true, status: 200, statusText: '200', json: async () => body }
      }) as unknown as typeof fetch,
    )
    const search = new URLSearchParams({ service: 'orders', operation: 'GET', type: 'ECONNREFUSED', message: refused.message, range: '1h' })
    render(
      <MemoryRouter initialEntries={[`/problem?${search.toString()}`]}>
        <I18nProvider initial="en">
          <QueryProvider>
            <ProblemView />
          </QueryProvider>
        </I18nProvider>
      </MemoryRouter>,
    )

    // Named by the exception's own type, its message word for word under it.
    expect(await screen.findByRole('heading', { name: 'ECONNREFUSED' })).toBeInTheDocument()
    expect(screen.getByText('connect ECONNREFUSED 10.0.3.9:4000')).toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/refused the connection|Evidence/)
    // A runtime's own frame: its file and line, not its internal function name.
    expect(screen.getByText('node:net:2083')).toBeInTheDocument()
    expect(screen.queryByText(/TCPConnectWrap/)).toBeNull()
    expect(document.body.textContent).not.toMatch(/\?\.\?/)
    // Why and what to do are the refused connection's own: a host that
    // answered with nothing on the port, not four things it might have been.
    expect(screen.getByText(/said nothing was listening on that port/)).toBeInTheDocument()
    expect(screen.getByText(/check that the process is running and listening on that port/)).toBeInTheDocument()
    expect(screen.queryByText(/a network rule is blocking it/)).toBeNull()
    expect(screen.queryByText(/Check for a network rule that changed/)).toBeNull()
  })
})

describe('a problem that has left the window', () => {
  it('keeps the page heading above the empty state', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        const body = url.includes('/errors?') ? { range: { from: '', to: '' }, errors: [] } : {}
        return { ok: true, status: 200, statusText: '200', json: async () => body }
      }) as unknown as typeof fetch,
    )
    show()

    expect(await screen.findByRole('heading', { level: 1, name: 'Problem' })).toBeInTheDocument()
  })
})
