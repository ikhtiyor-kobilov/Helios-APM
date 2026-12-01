import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'

import { App } from '../App'
import { en } from '../i18n/locales/en'

/*
 * The waterfall end to end: the trace the API returns, the tree the page
 * builds from it, and the panel a span opens. The layout arithmetic is unit
 * tested next to the code that does it; this is the test that fails when the
 * page stops fitting the API.
 */

const TRACE_ID = '4bf92f3577b34da6a3ce929d0e0e4736'

const spans = [
  {
    span_id: '0000000000000001',
    parent_span_id: '',
    service: 'edge-gateway',
    service_version: 'v1.4.0',
    operation: 'POST /checkout',
    kind: 'server',
    start: '2026-09-02T10:00:00.000000000Z',
    duration_ns: 240_000_000,
    status: 'ok',
    http_method: 'POST',
    http_route: '/checkout',
    http_status_code: 200,
  },
  {
    span_id: '0000000000000002',
    parent_span_id: '0000000000000001',
    service: 'payment',
    service_version: 'v2.0.1',
    operation: 'POST /charge',
    kind: 'client',
    start: '2026-09-02T10:00:00.040000000Z',
    duration_ns: 180_000_000,
    status: 'error',
    status_message: 'upstream timeout',
    attributes: { 'retry.count': '2' },
    failure: {
      type: 'TimeoutError',
      location: 'charge.ts:88 · charge',
      file: '/app/src/charge.ts',
      line: 88,
      problem: { operation: 'POST /charge', type: 'TimeoutError', message: 'upstream timeout' },
    },
  },
  {
    span_id: '0000000000000003',
    parent_span_id: '0000000000000002',
    service: 'payment',
    service_version: 'v2.0.1',
    operation: 'SELECT ledger',
    kind: 'client',
    start: '2026-09-02T10:00:00.060000000Z',
    duration_ns: 20_000_000,
    status: 'ok',
    db_system: 'postgresql',
    db_operation: 'SELECT',
    db_statement: 'SELECT * FROM ledger WHERE id = $1',
  },
]

const trace = {
  trace_id: TRACE_ID,
  start: '2026-09-02T10:00:00.000Z',
  end: '2026-09-02T10:00:00.240Z',
  duration_ns: 240_000_000,
  root_service: 'edge-gateway',
  root_operation: 'POST /checkout',
  span_count: spans.length,
  error_count: 1,
  services: ['edge-gateway', 'payment'],
  environment: 'production',
  spans,
}

function stubApi(traceResponse: { status?: number; body: unknown } = { body: trace }) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)

      if (url.startsWith('/api/v1/traces/')) {
        return new Response(JSON.stringify(traceResponse.body), {
          status: traceResponse.status ?? 200,
          headers: { 'Content-Type': 'application/json' },
        })
      }
      const body = url.startsWith('/api/v1/health')
        ? { status: 'ok', version: 'v2.4.1' }
        : { range: { from: '', to: '' }, services: [] }
      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }),
  )
}

function renderTrace() {
  return render(
    <MemoryRouter initialEntries={[`/traces/${TRACE_ID}`]}>
      <App />
    </MemoryRouter>,
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
})

/*
 * Pay for the lazy route before the assertions start.
 *
 * The console's routes are `lazy` imports, so a test that renders <App /> and
 * then waits for the page is also waiting for Vite to transform that module —
 * once per file, in the first test, inside a `waitFor` that is measuring
 * something else. On a loaded box that is seconds, and what fails is whichever
 * assertion happened to be first. It is the test environment's cost and not
 * the console's: a browser fetches a built chunk of a few kilobytes rather
 * than transforming TypeScript.
 */
beforeAll(async () => {
  await import('./TraceDetail')
})

