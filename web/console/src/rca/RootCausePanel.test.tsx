import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { QueryProvider } from '../state/query'
import { RootCausePanel } from './RootCausePanel'
import { alignSeries } from './RootCausePanel'

/*
 * The panel makes a claim about cause, so what is tested here is that the
 * claim arrives with its evidence: the sentence, the four terms, the numbers
 * they came from, and an honest account of what was missing.
 */

function points(from: string, values: number[]) {
  const start = new Date(from).getTime()
  return values.map((value, index) => ({
    timestamp: new Date(start + index * 60_000).toISOString(),
    value,
  }))
}

const result = {
  symptom: { service: 'checkout', metric: 'latency_p99' },
  range: { from: '2026-09-02T14:00:00Z', to: '2026-09-02T15:00:00Z' },
  step_seconds: 60,
  change_point: {
    index: 30,
    timestamp: '2026-09-02T14:30:00Z',
    direction: 1,
    before: 120_000_000,
    after: 380_000_000,
    magnitude: 41.2,
  },
  symptom_series: points('2026-09-02T14:28:00Z', [120_000_000, 120_000_000, 380_000_000]),
  weights: { correlation: 0.3, contribution: 0.35, lead_time: 0.2, change_proximity: 0.15 },
  causes: [
    {
      kind: 'service',
      service: 'payment',
      hops: 1,
      score: 0.929,
      metric: 'latency_p99',
      summary: 'payment p99 latency rose from 40ms to 290ms at 14:29:00 UTC, 1m before checkout.',
      series: points('2026-09-02T14:28:00Z', [40_000_000, 290_000_000, 290_000_000]),
      evidence: {
        correlation: 0.94,
        contribution: 0.87,
        lead_seconds: 60,
        change_proximity_seconds: 23,
        sample_count: 60,
        change_point: {
          index: 29,
          timestamp: '2026-09-02T14:29:00Z',
          direction: 1,
          before: 40_000_000,
          after: 290_000_000,
          magnitude: 38,
        },
        before: 40_000_000,
        after: 290_000_000,
        delta: 250_000_000,
        components: {
          correlation: 0.282,
          contribution: 0.3045,
          lead_time: 0.2,
          change_proximity: 0.1425,
        },
      },
      change: {
        id: 1,
        kind: 'deploy',
        service: 'payment',
        environment: 'production',
        version: 'v2.4.1',
        author: 'release-bot',
        occurred_at: '2026-09-02T14:28:37Z',
      },
    },
    {
      kind: 'call',
      client: 'payment',
      server: 'postgres',
      hops: 2,
      score: 0.31,
      metric: 'latency_p99',
      summary: 'payment -> postgres p99 latency rose from 4ms to 240ms.',
      evidence: {
        correlation: 0.42,
        contribution: 0.2,
        lead_seconds: -30,
        sample_count: 60,
        before: 4_000_000,
        after: 240_000_000,
        delta: 236_000_000,
        components: { correlation: 0.126, contribution: 0.07, lead_time: 0.114, change_proximity: 0 },
      },
    },
  ],
  narrative:
    'checkout p99 latency rose from 120ms to 380ms at 14:30:00 UTC. Strongest evidence: payment (score 0.93).',
  notes: ['no change log is configured, so deploy proximity did not contribute to any score'],
}

function stubRCA(response: { status?: number; body: unknown } = { body: result }) {
  const requests: { url: string; body: string }[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      requests.push({ url: String(input), body: String(init?.body ?? '') })
      return new Response(JSON.stringify(response.body), {
        status: response.status ?? 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }),
  )
  return requests
}

