import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../../auth/AuthProvider'
import { AlertRules } from './AlertRules'
import { Policies } from './Policies'
import { Synthetics } from './Synthetics'
import { Channels } from './Channels'
import { ToastProvider } from '../../ui/Toast'
import { ConfirmProvider } from '../../ui/Confirm'
import { optionLabels, pickOption } from '../../test/select'

/*
 * The two administration screens phase 12 adds, through what each is for: a
 * rule cannot fire without a channel, and a channel nobody tested is a channel
 * that fails during the first outage.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let calls: { url: string; method: string; body: unknown }[]

function stub(handlers: { match: string; method?: string; body: unknown; status?: number }[]) {
  calls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      const method = init?.method ?? 'GET'
      calls.push({ url, method, body: init?.body ? JSON.parse(String(init.body)) : undefined })
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'admin@example.com', display_name: 'admin', role: 'admin', kind: 'user' },
          permissions: ['alerts:read', 'alerts:write', 'channels:read', 'channels:write'],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      for (const handler of handlers) {
        if (url.includes(handler.match) && (!handler.method || handler.method === method)) {
          return jsonResponse(handler.status ?? 200, handler.body)
        }
      }
      return jsonResponse(404, { error: { code: 'not_found', message: url } })
    }),
  )
}

/* With the ToastProvider, because what these pages say after an action is a
   toast now: without it `useToast` is the silent fallback and a test would be
   asserting against a message the console never rendered. */
function renderPage(page: React.ReactNode) {
  return render(
    <MemoryRouter>
      <ToastProvider>
        <ConfirmProvider>
          <AuthProvider>{page}</AuthProvider>
        </ConfirmProvider>
      </ToastProvider>
    </MemoryRouter>,
  )
}

const telegram = {
  id: 5,
  name: 'oncall chat',
  kind: 'telegram',
  enabled: true,
  created_at: '2026-09-03T08:00:00Z',
  config: { bot_token: '•••••', chat_id: '-1001' },
}