describe('the trace waterfall', () => {
  it('lists every span, parents before the calls they made', async () => {
    stubApi()
    renderTrace()

    await waitFor(() => expect(screen.getByText('POST /charge')).toBeInTheDocument())

    const waterfall = screen.getByRole('list', { name: /^Spans/ })
    const rows = within(waterfall).getAllByRole('listitem')
    expect(rows.map((row) => within(row).getByText(/POST|SELECT/).textContent)).toEqual([
      'POST /checkout',
      'POST /charge',
      'SELECT ledger',
    ])
  })

  it('summarises the trace before any span is chosen', async () => {
    stubApi()
    renderTrace()

    // The duration appears twice: once as the headline, once on the root bar.
    await waitFor(() => expect(screen.getAllByText('240 ms').length).toBeGreaterThan(0))
    expect(screen.getByText('No span selected')).toBeInTheDocument()
    expect(screen.getByText('2 services')).toBeInTheDocument()
  })

  it('opens the span that was clicked, with its own time and its attributes', async () => {
    stubApi()
    const user = userEvent.setup()
    renderTrace()

    await waitFor(() => expect(screen.getByText('SELECT ledger')).toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: /SELECT ledger, 20 ms/ }))

    const detail = screen.getByRole('complementary')
    expect(within(detail).getByText('postgresql')).toBeInTheDocument()
    expect(detail.querySelector('.code-block pre')).toHaveTextContent('SELECT * FROM ledger WHERE id = $1')
  })

  it('reports the failure message on a failed span', async () => {
    stubApi()
    const user = userEvent.setup()
    renderTrace()

    await waitFor(() => expect(screen.getByText('POST /charge')).toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: /POST \/charge, 180 ms, failed/ }))

    expect(screen.getByText('upstream timeout')).toBeInTheDocument()
  })

  // A trace is one request; the errors page's card is every request that
  // failed this way, with why and what to do. The failed span opens it.
  it('names what failed and where, and opens the card with its cause and fix', async () => {
    stubApi()
    const user = userEvent.setup()
    renderTrace()

    await waitFor(() => expect(screen.getByText('POST /charge')).toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: /POST \/charge, 180 ms, failed/ }))

    const detail = screen.getByRole('complementary')
    expect(within(detail).getByText('TimeoutError')).toBeInTheDocument()
    expect(within(detail).getByText('charge.ts:88 · charge')).toBeInTheDocument()
    const card = new URL(within(detail).getByRole('link', { name: 'Cause and what to do' }).getAttribute('href')!, 'http://x')
    expect(card.pathname).toBe('/problem')
    expect(Object.fromEntries(card.searchParams)).toMatchObject({
      service: 'payment',
      operation: 'POST /charge',
      type: 'TimeoutError',
      message: 'upstream timeout',
      // The trace is older than the page's window: the card is read from it.
      range: 'abs',
    })
  })

  // Prod trace 2712563c: the span read "node:net:2083 · TCPConnectWrap.afterConnect
  // [as oncomplete]" under a sentence that already said what happened.
  it('says a network failure in words, and a runtime frame by its file and line', async () => {
    const refused = {
      ...trace,
      spans: trace.spans.map((span) =>
        span.span_id === '0000000000000002'
          ? {
              ...span,
              failure: {
                type: 'ECONNREFUSED',
                location: 'node:net:2083 · TCPConnectWrap.afterConnect [as oncomplete]',
                file: 'node:net',
                line: 2083,
                in_library: true,
                plain: { key: 'say.failure.refused.at', args: { target: 'api:4000', address: '10.0.3.9:4000' } },
                problem: { operation: 'GET', type: 'ECONNREFUSED', message: 'connect ECONNREFUSED ?.?.?.?:?' },
              },
            }
          : span,
      ),
    }
    stubApi({ body: refused })
    const user = userEvent.setup()
    renderTrace()

    await waitFor(() => expect(screen.getByText('POST /charge')).toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: /POST \/charge, 180 ms, failed/ }))

    const detail = screen.getByRole('complementary')
    expect(within(detail).getByText('api:4000 (10.0.3.9:4000) refused the connection: nothing was accepting connections on that port.')).toBeInTheDocument()
    expect(within(detail).getByText('node:net:2083')).toBeInTheDocument()
    expect(detail.textContent).not.toMatch(/TCPConnectWrap/)
  })

  // Prod: billing-web answered 503 with nothing on the span and logged why.
  // The errors page showed the line; the span panel said only "no line".
  it("shows a silent span's own log line, in words, or why there is none", async () => {
    const silent = (failure: Record<string, unknown>) => ({
      ...trace,
      spans: trace.spans.map((span) =>
        span.span_id === '0000000000000002'
          ? { ...span, failure: { problem: { operation: 'POST /charge', type: '', message: '' }, ...failure } }
          : span,
      ),
    })
    stubApi({
      body: silent({
        log_message: '[health] api report failed [TypeError: fetch failed] connect ECONNREFUSED 10.0.3.9:4000',
        plain: { key: 'say.failure.refused', args: { target: '10.0.3.9:4000' } },
      }),
    })
    const user = userEvent.setup()
    const { unmount } = renderTrace()

    await waitFor(() => expect(screen.getByText('POST /charge')).toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: /POST \/charge, 180 ms, failed/ }))
    const detail = screen.getByRole('complementary')
    expect(within(detail).getByText('10.0.3.9:4000 refused the connection: nothing was accepting connections on that port.')).toBeInTheDocument()
    expect(within(detail).getByText(/connect ECONNREFUSED 10\.0\.3\.9:4000/)).toBeInTheDocument()
    expect(within(detail).getByText('log')).toBeInTheDocument()
    unmount()

    stubApi({ body: silent({ logs: 'untraced' }) })
    renderTrace()
    await waitFor(() => expect(screen.getByText('POST /charge')).toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: /POST \/charge, 180 ms, failed/ }))
    expect(within(screen.getByRole('complementary')).getByText(en['failure.logs.untraced'] as string)).toBeInTheDocument()
  })

  it('has no failure section on a span that did not fail', async () => {
    stubApi()
    const user = userEvent.setup()
    renderTrace()

    await waitFor(() => expect(screen.getByText('SELECT ledger')).toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: /SELECT ledger, 20 ms/ }))

    expect(within(screen.getByRole('complementary')).queryByRole('link', { name: 'Cause and what to do' })).not.toBeInTheDocument()
  })

  it('hides the calls under a span that was collapsed', async () => {
    stubApi()
    const user = userEvent.setup()
    renderTrace()

    await waitFor(() => expect(screen.getByText('SELECT ledger')).toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: /Collapse POST \/charge/ }))

    expect(screen.queryByText('SELECT ledger')).not.toBeInTheDocument()
    expect(screen.getByText('POST /charge')).toBeInTheDocument()
  })

  it('explains a trace that has aged out rather than showing an error code', async () => {
    stubApi({ status: 404, body: { error: { code: 'not_found', message: 'trace not found' } } })
    renderTrace()

    await waitFor(() => expect(screen.getByText('No trace with that id')).toBeInTheDocument())
    expect(screen.getByText(/seven days/)).toBeInTheDocument()
  })
})