function renderPanel() {
  return render(
    <MemoryRouter initialEntries={['/services/checkout?range=1h']}>
      <QueryProvider>
        <RootCausePanel service="checkout" />
      </QueryProvider>
    </MemoryRouter>,
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('the root cause panel', () => {
  it('asks the API about the window on screen', async () => {
    const requests = stubRCA()
    renderPanel()

    await waitFor(() => expect(requests.length).toBeGreaterThan(0))
    const request = requests[0]!
    expect(request.url).toBe('/api/v1/rca')

    const body = JSON.parse(request.body) as Record<string, unknown>
    expect(body.service).toBe('checkout')
    expect(body.metric).toBe('latency_p99')
    expect(typeof body.from).toBe('string')
    expect(typeof body.to).toBe('string')
  })

  it('leads with the sentence and the shift behind it', async () => {
    stubRCA()
    renderPanel()

    await waitFor(() => expect(screen.getByText(/Strongest evidence: payment/)).toBeInTheDocument())

    const shift = within(screen.getByRole('group', { name: 'The shift being explained' }))
    expect(shift.getByText('120 ms')).toBeInTheDocument()
    expect(shift.getByText('380 ms')).toBeInTheDocument()
    expect(shift.getByText('41.2σ')).toBeInTheDocument()
  })

  it('shows the arithmetic behind the top score', async () => {
    stubRCA()
    renderPanel()

    // The first cause opens expanded: an operator should not have to click to
    // see why the thing at the top is at the top.
    await waitFor(() => expect(screen.getByText('r = 0.94 over 60 buckets')).toBeInTheDocument())
    expect(screen.getByText('87% of the change')).toBeInTheDocument()
    expect(screen.getByText('1m earlier')).toBeInTheDocument()
    expect(screen.getByText('deploy payment@v2.4.1 23s away')).toBeInTheDocument()

    // The points add up to the score that was displayed.
    expect(screen.getByText('0.282')).toBeInTheDocument()
    expect(screen.getByText('0.929')).toBeInTheDocument()
  })

  it('names an uninstrumented dependency by the call that reaches it', async () => {
    stubRCA()
    renderPanel()

    await waitFor(() => expect(screen.getByText('payment → postgres')).toBeInTheDocument())
    expect(screen.getByText('call · 2 hops away')).toBeInTheDocument()
  })

  it('expands a lower-ranked candidate on demand', async () => {
    stubRCA()
    renderPanel()

    const user = userEvent.setup()
    const row = await screen.findByRole('button', { name: /payment → postgres/ })
    expect(row).toHaveAttribute('aria-expanded', 'false')

    await user.click(row)
    expect(row).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByText('no change logged nearby')).toBeInTheDocument()
  })

  it('repeats what the analysis could not do', async () => {
    stubRCA()
    renderPanel()

    await waitFor(() =>
      expect(
        screen.getByText(/no change log is configured, so deploy proximity did not contribute/),
      ).toBeInTheDocument(),
    )
  })

  it('says when nothing changed rather than ranking innocents', async () => {
    stubRCA({
      body: {
        ...result,
        change_point: undefined,
        causes: [],
        narrative: 'checkout latency_p99 did not change regime in this window: no cause to find.',
        notes: [],
      },
    })
    renderPanel()

    await waitFor(() => expect(screen.getByText('Nothing changed regime in this window')).toBeInTheDocument())
    // Said once, in the catalogue's words, not again in the server's English.
    expect(screen.queryByText(/no cause to find/)).not.toBeInTheDocument()
  })

  it('reports a server without an analyzer as a state, not an error', async () => {
    stubRCA({
      status: 503,
      body: { error: { code: 'unavailable', message: 'no analyzer configured' } },
    })
    renderPanel()

    await waitFor(() =>
      expect(screen.getByText('Root cause analysis is not available on this server')).toBeInTheDocument(),
    )
    expect(screen.queryByRole('button', { name: 'Try again' })).not.toBeInTheDocument()
  })

  it('reads too little data as an answer that says so, not a failed request', async () => {
    stubRCA({ body: { status: 'insufficient', symptom: { service: 'checkout', metric: 'latency_p99' }, causes: [] } })
    renderPanel()
    expect(await screen.findByText(/^Not enough of checkout in this window/)).toBeInTheDocument()
  })

  it('re-asks about another metric when one is chosen', async () => {
    const requests = stubRCA()
    renderPanel()

    await waitFor(() => expect(requests.length).toBeGreaterThan(0))
    const before = requests.length

    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: 'Errors' }))

    await waitFor(() => expect(requests.length).toBeGreaterThan(before))
    expect(JSON.parse(requests.at(-1)!.body).metric).toBe('error_rate')
  })

  it('keeps the evidence table readable to a screen reader', async () => {
    stubRCA()
    renderPanel()

    const table = await screen.findAllByRole('table')
    const rows = within(table[0]!).getAllByRole('row')
    // A header row, four terms and the total.
    expect(rows).toHaveLength(6)
  })

  /*
   * A 200 whose body is not an analysis.
   *
   * The panel used to read `result.symptom.metric` straight off the parsed
   * body, so a proxy that answered the POST with something else — an SSO
   * interstitial, a cached index.html, an older API — threw inside render and
   * took the whole service page with it, blank. The claim here is narrow: a
   * body that is not an analysis is a state, and the page around it survives.
   */
  it('treats a body that is not an analysis as nothing to analyse', async () => {
    stubRCA({ body: { range: { from: '', to: '' }, services: [] } })
    renderPanel()

    expect(await screen.findByText('Nothing to analyse yet')).toBeInTheDocument()
  })

  it('survives an analysis whose cause list is null', async () => {
    stubRCA({ body: { ...result, causes: null, symptom_series: null, notes: null } })
    renderPanel()

    await waitFor(() => expect(screen.getByText(/Strongest evidence: payment/)).toBeInTheDocument())
    expect(screen.getByText('No downstream candidate accounts for it')).toBeInTheDocument()
  })
})

describe('aligning two series', () => {
  it('pairs by timestamp and leaves a gap where a bucket is missing', () => {
    // The candidate went quiet for a minute. Drawing a zero there would invent
    // a measurement, on the one chart whose whole job is comparison.
    const symptom = points('2026-09-02T14:00:00Z', [1, 2, 3])
    // Written the way the API writes them, without milliseconds, to prove the
    // pairing is by instant and not by string.
    const candidate = [
      { timestamp: '2026-09-02T14:00:00Z', value: 10 },
      { timestamp: '2026-09-02T14:02:00Z', value: 30 },
    ]

    const aligned = alignSeries(symptom, candidate)
    expect(aligned.timestamps).toHaveLength(3)
    expect(aligned.candidate).toEqual([10, null, 30])
    expect(aligned.symptom).toEqual([1, 2, 3])
  })

  it('covers a candidate that starts after the symptom', () => {
    const aligned = alignSeries(points('2026-09-02T14:00:00Z', [1, 2]), [
      { timestamp: '2026-09-02T14:05:00Z', value: 9 },
    ])
    expect(aligned.timestamps).toHaveLength(3)
    expect(aligned.symptom).toEqual([1, 2, null])
    expect(aligned.candidate).toEqual([null, null, 9])
    // Sorted by time, so the chart draws them left to right.
    expect(aligned.timestamps).toEqual([...aligned.timestamps].sort())
  })
})