beforeEach(() => {
  document.cookie = 'sirius_csrf=csrf-value'
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('alert rules', () => {
  it('offers every kind the evaluator can actually evaluate', async () => {
    stub([
      { match: '/alert-rules', method: 'GET', body: { rules: [] } },
      { match: '/channels', method: 'GET', body: { channels: [] } },
    ])

    renderPage(<AlertRules />)

    await screen.findByRole('combobox', { name: 'Rule kind' })
    expect(await optionLabels('Rule kind')).toEqual([
      'Health rule',
      'Threshold',
      'Baseline deviation',
      'Heartbeat',
      'Log match',
      'Synthetic',
    ])
  })

  it('builds a log rule from a search, a level, an attribute and a count', async () => {
    stub([
      { match: '/alert-rules', method: 'POST', body: { id: 9 } },
      { match: '/alert-rules', method: 'GET', body: { rules: [] } },
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
    ])

    const user = userEvent.setup()
    renderPage(<AlertRules />)

    await user.type(await screen.findByLabelText('Rule name'), 'oom')
    await pickOption('Rule kind', /^Log match/, user)
    await user.type(screen.getByLabelText('Service'), 'checkout')
    expect(screen.queryByRole('combobox', { name: 'Metric' })).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('Log text'), 'OutOfMemory')
    await pickOption('Log level', 'error and above', user)
    await user.type(screen.getByLabelText('Log attribute'), 'pod=checkout-7')
    await user.clear(screen.getByLabelText('Line count'))
    await user.type(screen.getByLabelText('Line count'), '3')
    await user.click(screen.getByRole('checkbox'))
    await user.click(screen.getByRole('button', { name: 'Add rule' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST' && call.url.includes('/alert-rules'))
      expect(post?.body).toMatchObject({
        kind: 'log_match',
        service: 'checkout',
        definition: { search: 'OutOfMemory', level: 'error', attributes: { pod: 'checkout-7' }, threshold: 3 },
      })
    })
  })

  it('builds a health rule from two levels of conditions, with no severity of its own', async () => {
    stub([
      { match: '/alert-rules', method: 'POST', body: { id: 12 } },
      { match: '/alert-rules', method: 'GET', body: { rules: [] } },
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
    ])

    const user = userEvent.setup()
    renderPage(<AlertRules />)

    await screen.findByRole('combobox', { name: 'Rule kind' })
    await pickOption('Rule kind', /^Health rule/, user)

    // The level is the severity, so there is no severity to choose.
    expect(screen.queryByRole('combobox', { name: 'Severity' })).not.toBeInTheDocument()
    expect(screen.getByRole('group', { name: 'Critical' })).toBeInTheDocument()

    // The warning level goes; the rule keeps only its critical criteria.
    const warning = screen.getByRole('group', { name: 'Warning' })
    await user.click(within(warning).getByRole('button', { name: 'Remove this level' }))

    await user.type(screen.getByLabelText('Rule name'), 'every tier')
    await user.click(screen.getByRole('checkbox', { name: /oncall chat/ }))
    await user.click(screen.getByRole('button', { name: 'Add rule' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST' && call.url.includes('/alert-rules'))
      expect(post?.body).toMatchObject({
        name: 'every tier',
        kind: 'health',
        service: '',
        definition: {
          scope: 'service',
          min_calls: 10,
          critical: { match: 'any', conditions: [{ metric: 'error_rate', comparator: '>', threshold: 0.1 }] },
        },
      })
      expect((post?.body as { definition: Record<string, unknown> }).definition.warning).toBeUndefined()
    })
  })

  it('applies a health rule to one database by name', async () => {
    stub([
      { match: '/alert-rules', method: 'POST', body: { id: 13 } },
      { match: '/alert-rules', method: 'GET', body: { rules: [] } },
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
    ])

    const user = userEvent.setup()
    renderPage(<AlertRules />)

    await screen.findByRole('combobox', { name: 'Rule kind' })
    await pickOption('Rule kind', /^Health rule/, user)
    await pickOption('Applies to', /^Databases/, user)

    // A database has no transactions to name.
    expect(screen.queryByLabelText('Transaction')).not.toBeInTheDocument()
    await user.type(screen.getByLabelText('Rule name'), 'orders db')
    await user.type(screen.getByLabelText('Database'), 'postgresql')
    await user.click(screen.getByRole('checkbox', { name: /oncall chat/ }))
    await user.click(screen.getByRole('button', { name: 'Add rule' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST' && call.url.includes('/alert-rules'))
      expect(post?.body).toMatchObject({
        name: 'orders db',
        kind: 'health',
        service: 'postgresql',
        definition: { scope: 'database' },
      })
    })
  })

  it('names every field on screen, grouped by the question it answers', async () => {
    stub([
      { match: '/alert-rules', method: 'GET', body: { rules: [] } },
      { match: '/channels', method: 'GET', body: { channels: [] } },
    ])
    renderPage(<AlertRules />)

    // A placeholder leaves once the field holds "300"; a label does not.
    const wait = await screen.findByLabelText('For seconds')
    expect(wait).not.toHaveAttribute('aria-label')
    expect(wait).toHaveAccessibleDescription(/How long the condition must hold/)
    for (const group of ['What to watch', 'When it fires', 'How long, and how loud']) {
      expect(screen.getByRole('group', { name: group })).toBeInTheDocument()
    }
  })

  it('sends the whole rule, with the channels it notifies', async () => {
    stub([
      { match: '/alert-rules', method: 'POST', body: { id: 9 } },
      { match: '/alert-rules', method: 'GET', body: { rules: [] } },
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
    ])

    const user = userEvent.setup()
    renderPage(<AlertRules />)

    await user.type(await screen.findByLabelText('Rule name'), 'checkout p99')
    await user.type(screen.getByLabelText('Service'), 'checkout')
    await user.clear(screen.getByLabelText(/^Threshold/))
    await user.type(screen.getByLabelText(/^Threshold/), '1500')
    await user.click(screen.getByRole('checkbox'))
    await user.click(screen.getByRole('button', { name: 'Add rule' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST' && call.url.includes('/alert-rules'))
      expect(post?.body).toMatchObject({
        name: 'checkout p99',
        kind: 'threshold',
        service: 'checkout',
        environment: 'production',
        for_seconds: 300,
        channel_ids: [5],
        // Typed as 1500 ms, stored as the nanoseconds the evaluator compares.
        definition: { metric: 'latency_p99', comparator: '>', threshold: 1.5e9 },
      })
    })
  })

  it('swaps the threshold field for a staleness one when the kind is a heartbeat', async () => {
    stub([
      { match: '/alert-rules', method: 'GET', body: { rules: [] } },
      { match: '/channels', method: 'GET', body: { channels: [] } },
    ])

    const user = userEvent.setup()
    renderPage(<AlertRules />)

    await screen.findByRole('combobox', { name: 'Rule kind' })
    await pickOption('Rule kind', /^Heartbeat/, user)

    // A heartbeat has no metric to compare: it fires on the absence of data.
    expect(screen.queryByLabelText(/^Threshold/)).not.toBeInTheDocument()
    expect(screen.getByLabelText('Stale after seconds')).toBeInTheDocument()
  })

  it('reads a rule back in the words it was written in', async () => {
    stub([
      {
        match: '/alert-rules',
        method: 'GET',
        body: {
          rules: [
            {
              id: 2,
              name: 'cart heartbeat',
              kind: 'heartbeat',
              service: 'cart',
              environment: 'production',
              severity: 'critical',
              enabled: false,
              for_seconds: 60,
              escalate_after_seconds: 600,
              definition: { stale_after_seconds: 120 },
              channel_ids: [5],
              escalation_channel_ids: [],
            },
          ],
        },
      },
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
    ])

    renderPage(<AlertRules />)

    expect(await screen.findByText('no data for 2m')).toBeInTheDocument()
    // Scoped to the table: the channel's name is also a checkbox label in the
    // form above it.
    expect(within(screen.getByRole('table')).getByText('oncall chat')).toBeInTheDocument()
    // Disabled, so the row offers to enable rather than to disable.
    expect(screen.getByRole('button', { name: 'Enable' })).toBeInTheDocument()
  })

  // The API reads a rule's origin but refuses it in a write (unknown field), so
  // a rule sent back as it was read could be neither switched off nor edited:
  // every automatic rule answered both with a 400.
  it('switches off and saves an automatic rule without sending back its origin', async () => {
    const rule = {
      id: 2, name: 'Error rate above 5%', kind: 'error_rate', service: 'cart', environment: 'production',
      severity: 'critical', enabled: true, for_seconds: 60, escalate_after_seconds: 0,
      definition: { threshold: 0.05 }, channel_ids: [], escalation_channel_ids: [], origin: 'automatic',
    }
    stub([
      { match: '/alert-rules/2', method: 'PUT', body: rule },
      { match: '/alert-rules', method: 'GET', body: { rules: [rule] } },
      { match: '/channels', method: 'GET', body: { channels: [] } },
    ])

    const user = userEvent.setup()
    renderPage(<AlertRules />)

    await user.click(await screen.findByRole('button', { name: 'Disable' }))
    await user.click(screen.getByRole('button', { name: 'Edit' }))
    await user.click(screen.getByRole('button', { name: /save/i }))

    await waitFor(() => expect(calls.filter((call) => call.method === 'PUT')).toHaveLength(2))
    for (const put of calls.filter((call) => call.method === 'PUT')) {
      expect(put.body).not.toHaveProperty('origin')
      expect(put.body).not.toHaveProperty('id')
    }
    expect(calls.find((call) => call.method === 'PUT')?.body).toMatchObject({ enabled: false })
  })

  it('asks before it deletes a rule, and no means no', async () => {
    const rule = {
      id: 2, name: 'cart heartbeat', kind: 'heartbeat', service: 'cart', environment: 'production',
      severity: 'critical', enabled: true, for_seconds: 60, escalate_after_seconds: 600,
      definition: { stale_after_seconds: 120 }, channel_ids: [], escalation_channel_ids: [],
    }
    stub([
      { match: '/alert-rules', method: 'GET', body: { rules: [rule] } },
      { match: '/alert-rules/2', method: 'DELETE', body: {} },
      { match: '/channels', method: 'GET', body: { channels: [] } },
    ])

    const user = userEvent.setup()
    renderPage(<AlertRules />)

    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    const dialog = screen.getByRole('dialog')
    expect(dialog).toHaveTextContent('Delete cart heartbeat?')
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
    expect(calls.some((call) => call.method === 'DELETE')).toBe(false)

    await user.click(screen.getByRole('button', { name: 'Delete' }))
    await user.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete' }))
    await waitFor(() => expect(calls.some((call) => call.method === 'DELETE')).toBe(true))
  })

  it('shows a rule kind in words, and finds a rule by service', async () => {
    const base = {
      kind: 'heartbeat', environment: 'production', severity: 'critical', enabled: true, for_seconds: 60,
      escalate_after_seconds: 600, definition: { stale_after_seconds: 120 }, channel_ids: [], escalation_channel_ids: [],
    }
    stub([
      { match: '/alert-rules', method: 'GET', body: { rules: [{ ...base, id: 1, name: 'one', service: 'cart' }, { ...base, id: 2, name: 'two', service: 'docker-redis' }] } },
      { match: '/channels', method: 'GET', body: { channels: [] } },
    ])

    const user = userEvent.setup()
    renderPage(<AlertRules />)

    const table = await screen.findByRole('table')
    expect(within(table).getAllByText('Heartbeat')).toHaveLength(2)

    await user.type(screen.getByRole('searchbox'), 'docker')
    await waitFor(() => expect(within(screen.getByRole('table')).queryByText('one')).not.toBeInTheDocument())
    expect(within(screen.getByRole('table')).getByText('two')).toBeInTheDocument()
  })

  // The stored definition is in base units — a ratio, nanoseconds — and
  // "error_rate > 0.05" asks the reader to convert. The table says it as the
  // form does.
  it('states a condition with the metric named and the threshold in its unit', async () => {
    const base = {
      environment: 'production', severity: 'warning', enabled: true, for_seconds: 300,
      escalate_after_seconds: 600, channel_ids: [], escalation_channel_ids: [], service: 'cart',
    }
    stub([
      {
        match: '/alert-rules',
        method: 'GET',
        body: {
          rules: [
            { ...base, id: 1, name: 'errors', kind: 'threshold', definition: { metric: 'error_rate', comparator: '>', threshold: 0.05 } },
            { ...base, id: 2, name: 'slow', kind: 'threshold', definition: { metric: 'latency_p99', comparator: '>', threshold: 1.5e9 } },
            { ...base, id: 3, name: 'drift', kind: 'baseline_deviation', definition: { metric: 'latency_p99', sigma: 3 } },
          ],
        },
      },
      { match: '/channels', method: 'GET', body: { channels: [] } },
    ])

    renderPage(<AlertRules />)

    const table = await screen.findByRole('table')
    expect(within(table).getByText('Error rate > 5%')).toBeInTheDocument()
    expect(within(table).getByText('p99 latency > 1500ms')).toBeInTheDocument()
    expect(within(table).getByText('p99 latency outside 3σ')).toBeInTheDocument()
  })

  it('replays the last day for one rule and says how often it would have fired', async () => {
    const bucket = (p99Ms: number) => ({
      timestamp: '2026-09-03T00:00:00Z',
      calls: 100,
      errors: 0,
      error_rate: 0,
      calls_per_sec: 1.6,
      latency: { p50_ns: 1e8, p95_ns: 2e8, p99_ns: p99Ms * 1e6 },
    })

    stub([
      {
        match: '/metrics/red',
        method: 'GET',
        body: {
          service: 'checkout',
          range: { from: '2026-09-02T00:00:00Z', to: '2026-09-03T00:00:00Z' },
          step_seconds: 60,
          points: [bucket(100), ...Array.from({ length: 6 }, () => bucket(2000)), bucket(100)],
        },
      },
      {
        match: '/alert-rules',
        method: 'GET',
        body: {
          rules: [
            {
              id: 3,
              name: 'checkout p99',
              kind: 'threshold',
              service: 'checkout',
              environment: 'production',
              severity: 'warning',
              enabled: true,
              for_seconds: 300,
              escalate_after_seconds: 900,
              definition: { metric: 'latency_p99', comparator: '>', threshold: 1e9 },
              channel_ids: [],
              escalation_channel_ids: [],
            },
          ],
        },
      },
      { match: '/channels', method: 'GET', body: { channels: [] } },
    ])

    const user = userEvent.setup()
    renderPage(<AlertRules />)

    await user.click(await screen.findByRole('button', { name: 'Preview' }))

    expect(await screen.findByText('1× in the last day, worst 2.00s')).toBeInTheDocument()
  })

  /*
   * The log replay (f800815) shipped behind a cell that still printed
   * "counted from logs each tick" for every log rule, and a synthetic rule
   * said "read from the check's runs": neither had a Preview button to press.
   */
  it('offers the preview on a log rule and a synthetic rule, and replays the check’s runs', async () => {
    const minute = (i: number) => new Date(Date.now() - (30 - i) * 60_000).toISOString()
    const base = { service: 'checkout', environment: 'production', severity: 'warning', enabled: true,
      escalate_after_seconds: 900, channel_ids: [], escalation_channel_ids: [] }
    stub([
      {
        match: '/synthetic-checks/4/results',
        method: 'GET',
        body: { results: [...'.....xxxx.....'].map((c, i) => ({ check_id: 4, at: minute(i), ok: c === '.', duration_ms: 80 })).reverse() },
      },
      {
        match: '/alert-rules',
        method: 'GET',
        body: {
          rules: [
            { ...base, id: 5, name: 'prisma errors', kind: 'log_match', for_seconds: 300,
              definition: { comparator: '>', threshold: 10, search: 'prisma:error' } },
            { ...base, id: 6, name: 'home page up', kind: 'synthetic', for_seconds: 120,
              definition: { check_id: 4, threshold: 0.9 } },
          ],
        },
      },
      { match: '/channels', method: 'GET', body: { channels: [] } },
    ])

    const user = userEvent.setup()
    renderPage(<AlertRules />)

    const buttons = await screen.findAllByRole('button', { name: 'Preview' })
    expect(buttons).toHaveLength(2)
    await user.click(buttons[1]!)

    expect(await screen.findByText('≈ 1× in the last day, worst 20% passed')).toBeInTheDocument()
    expect(calls.some((call) => call.url.includes('/synthetic-checks/4/results?limit=1000'))).toBe(true)
  })
})


describe('policies', () => {
  it('saves a policy from its filters and channels, the lists split on commas', async () => {
    stub([
      { match: '/alert-policies', method: 'POST', body: { id: 3 } },
      { match: '/alert-policies', method: 'GET', body: { policies: [] } },
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
    ])

    const user = userEvent.setup()
    renderPage(<Policies />)

    await user.type(await screen.findByLabelText('Policy name'), 'critical pages')
    await user.type(screen.getByLabelText('Services'), 'checkout, pay*')
    await user.click(screen.getByRole('checkbox', { name: 'Critical' }))
    await user.click(screen.getByRole('checkbox', { name: /oncall chat/ }))
    await user.click(screen.getByRole('button', { name: 'Add policy' }))

    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST' && call.url.includes('/alert-policies'))
      expect(post?.body).toMatchObject({
        name: 'critical pages',
        severities: ['critical'],
        services: ['checkout', 'pay*'],
        environments: [],
        channel_ids: [5],
      })
    })
  })

  it('reads an empty filter as "any"', async () => {
    stub([
      {
        match: '/alert-policies',
        method: 'GET',
        body: { policies: [{ id: 1, name: 'everything', enabled: true, severities: null, services: null, environments: null, kinds: null, channel_ids: [5] }] },
      },
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
    ])

    renderPage(<Policies />)

    expect(await screen.findByText('everything')).toBeInTheDocument()
    expect(screen.getAllByText('any')).toHaveLength(4)
  })

  // A severity is shown in the reader's words, in the form and in the table,
  // and a policy can route synthetic-check alerts like any other kind.
  it('names severities in words and offers every rule kind', async () => {
    stub([
      {
        match: '/alert-policies',
        method: 'GET',
        body: { policies: [{ id: 1, name: 'pages', enabled: true, severities: ['critical', 'warning'], services: null, environments: null, kinds: ['synthetic'], channel_ids: [5] }] },
      },
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
    ])

    renderPage(<Policies />)

    expect(await screen.findByText('Critical, Warning')).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'Info' })).toBeInTheDocument()
    expect(screen.getByRole('checkbox', { name: 'Synthetic' })).toBeInTheDocument()
  })
})

