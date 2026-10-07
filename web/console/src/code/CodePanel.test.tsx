import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

import { CodePanel } from './CodePanel'

/*
 * The code panel, through the three things it must not get wrong: the numbers
 * it shows are the ones the API measured, an unproven proof is still shown,
 * and the several ways of having nothing to show are told apart.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

function stub(status: number, body: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => jsonResponse(status, body)),
  )
}

const ANALYSIS = {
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
  service: 'orders-api',
  from: '2026-09-06T09:45:00Z',
  to: '2026-09-06T10:30:00Z',
  hotspots: [
    {
      file: 'internal/pay/client.go',
      line: 184,
      function: 'Charge',
      errors: 18392,
      executions: 81292,
      latency_ns: 900000000000,
      hotspot_score: 88,
      runtime_error_score: 36,
      latency_score: 20,
      frequency_score: 12,
      change_score: 20,
      grade: '🔥',
      explanation: '76% of the measured errors',
    },
  ],
  diagnoses: [
    {
      file: 'internal/pay/client.go',
      line: 184,
      function: 'Charge',
      confidence: 'high',
      score: 90,
      changed_in_deployment: true,
      summary: 'measured failures at a line with no timeout on it',
      evidence: ['runtime: 76% of the measured errors', 'static: RULE-001'],
      runtime: {
        file: 'internal/pay/client.go',
        line: 184,
        errors: 18392,
        executions: 81292,
        latency_ns: 900000000000,
        hotspot_score: 88,
        runtime_error_score: 36,
        latency_score: 20,
        frequency_score: 12,
        change_score: 20,
        grade: '🔥',
        explanation: '76% of the measured errors',
      },
      static: [
        {
          id: 'f1',
          rule_id: 'RULE-001',
          rule: 'HTTP call without explicit timeout',
          severity: 'high',
          file: 'internal/pay/client.go',
          line: 184,
          evidence: 'http.Get(url)',
          explanation: 'an unbounded call waits as long as the dependency does',
          recommendation: 'give the call a context with a deadline',
        },
      ],
    },
  ],
  proofs: [
    {
      file: 'internal/pay/client.go',
      line: 184,
      function: 'Charge',
      measurements: [
        { label: 'executions', value: 81292 },
        { label: 'timeout failures', value: 18392 },
        { label: 'dependency p99', value: 4100, unit: 'ms' },
      ],
      failure_rate: 22.6,
      conclusion: "the dependency's p99 of 4100ms exceeds the local timeout of 3000ms",
      proven: true,
    },
  ],
}

afterEach(() => vi.unstubAllGlobals())

describe('CodePanel', () => {
  it('shows the measured location, and its arithmetic when opened', async () => {
    stub(200, ANALYSIS)
    render(<CodePanel incidentID={7} />)

    expect(await screen.findByText('internal/pay/client.go:184')).toBeInTheDocument()
    // A line inside the deployment's diff is marked, because "it changed" is
    // the first question asked of any hot line.
    expect(screen.getByText('changed')).toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: /client\.go:184/ }))

    await waitFor(() =>
      expect(screen.getByText(/HTTP call without explicit timeout/)).toBeInTheDocument(),
    )
    expect(screen.getByText(/exceeds the local timeout/)).toBeInTheDocument()
    // The proof's own numbers are exact, because they are the evidence: an
    // abbreviated p99 is not an argument against a timeout.
    expect(screen.getByText('4,100 ms')).toBeInTheDocument()
    expect(screen.getByText(/81\.3k executions/)).toBeInTheDocument()
  })

  it('renders an unproven proof rather than hiding it', async () => {
    stub(200, {
      ...ANALYSIS,
      proofs: [
        {
          ...ANALYSIS.proofs[0],
          proven: false,
          conclusion: '0.4% of executions here failed, which is not enough on its own',
        },
      ],
    })
    render(<CodePanel incidentID={7} />)
    await userEvent.click(await screen.findByRole('button', { name: /client\.go:184/ }))

    expect(screen.getByText('Not proven')).toBeInTheDocument()
    expect(screen.getByText(/not enough on its own/)).toBeInTheDocument()
  })

  it('tells an unmapped service from an instance that cannot measure at all', async () => {
    stub(404, { error: { code: 'not_found', message: 'no repository is connected' } })
    const { unmount } = render(<CodePanel incidentID={7} />)
    expect(await screen.findByText(/No repository is connected/)).toBeInTheDocument()
    unmount()

    stub(503, { error: { code: 'unavailable', message: 'no telemetry store' } })
    render(<CodePanel incidentID={7} />)
    expect(await screen.findByText(/cannot measure code/)).toBeInTheDocument()
  })

  it('says so when a repository is indexed but nothing carried code attributes', async () => {
    stub(200, { ...ANALYSIS, hotspots: [], diagnoses: [], proofs: [] })
    render(<CodePanel incidentID={7} />)
    expect(await screen.findByText(/Nothing in this window mapped to a line/)).toBeInTheDocument()
  })
})
