import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'

import type { TraceSpan } from '../lib/api'
import { SpanCode } from './SpanCode'

/*
 * A span's source, through the two things it must not do: present a guess as
 * an answer, and put an empty heading under every uninstrumented span.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let requests: unknown[]

function stub(status: number, body: unknown) {
  requests = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.body) requests.push(JSON.parse(String(init.body)))
      return jsonResponse(status, body)
    }),
  )
}

function span(extra: Partial<TraceSpan> = {}): TraceSpan {
  return {
    span_id: 'a',
    parent_span_id: '',
    service: 'orders-api',
    service_version: 'v1',
    operation: 'POST /charge',
    kind: 'client',
    start: '2026-09-06T10:00:00Z',
    duration_ns: 1_000_000,
    status: 'error',
    ...extra,
  }
}

const RESULT = {
  repository: {
    id: 1,
    name: 'orders',
    provider: 'github',
    url: 'https://github.com/acme/orders',
    project_identifier: 'acme/orders',
    default_branch: 'main',
    local_path: '/srv/repos/orders',
    services: ['orders-api'],
    indexing_status: 'ready',
    indexed_commit: 'abc123',
  },
  locations: [
    {
      file: 'internal/pay/client.go',
      line: 184,
      function: 'Charge',
      confidence: 1,
      method: 'code_attributes',
      explanation: 'the span carried code.filepath and code.lineno',
    },
    {
      file: 'internal/pay/client.go',
      line: 0,
      function: 'Charge',
      confidence: 0.45,
      method: 'call_graph',
      explanation: 'reached from the route handler in two hops',
    },
  ],
  findings: [
    {
      id: 'f1',
      rule_id: 'RULE-001',
      rule: 'HTTP call without explicit timeout',
      severity: 'high',
      file: 'internal/pay/client.go',
      line: 184,
      evidence: 'http.Get(url)',
      explanation: '',
      recommendation: '',
    },
  ],
}

afterEach(() => vi.unstubAllGlobals())

describe('SpanCode', () => {
  it('ranks the candidates and says how each was reached', async () => {
    stub(200, RESULT)
    render(<SpanCode span={span({ attributes: { 'code.filepath': 'client.go', 'code.lineno': '184' } })} />)

    expect(await screen.findByText('internal/pay/client.go:184')).toBeInTheDocument()
    // A guess is labelled as a guess, with its confidence, rather than shown
    // beside an exact mapping as if it were one.
    expect(screen.getByText(/call_graph · 45% confidence/)).toBeInTheDocument()
    expect(screen.getByText(/HTTP call without explicit timeout/)).toBeInTheDocument()
  })

  it('reads the new spelling of the code attributes too', async () => {
    stub(200, RESULT)
    render(
      <SpanCode
        span={span({ attributes: { 'code.file.path': 'client.go', 'code.line.number': '184' } })}
      />,
    )
    await waitFor(() => expect(requests).toHaveLength(1))
    expect(requests[0]).toMatchObject({ code_file: 'client.go', code_line: 184 })
  })

  it('renders nothing, and asks nothing, for a span with nothing to go on', async () => {
    stub(200, RESULT)
    const { container } = render(<SpanCode span={span()} />)
    await waitFor(() => expect(container).toBeEmptyDOMElement())
    expect(requests).toHaveLength(0)
  })

  it('stays quiet when no repository is connected for the service', async () => {
    stub(404, { error: { code: 'not_found', message: 'no repository is connected' } })
    const { container } = render(
      <SpanCode span={span({ attributes: { 'code.filepath': 'client.go', 'code.lineno': '184' } })} />,
    )
    await waitFor(() => expect(container).toBeEmptyDOMElement())
  })
})