describe('synthetic checks', () => {
  it('saves a check and runs it on demand', async () => {
    stub([
      { match: '/synthetic-checks/1/run', method: 'POST', body: { check_id: 1, ok: false, duration_ms: 12, error: 'status 503' } },
      { match: '/synthetic-checks', method: 'POST', body: { id: 1 } },
      {
        match: '/synthetic-checks',
        method: 'GET',
        body: {
          checks: [
            {
              id: 1, name: 'shop health', url: 'https://shop.example/health', method: 'GET', expect_status: 0,
              contains: '', interval_seconds: 60, timeout_ms: 5000, enabled: true, service: '', environment: '',
              last_24h: { runs: 4, failures: 1, avg_ms: 40, last_at: '2026-10-27T10:00:00Z', last_ok: true },
            },
          ],
        },
      },
    ])

    const user = userEvent.setup()
    renderPage(<Synthetics />)

    expect(await screen.findByText('75%')).toBeInTheDocument()

    await user.type(screen.getByLabelText('Check name'), 'api')
    await user.type(screen.getByLabelText('URL'), 'https://api.example/ping')
    await user.click(screen.getByRole('button', { name: 'Add check' }))
    await waitFor(() => {
      const post = calls.find((call) => call.method === 'POST' && call.url.endsWith('/synthetic-checks'))
      expect(post?.body).toMatchObject({ name: 'api', url: 'https://api.example/ping', method: 'GET', interval_seconds: 60 })
    })

    await user.click(screen.getByRole('button', { name: 'Run now' }))
    expect(await screen.findByText('shop health failed: status 503')).toBeInTheDocument()
  })

  it('counts down to the end of a certificate, and says when it has passed', async () => {
    const inDays = (days: number) => new Date(Date.now() + days * 86_400_000 + 60_000).toISOString()
    const check = (id: number, name: string, cert_expires_at?: string) => ({
      id, name, url: `https://${name}.example`, method: 'GET', expect_status: 0, contains: '',
      interval_seconds: 60, timeout_ms: 5000, enabled: true, service: '', environment: '',
      last_24h: { runs: 1, failures: 0, avg_ms: 40, last_at: inDays(-1), last_ok: true, cert_expires_at },
    })
    stub([
      {
        match: '/synthetic-checks',
        body: { checks: [check(1, 'fresh', inDays(60)), check(2, 'soon', inDays(6)), check(3, 'gone', inDays(-2)), check(4, 'plain')] },
      },
    ])
    renderPage(<Synthetics />)

    expect(await screen.findByText('certificate: 60 days left')).toHaveClass('admin-faint')
    expect(screen.getByText('certificate: 6 days left')).toHaveClass('admin-status-failed')
    expect(screen.getByText('certificate has expired')).toHaveClass('admin-status-failed')
    // Plain http has no certificate, and a row must not suggest otherwise.
    expect(screen.getAllByText(/certificate/)).toHaveLength(3)
  })
})

