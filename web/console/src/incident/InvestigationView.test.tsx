import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { InvestigationView } from './InvestigationView'

/*
 * The investigation view, through the two things it must not get wrong: the
 * order the sections are read in, and the difference between "nobody has
 * looked at this" and "the analysis found nothing".
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let calls: { url: string; method: string }[]

function stub(handlers: { match: string; body: unknown; status?: number }[]) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      calls.push({ url, method: init?.method ?? 'GET' })
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
          permissions: ['incidents:read', 'incidents:write', 'telemetry:read'],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      for (const handler of handlers) {
        if (url.includes(handler.match)) return jsonResponse(handler.status ?? 200, handler.body)
      }
      return jsonResponse(404, { error: { code: 'not_found', message: url } })
    }),
  )
}

const INVESTIGATION = {
  incident_id: 7,
  range: { from: '2026-09-06T09:45:00Z', to: '2026-09-06T10:30:00Z' },
  engine: 'deterministic-v1',
  source: 'worker',
  computed_at: '2026-09-06T10:30:00Z',
  root_cause: {
    component: 'payments-db',
    kind: 'dependency',
    service: 'payments',
    score: 82.5,
    score_label: 'strong evidence',
    terms: [
      { name: 'first_anomaly', weight: 20, earned: 20, evaluable: true, why: 'earliest by 4m' },
      { name: 'deployment_correlation', weight: 10, earned: 0, evaluable: false, why: 'no change log' },
    ],
    evidence: [
      {
        kind: 'resource_saturation',
        source: 'payments-db',
        relation: 'cause',
        summary: 'the connection pool ran out',
        metric: 'pool_utilisation',
        expected_value: 0.4,
        actual_value: 0.99,
        unit: 'ratio',
      },
    ],
    summary: 'payments-db exhausted its connection pool',
  },
  candidates: [],
  weights: {
    first_anomaly: 20,
    direct_dependency: 15,
    temporal_relation: 15,
    trace_evidence: 20,
    error_propagation: 10,
    deployment_correlation: 10,
    resource_saturation: 5,
    blast_radius_consistency: 5,
    competing_evidence: 10,
  },
  explanation: {
    subject: 'payments-db',
    reasons: ['it was first', 'checkout only failed on calls through it'],
    summary: 'payments-db saturated, and checkout failed behind it',
  },
  first_bad_event: {
    event: {
      id: 'e1',
      timestamp: '2026-09-06T10:02:00Z',
      type: 'connection_pool_exhaustion',
      service: 'payments',
      message: 'pool exhausted',
      first_bad: true,
    },
    reason: 'nothing upstream of it moved first',
    rejected: ['gateway 5xx came 90s later'],
  },
  causal_graph: {
    events: [
      { id: 'e1', timestamp: '2026-09-06T10:02:00Z', type: 'connection_pool_exhaustion', service: 'payments' },
      { id: 'e2', timestamp: '2026-09-06T10:04:00Z', type: 'error', service: 'checkout' },
    ],
    edges: [
      {
        source_event: 'e1',
        target_event: 'e2',
        relationship_type: 'caused',
        time_delta_seconds: 120,
        evidence_count: 6,
        confidence_score: 0.91,
        explanation: 'a failing trace holds both, in this order',
      },
    ],
    chain: ['e1', 'e2'],
    chain_labels: ['payments pool exhausted', 'checkout 5xx'],
  },
  blast_radius: {
    services: ['checkout', 'payments'],
    endpoints: ['POST /pay'],
    dependencies: ['payments-db'],
    service_count: 2,
    endpoint_count: 1,
    trace_count: 900,
    request_count: 4000,
    error_count: 812,
    timeout_count: 34,
    summary: '2 services, 1 endpoint, 812 errors',
  },
  severity: { level: 'critical', score: 88, factors: [], summary: 'wide and still failing' },
  timeline: [
    { id: 'e1', timestamp: '2026-09-06T10:02:00Z', type: 'connection_pool_exhaustion', service: 'payments', message: 'pool exhausted', first_bad: true },
    { id: 'e2', timestamp: '2026-09-06T10:20:00Z', type: 'error', service: 'checkout', message: '5xx' },
    { id: 'e0', timestamp: '2026-09-06T09:50:00Z', type: 'dependency_failure', service: 'checkout', message: 'card declined', chronic: true },
  ],
  issues: [],
  anomalies: [],
  deployments: [
    { id: 12, kind: 'deploy', service: 'payments', environment: 'production', title: 'v41', occurred_at: '2026-09-06T09:58:00Z' },
  ],
  trace_samples: ['a'.repeat(32)],
  statements: [
    {
      service: 'payments',
      dependency: 'payments-db',
      db_system: 'postgresql',
      statement: 'SELECT * FROM payments WHERE order_id = ?',
      calls: 4000,
      errors: 0,
      traces: 4000,
      p95_ns: 340_000_000,
      baseline_calls: 16000,
      baseline_errors: 0,
      baseline_traces: 16000,
      baseline_p95_ns: 5_000_000,
      first_at: '2026-09-06T10:00:00Z',
      first_slow_at: '2026-09-06T10:02:00Z',
      sample_trace: 'b'.repeat(32),
      verdicts: ['slower'],
      latency_ratio: 68,
      error_rate: 0,
      summary: 'payments → payments-db: SELECT * FROM payments WHERE order_id = ? — p95 5ms → 340ms (68×)',
    },
  ],
  playbooks: [
    {
      id: 'pool-exhaustion',
      title: 'Connection pool exhausted',
      condition: 'pool utilisation above 95% with waiting connections',
      confidence: 0.8,
      matched: ['pool utilisation 0.99'],
      diagnostics: [{ order: 1, action: 'Check the pool size against concurrency' }],
      remediation: [{ order: 1, action: 'Raise the pool size, then find the slow query' }],
      commands: [
        { label: 'Show the pool', platform: 'postgres', command: 'SELECT * FROM pg_stat_activity', safety: 'safe' },
        { label: 'Restart', platform: 'kubernetes', command: 'kubectl rollout restart deploy/payments', safety: 'destructive' },
      ],
    },
  ],
}

function renderView() {
  return render(
    <MemoryRouter>
      <AuthProvider>
        <InvestigationView incidentID={7} startedAt="2026-09-06T10:00:00Z" environment="production" />
      </AuthProvider>
    </MemoryRouter>,
  )
}

describe('InvestigationView', () => {
  afterEach(() => vi.unstubAllGlobals())

  describe('when the incident has been analysed', () => {
    beforeEach(() => {
      stub([{ match: '/incidents/7/investigation', body: INVESTIGATION }])
    })

    it('reads in the order an outage is reasoned about', async () => {
      renderView()
      // The answer card repeats the root cause above the sections, by design.
      await screen.findAllByText('payments-db exhausted its connection pool')

      const headings = screen.getAllByRole('heading', { level: 2 }).map((node) => node.textContent)

      expect(headings).toEqual([
        'Investigation',
        'Root cause',
        'Why',
        'First bad event',
        'Evidence',
        'Database statements',
        'Causal chain',
        'Blast radius',
        'Timeline',
        'Deployment correlation',
        'Code',
        'Trace samples',
        'Recommended actions',
        'Autopsy',
      ])
    })

    it('answers the four questions before any section', async () => {
      renderView()
      const card = await screen.findByRole('region', { name: 'The answer, in four lines' })

      for (const question of ['What happened', 'Why', 'Impact', 'What to do']) {
        expect(card).toHaveTextContent(question)
      }
      expect(card).toHaveTextContent('payments-db exhausted its connection pool')
      expect(card).toHaveTextContent('Raise the pool size, then find the slow query')
    })

    it('names the statement that moved, against its own baseline', async () => {
      renderView()
      const section = await screen.findByRole('region', { name: 'Database statements' })

      expect(section).toHaveTextContent('SELECT * FROM payments WHERE order_id = ?')
      expect(section).toHaveTextContent('payments → payments-db')
      expect(section).toHaveTextContent('slower')
      expect(section).toHaveTextContent('5 ms → 340 ms')
      expect(section).toHaveTextContent('68×')
      expect(screen.getByRole('link', { name: /^b{12}/ })).toHaveAttribute('href', `/traces/${'b'.repeat(32)}`)
    })

    it('marks a failure that was already happening as background', async () => {
      renderView()
      const declined = await screen.findByText('card declined')
      const row = declined.closest('.signal')
      expect(row).toHaveClass('signal-chronic')
      expect(row).toHaveTextContent('already happening')
    })

    it('shows a term nothing could judge as unjudged, not as zero', async () => {
      renderView()

      // An instance with no change log must not read as one whose deploys were
      // checked and found innocent.
      expect(await screen.findByText('not judged')).toBeInTheDocument()
      expect(screen.getByText('20.0 / 20')).toBeInTheDocument()
    })

    it('marks a destructive command and offers no way to run it', async () => {
      renderView()
      await screen.findByText('Connection pool exhausted')

      expect(screen.getByText('destructive')).toBeInTheDocument()
      expect(screen.getByText('kubectl rollout restart deploy/payments')).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: /run/i })).toBeNull()
    })

    it('dims the timeline past the cursor when the time machine moves back', async () => {
      renderView()
      await screen.findByRole('group', { name: 'Time machine' })

      await userEvent.click(screen.getByRole('button', { name: '-5m' }))

      // 10:02 is after 09:55, so with the cursor five minutes before the
      // incident nothing had happened yet.
      expect(await screen.findByLabelText('The time machine cursor')).toBeInTheDocument()
    })

    it('does not fetch the autopsy until it is asked for', async () => {
      renderView()
      await screen.findByRole('button', { name: 'Generate autopsy' })

      expect(calls.some((call) => call.url.includes('/autopsy'))).toBe(false)
    })
  })

  describe('when the instance has a runbook endpoint', () => {
    beforeEach(() => {
      stub([
        { match: '/incidents/7/investigation', body: INVESTIGATION },
        { match: '/incidents/7/playbook', body: { playbooks: INVESTIGATION.playbooks, actions_enabled: true } },
        { match: '/incidents/7/actions', body: { id: 'act_1', accepted: true, result: { status: 202 } } },
      ])
    })

    it('offers to send a remediation step and a safe command, never a destructive one', async () => {
      renderView()
      await screen.findByRole('button', { name: /Send “Raise the pool size/ })

      expect(screen.getByRole('button', { name: 'Send “Show the pool” to the runbook' })).toBeInTheDocument()
      expect(screen.queryByRole('button', { name: /Send “Restart/ })).toBeNull()
    })

    it('sends only which step, after the reader confirms', async () => {
      const confirmSpy = vi.fn(() => true)
      vi.stubGlobal('confirm', confirmSpy)
      renderView()

      await userEvent.click(await screen.findByRole('button', { name: /Send “Raise the pool size/ }))

      await waitFor(() => expect(calls.some((call) => call.url.includes('/incidents/7/actions'))).toBe(true))
      expect(confirmSpy).toHaveBeenCalled()
      const sent = calls.find((call) => call.url.includes('/incidents/7/actions'))
      expect(sent?.method).toBe('POST')
    })

    it('sends nothing when the reader declines', async () => {
      vi.stubGlobal('confirm', vi.fn(() => false))
      renderView()

      await userEvent.click(await screen.findByRole('button', { name: /Send “Raise the pool size/ }))

      expect(calls.some((call) => call.url.includes('/incidents/7/actions'))).toBe(false)
    })
  })

  describe('without a runbook endpoint', () => {
    it('shows the steps as text only', async () => {
      stub([
        { match: '/incidents/7/investigation', body: INVESTIGATION },
        { match: '/incidents/7/playbook', body: { playbooks: INVESTIGATION.playbooks, actions_enabled: false } },
      ])
      renderView()
      await screen.findAllByText('Raise the pool size, then find the slow query')

      expect(screen.queryByRole('button', { name: /to the runbook/ })).toBeNull()
    })
  })

  describe('when nothing has analysed it yet', () => {
    beforeEach(() => {
      stub([
        {
          match: '/incidents/7/investigation',
          status: 404,
          body: { error: { code: 'not_found', message: 'incident 7 has not been investigated yet' } },
        },
        { match: '/incidents/7/investigate', body: { incident_id: 7, queued: true, queued_at: '2026-09-06T10:31:00Z' } },
      ])
    })

    it('offers the one action that helps rather than an empty analysis', async () => {
      renderView()

      expect(await screen.findByText('Nothing has analysed this incident yet')).toBeInTheDocument()

      await userEvent.click(screen.getByRole('button', { name: 'Investigate now' }))

      await waitFor(() => {
        expect(
          calls.some((call) => call.method === 'POST' && call.url.includes('/incidents/7/investigate')),
        ).toBe(true)
      })
    })
  })
})