describe('a large or incomplete trace', () => {
  it('draws only the rows on screen, keeps the rest as space, and says what is missing', async () => {
    const many = Array.from({ length: 350 }, (_, i) => ({
      ...spans[2],
      span_id: `1${String(i).padStart(15, '0')}`,
      // The first one's parent was never stored.
      parent_span_id: i === 0 ? 'ffffffffffffffff' : spans[0].span_id,
      operation: `SELECT ${i}`,
    }))
    stubApi({ body: { ...trace, spans: [spans[0], ...many], span_count: 351 } })
    renderTrace()

    await screen.findByText('SELECT 1')
    const list = screen.getByRole('list', { name: /^Spans/ })
    const drawn = within(list).getAllByRole('listitem').length
    // The screen's worth and a margin, not all 351; the rest is padding of
    // the rows' height, so the page is as long as the whole trace.
    expect(drawn).toBeGreaterThan(0)
    expect(drawn).toBeLessThan(351)
    const padding = parseInt(list.style.paddingTop || '0', 10) + parseInt(list.style.paddingBottom || '0', 10)
    expect(padding).toBe((351 - drawn) * 26)
    expect(screen.getByRole('note')).toHaveTextContent('1 span arrived without its parent')
  })

  it('draws a span chosen by link even when it is far down a long trace', async () => {
    const many = Array.from({ length: 400 }, (_, i) => ({
      ...spans[2],
      span_id: `2${String(i).padStart(15, '0')}`,
      parent_span_id: spans[0].span_id,
      operation: `SELECT ${i}`,
    }))
    stubApi({ body: { ...trace, spans: [spans[0], ...many], span_count: 401 } })
    const scrolled: number[] = []
    // By, not to: the page scrolls in the shell's content column, so the move
    // is relative to wherever that column is. jsdom lays nothing out, so no
    // ancestor scrolls and the window is the one asked.
    window.scrollBy = ((options: ScrollToOptions) => scrolled.push(options.top ?? 0)) as typeof window.scrollBy
    render(
      <MemoryRouter initialEntries={[`/traces/${TRACE_ID}?span=${many[390]!.span_id}`]}>
        <App />
      </MemoryRouter>,
    )

    // The page is moved to the row rather than the row drawn out of place.
    await waitFor(() => expect(scrolled.length).toBeGreaterThan(0))
    expect(scrolled.at(-1)).toBeGreaterThan(390 * 26 - 1000)
  })
})

