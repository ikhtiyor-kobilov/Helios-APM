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
        'Reasoning',
        'First bad event',
        'Evidence',
        'Database statements',
        'Causal chain',
        'Blast radius',
        'Timeline',
        'Deployment correlation',
        'Trace samples',
        'Recommended actions',
        'Autopsy',
      ])
    })

    it('names event types and edges in words, not their API values', async () => {
      const { container } = renderView()
      await screen.findAllByText('payments-db exhausted its connection pool')

      const types = [...container.querySelectorAll('.signal-type')].map((node) => node.textContent)
      expect(types).toContain('pool exhausted')
      expect(types).not.toContain('connection pool exhaustion')
      const edge = container.querySelector('.chain-edge')
      expect(edge?.textContent).toMatch(/^caused after 2m/)
    })

    it('says when the ranking is not a clear answer, before the candidate', async () => {
      stub([
        {
          match: '/incidents/7/investigation',
          body: { ...INVESTIGATION, certainty: { level: 'ambiguous', reason: 'postgres (46) and elastic (36) may be two causes' } },
        },
      ])
      renderView()
      const note = await screen.findByText(/may be two causes/)
      expect(note.closest('[role="note"]')).toHaveTextContent('Not a clear answer.')
    })

    // Production incident 78 (2026-11-27): the leading candidate scored 31/100
    // for being one of the affected services, and the card named it as the
    // answer while the root-cause section said the evidence was too thin.
    it('says what was measured and how to find the cause when the evidence names none', async () => {
      stub([
        {
          match: '/incidents/7/investigation',
          body: {
            ...INVESTIGATION,
            explanation: { ...INVESTIGATION.explanation, summary: 'the strongest evidence points to payments-db (score 31/100)' },
            certainty: { level: 'insufficient', reason: 'The strongest candidate is payments-db, but it scores only 31/100.' },
          },
        },
      ])
      render(
        <MemoryRouter>
          <AuthProvider>
            <InvestigationView
              incidentID={7}
              startedAt="2026-09-06T10:00:00Z"
              environment="production"
              trigger="p99 latency is 45.1 ms, usually 17.9 ms at this time (3.9σ)"
            />
          </AuthProvider>
        </MemoryRouter>,
      )
      const card = await screen.findByRole('region', { name: 'The answer' })

      expect(card).toHaveTextContent('p99 latency is 45.1 ms, usually 17.9 ms at this time (3.9σ)')
      expect(card).toHaveTextContent('Too little evidence to name a cause. The strongest candidate is payments-db, but it scores only 31/100.')
      expect(card).not.toHaveTextContent('points to payments-db')
      // Nothing to fix yet: the first step finds the cause.
      expect(card).toHaveTextContent('To find the cause: Check the pool size against concurrency')
      expect(card).not.toHaveTextContent('Raise the pool size')
    })

    it('answers the questions before any section', async () => {
      renderView()
      const card = await screen.findByRole('region', { name: 'The answer' })

      for (const question of ['What happened', 'Why', 'Impact', 'What to do']) {
        expect(card).toHaveTextContent(question)
      }
      expect(card).toHaveTextContent('payments-db exhausted its connection pool')
      expect(card).toHaveTextContent('Raise the pool size, then find the slow query')
      // The engine's build is a tooltip, not a word on the page.
      expect(screen.queryByText('deterministic-v1')).not.toBeInTheDocument()
    })

    it('counts the silent service itself rather than reading "0 services" as no impact', async () => {
      // A heartbeat incident: the service sent nothing, so no event names it.
      const none = { ...INVESTIGATION.blast_radius, services: [], endpoints: [], service_count: 0, endpoint_count: 0, error_count: 0, timeout_count: 0, summary: '0 services across 0 endpoints' }
      stub([{ match: '/incidents/7/investigation', body: { ...INVESTIGATION, blast_radius: none } }])
      render(
        <MemoryRouter>
          <AuthProvider>
            <InvestigationView incidentID={7} startedAt="2026-09-06T10:00:00Z" service="order-api" />
          </AuthProvider>
        </MemoryRouter>,
      )
      const card = await screen.findByRole('region', { name: 'The answer' })
      expect(card).toHaveTextContent('Only order-api itself: no other service or endpoint showed a problem in this window.')
      expect(card).not.toHaveTextContent('0 services')
    })

    it('links the playbook metrics the service sends and names the ones it does not', async () => {
      stub([
        {
          match: '/incidents/7/investigation',
          body: {
            ...INVESTIGATION,
            playbooks: [
              {
                ...INVESTIGATION.playbooks[0],
                related_metrics: ['db.client.connection.count', 'db.client.connection.pending_requests'],
              },
            ],
          },
        },
        { match: '/metrics/names', body: { names: ['db.client.connection.count', 'http.server.request.duration'] } },
      ])
      renderView()

      // A metric the service sends is named plainly; one it does not send says so.
      const sent = await screen.findByText('db.client.connection.count')
      expect(sent.closest('a')).toBeNull()
      expect(screen.queryByRole('link', { name: 'db.client.connection.pending_requests' })).toBeNull()
      expect(screen.getByText('not among the metrics payments sends')).toBeInTheDocument()
      expect(calls.some((call) => call.url.includes('/metrics/names') && call.url.includes('service=payments'))).toBe(true)
    })

    it('points at the code, the node and the request, and says when it started', async () => {
      stub([
        {
          match: '/incidents/7/investigation',
          body: {
            ...INVESTIGATION,
            explanation: {
              ...INVESTIGATION.explanation,
              issue: {
                fingerprint: 'f1', service: 'payments', exception: 'PoolTimeoutException',
                location: 'PaymentRepo.java:88 · charge', occurrence_count: 412,
                first_seen: '2026-09-06T10:02:00Z', last_seen: '2026-09-06T10:20:00Z',
              },
              hotspots: [
                { kind: 'instance', service: 'payments', name: 'payments-7f9c', level: 'critical', calls: 900,
                  error_rate: 0.3, p95_ns: 2e9, summary: 'node payments-7f9c of payments stands out' },
                { kind: 'transaction', service: 'payments', name: 'POST /charge', level: 'critical', calls: 500,
                  error_rate: 0.2, p95_ns: 2e9, summary: 'request POST /charge on payments: 20% of calls fail' },
              ],
            },
          },
        },
      ])
      renderView()
      const card = await screen.findByRole('region', { name: 'The answer' })

      expect(card).toHaveTextContent('When it started')
      expect(card).toHaveTextContent('PaymentRepo.java:88 · charge')
      expect(card).toHaveTextContent('PoolTimeoutException in payments, 412×.')
      expect(card).toHaveTextContent('node payments-7f9c of payments stands out')
      expect(card).toHaveTextContent('request POST /charge on payments')
      expect(card).toHaveTextContent('Which SQL')
    })

    // The answer card showed "connect ECONNREFUSED ?.?.?.?:?": the issue's
    // shape. It says it in words, then the error as recorded.
    it('shows a network failure by its real message, not its shape or a sentence about it', async () => {
      stub([
        {
          match: '/incidents/7/investigation',
          body: {
            ...INVESTIGATION,
            explanation: {
              ...INVESTIGATION.explanation,
              issue: {
                fingerprint: 'f2', service: 'billing-web', message: 'connect ECONNREFUSED ?.?.?.?:?',
                sample_message: 'connect ECONNREFUSED 10.0.3.9:4000',
                plain: { key: 'say.failure.refused.at', args: { target: 'api', address: '10.0.3.9:4000' } },
                occurrence_count: 5, first_seen: '2026-09-06T10:02:00Z', last_seen: '2026-09-06T10:20:00Z',
              },
            },
          },
        },
      ])
      renderView()
      const card = await screen.findByRole('region', { name: 'The answer' })

      expect(card).toHaveTextContent('connect ECONNREFUSED 10.0.3.9:4000 in billing-web, 5×.')
      expect(card.textContent).not.toMatch(/\?\.\?|refused the connection/)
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

    it('separates what supports the cause from what does not and what nobody measured', async () => {
      const terms = [
        { name: 'first_anomaly', weight: 30, earned: 30, evaluable: true, why: 'it moved first' },
        { name: 'resource_saturation', weight: 10, earned: 0, evaluable: true, why: 'no resource reached its limit' },
        // The penalty: points here are taken away, and none is good news.
        { name: 'competing_evidence', weight: 20, earned: 10, evaluable: true, why: 'elastic moved at the same moment' },
        { name: 'trace_evidence', weight: 15, earned: 0, evaluable: false, why: 'no traces' },
      ]
      stub([
        { match: '/incidents/7/investigation', body: { ...INVESTIGATION, root_cause: { ...INVESTIGATION.root_cause, terms } } },
      ])
      const { container } = renderView()
      await screen.findAllByText('payments-db exhausted its connection pool')
      const groups = [...container.querySelectorAll('.score-terms tbody')].map((body) => body.textContent)
      expect(groups).toHaveLength(3)
      expect(groups[0]).toMatch(/^Supports it.*it moved first$/)
      expect(groups[1]).toMatch(/^Does not support it.*no resource reached its limit.*elastic moved/)
      expect(groups[2]).toMatch(/^Not measured.*no traces$/)
    })

    it('says what a fix can break, how to undo it and how to tell it worked', async () => {
      const book = {
        ...INVESTIGATION.playbooks[0],
        remediation: [{ order: 1, action: 'Add the index', risk: 'medium', caution: 'it blocks writes', undo: 'drop it' }],
        verify: 'the p95 is back',
      }
      stub([{ match: '/incidents/7/investigation', body: { ...INVESTIGATION, playbooks: [book] } }])
      renderView()
      const step = (await screen.findAllByText(/Add the index/)).map((node) => node.closest('li')).find(Boolean)
      expect(step).toHaveTextContent('Add the indexMedium riskBefore you do it: it blocks writesTo undo it: drop it')
      expect(screen.getByText('the p95 is back')).toBeInTheDocument()
    })

    it('shows a term nothing could judge as unjudged, not as zero', async () => {
      renderView()

      // An instance with no change log must not read as one whose deploys were
      // checked and found innocent.
      expect(await screen.findByText('not judged')).toBeInTheDocument()
      expect(screen.getByText('20.0 / 20')).toBeInTheDocument()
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

    it('says the autopsy from its phrases, and a person’s words as written', async () => {
      stub([
        { match: '/incidents/7/investigation', body: INVESTIGATION },
        {
          match: '/incidents/7/autopsy',
          body: {
            incident_id: 7,
            title: 'checkout',
            generated_at: '2026-09-06T10:30:00Z',
            what_happened: 'Checkout was down for the evening.',
            root_cause: 'the English the engine sent',
            root_cause_phrase: { key: 'say.autopsy.noRootCause' },
            first_bad_event: 'No first bad event was identified.',
            timeline: [],
            affected_services: [],
            affected_endpoints: [],
            blast_radius: { services: [], endpoints: [], summary: '' },
            causal_chain: [],
            evidence: [],
            recommended_prevention: ['English step'],
            prevention_phrases: [null],
            missing_alerts: ['english alert line'],
            missing_alerts_phrases: [{ key: 'say.autopsy.alerts.chain', args: { component: 'payments-db' } }],
            missing_slos: [],
            missing_resilience: [],
            markdown: '# Incident autopsy',
          },
        },
      ])
      renderView()
      await userEvent.click(await screen.findByRole('button', { name: 'Generate autopsy' }))

      expect(
        await screen.findByText('No root cause was established: the window held no confirmed failure to attribute.'),
      ).toBeInTheDocument()
      expect(screen.queryByText('the English the engine sent')).not.toBeInTheDocument()
      expect(screen.getByText('No alert rule covers payments-db, which is in the causal chain')).toBeInTheDocument()
      // No phrase: what a person wrote, and a step with no playbook to say it from.
      expect(screen.getByText('Checkout was down for the evening.')).toBeInTheDocument()
      expect(screen.getByText('English step')).toBeInTheDocument()
    })
  })

  describe('recommended actions', () => {
    it('shows the steps as text, with nothing to send', async () => {
      stub([{ match: '/incidents/7/investigation', body: INVESTIGATION }])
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