describe('channels', () => {
  it('sends a test and says where it went', async () => {
    stub([
      { match: '/channels/5/test', method: 'POST', body: { sent: true } },
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
      { match: '/notifications', method: 'GET', body: { deliveries: [] } },
    ])

    const user = userEvent.setup()
    renderPage(<Channels />)

    await user.click(await screen.findByRole('button', { name: 'Send test' }))

    expect(await screen.findByText('A test message was sent to oncall chat.')).toBeInTheDocument()
  })

  it('reports the failure a test found, because that is the point of the button', async () => {
    stub([
      {
        match: '/channels/5/test',
        method: 'POST',
        status: 502,
        body: { error: { code: 'delivery_failed', message: 'telegram: chat not found' } },
      },
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
      { match: '/notifications', method: 'GET', body: { deliveries: [] } },
    ])

    const user = userEvent.setup()
    renderPage(<Channels />)

    await user.click(await screen.findByRole('button', { name: 'Send test' }))

    expect(await screen.findByText(/chat not found/)).toBeInTheDocument()
  })

  it('keeps a stored secret by sending its marker back unchanged', async () => {
    stub([
      { match: '/channels/5', method: 'PUT', body: telegram },
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
      { match: '/notifications', method: 'GET', body: { deliveries: [] } },
    ])

    const user = userEvent.setup()
    renderPage(<Channels />)

    await user.click(await screen.findByRole('button', { name: 'Edit' }))
    await user.clear(screen.getByLabelText('Channel name'))
    await user.type(screen.getByLabelText('Channel name'), 'oncall group')
    await user.click(screen.getByRole('button', { name: 'Save channel' }))

    await waitFor(() => {
      const put = calls.find((call) => call.method === 'PUT' && call.url.includes('/channels/5'))
      expect(put?.body).toMatchObject({
        name: 'oncall group',
        kind: 'telegram',
        // The marker, not an empty string: an empty one would wipe the token.
        config: { bot_token: '•••••', chat_id: '-1001' },
      })
    })
  })

  // Every save said enabled: a channel switched off came back on with a rename.
  it('leaves a channel that is off switched off, until it is turned on', async () => {
    stub([
      { match: '/channels/5', method: 'PUT', body: telegram },
      { match: '/channels', method: 'GET', body: { channels: [{ ...telegram, enabled: false }] } },
      { match: '/notifications', method: 'GET', body: { deliveries: [] } },
    ])
    const user = userEvent.setup()
    renderPage(<Channels />)
    const puts = () => calls.filter((call) => call.method === 'PUT').map((call) => (call.body as { enabled: boolean }).enabled)

    await user.click(await screen.findByRole('button', { name: 'Edit' }))
    await user.click(screen.getByRole('button', { name: 'Save channel' }))
    await waitFor(() => expect(puts()).toEqual([false]))

    await user.click(await screen.findByRole('button', { name: 'Enable' }))
    await waitFor(() => expect(puts()).toEqual([false, true]))
  })

  it('shows the fields each kind needs, and only those', async () => {
    stub([
      { match: '/channels', method: 'GET', body: { channels: [] } },
      { match: '/notifications', method: 'GET', body: { deliveries: [] } },
    ])

    const user = userEvent.setup()
    renderPage(<Channels />)

    expect(await screen.findByLabelText('Bot token')).toBeInTheDocument()

    await pickOption('Channel kind', 'email', user)

    expect(screen.queryByLabelText('Bot token')).not.toBeInTheDocument()
    expect(screen.getByLabelText('SMTP host')).toBeInTheDocument()
    expect(screen.getByLabelText('Password')).toBeInTheDocument()
  })

  it('asks an on-call service for its key, and Opsgenie for its region', async () => {
    stub([
      { match: '/channels', method: 'GET', body: { channels: [] } },
      { match: '/notifications', method: 'GET', body: { deliveries: [] } },
    ])

    const user = userEvent.setup()
    renderPage(<Channels />)
    await screen.findByLabelText('Bot token')

    await pickOption('Channel kind', 'pagerduty', user)
    expect(screen.getByLabelText('Routing key')).toBeInTheDocument()

    await pickOption('Channel kind', 'opsgenie', user)
    expect(screen.getByLabelText('API key')).toBeInTheDocument()
    expect(screen.getByLabelText('Region')).toBeInTheDocument()
  })

  // A receipt is read by somebody checking why a page did not arrive: the
  // notification and its outcome are words, and the channel column names it.
  it('names what each delivery was and how it went', async () => {
    stub([
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
      {
        match: '/notifications',
        method: 'GET',
        body: {
          deliveries: [
            { id: 2, channel_id: 5, notification: 'resolved', status: 'failed', attempts: 3, last_error: 'chat not found', created_at: '2026-09-03T09:00:00Z' },
            { id: 1, channel_id: 5, notification: 'firing', status: 'sent', attempts: 1, created_at: '2026-09-03T08:00:00Z' },
          ],
        },
      },
    ])

    renderPage(<Channels />)

    const table = (await screen.findByText('Back to normal')).closest('table')!
    expect(within(table).getByText('Alert fired')).toBeInTheDocument()
    expect(within(table).getByText('Sent')).toBeInTheDocument()
    expect(within(table).getByRole('columnheader', { name: 'Channel name' })).toBeInTheDocument()
    expect(screen.getByText(/^Failed · /)).toBeInTheDocument()
  })

  it('says a channel has never been tested rather than leaving the cell empty', async () => {
    stub([
      { match: '/channels', method: 'GET', body: { channels: [telegram] } },
      { match: '/notifications', method: 'GET', body: { deliveries: [] } },
    ])

    renderPage(<Channels />)

    expect(await screen.findByText('never tested')).toBeInTheDocument()
  })
})