describe('a flow a queue cut in two', () => {
  const PRODUCER = '0af7651916cd43dd8448eb211c80319c'
  const CONSUMER = 'b7ad6b7169203331b7ad6b7169203331'

  it('links to the trace this one continues and to the traces that continue it', async () => {
    const linked = {
      ...trace,
      spans: spans.map((span, index) =>
        index === 0 ? { ...span, links: [{ trace_id: PRODUCER, span_id: '00000000000000b1' }] } : span,
      ),
      linked_from: [
        {
          trace_id: CONSUMER,
          span_id: '00000000000000c1',
          service: 'billing',
          operation: 'orders process',
          start: '2026-09-02T10:00:02.000Z',
          target_span_id: '0000000000000002',
        },
      ],
    }
    stubApi({ body: linked })
    renderTrace()

    const scope = (await screen.findByText('Connected traces')).closest('section')!
    const upstream = within(scope).getByRole('link', { name: /^0af7651916cd43dd/ })
    expect(upstream).toHaveAttribute('href', `/traces/${PRODUCER}?span=00000000000000b1`)
    const downstream = within(scope).getByRole('link', { name: 'billing › orders process' })
    expect(downstream).toHaveAttribute('href', `/traces/${CONSUMER}?span=00000000000000c1`)
    // The span that carries the link says so on its row.
    expect(screen.getByText('linked')).toBeInTheDocument()
  })

  it('says it could not look, rather than that nothing continues the trace', async () => {
    stubApi({ body: { ...trace, linked_from: [], linked_from_unavailable: true } })
    renderTrace()

    expect(await screen.findByText(/Could not look for the traces that continue this one/)).toBeInTheDocument()
  })

  it('draws nothing about links on a trace that has none', async () => {
    stubApi()
    renderTrace()

    await waitFor(() => expect(screen.getByText('POST /charge')).toBeInTheDocument())
    expect(screen.queryByText('Connected traces')).not.toBeInTheDocument()
  })
})

describe('the call graph tab', () => {
  const graph = {
    duration_ns: 240_000_000,
    spans: 3,
    nodes: 3,
    folded: 0,
    inferred: false,
    roots: [
      {
        span_id: '0000000000000001', name: 'POST /checkout', service: 'edge-gateway', kind: 'server',
        start_ns: 0, total_ns: 240_000_000, self_ns: 60_000_000, share: 0.25, count: 1, hot_path: true,
        children: [
          {
            span_id: '0000000000000002', name: 'POST /charge', service: 'payment', kind: 'client',
            start_ns: 40_000_000, total_ns: 180_000_000, self_ns: 160_000_000, share: 0.67, count: 1,
            hot_path: true, error: true,
            children: [
              {
                span_id: '0000000000000003', name: 'SELECT ledger', service: 'payment', kind: 'client',
                start_ns: 60_000_000, total_ns: 20_000_000, self_ns: 20_000_000, share: 0.08, count: 4,
                hot_path: true,
              },
            ],
          },
        ],
      },
    ],
    heaviest: [
      { span_id: '0000000000000002', name: 'POST /charge', service: 'payment', kind: 'client', count: 1,
        self_ns: 160_000_000, wall_ns: 160_000_000, share: 0.67 },
      // Seven checks at once: 70 ms between them, 10 ms of the trace.
      { span_id: '0000000000000004', name: 'pool check', service: 'payment', kind: 'internal', count: 7,
        self_ns: 70_000_000, wall_ns: 10_000_000, share: 0.04 },
    ],
    unexplained: [{ service: 'edge-gateway', span_id: '0000000000000001', self_ns: 60_000_000, share: 0.25 }],
  }

  it('is asked for when its tab opens, and opens along the hot path', async () => {
    const fetched: string[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        fetched.push(url)
        const body = url.includes('/callgraph')
          ? graph
          : url.startsWith('/api/v1/traces/')
            ? trace
            : url.startsWith('/api/v1/health')
              ? { status: 'ok', version: 'v2.4.1' }
              : { range: { from: '', to: '' }, services: [] }
        return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } })
      }),
    )
    renderTrace()
    await waitFor(() => expect(screen.getByText('POST /charge')).toBeInTheDocument())
    expect(fetched.some((url) => url.includes('/callgraph'))).toBe(false)

    await userEvent.click(screen.getByRole('tab', { name: 'Call graph' }))

    const table = await screen.findByRole('table')
    expect(within(table).getByText('SELECT ledger')).toBeInTheDocument()
    expect(within(table).getByText('×4')).toBeInTheDocument()
    expect(screen.getByText('Where the time went')).toBeInTheDocument()
    // Parallel calls say how much of the trace they held, beside their sum.
    expect(screen.getByText(/70 ms · 10 ms of wall time · 4/)).toBeInTheDocument()
    expect(screen.getByText(/160 ms · 67/)).toBeInTheDocument()
    expect(fetched.some((url) => url.includes(`/traces/${TRACE_ID}/callgraph`))).toBe(true)
  })
})
