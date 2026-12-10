import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { Agents } from './Agents'

/*
 * The agents page says what each agent reported and nothing more: a health
 * that was never sent is "not reported", and an agent that went quiet shows
 * when it last spoke instead of being declared down.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

const now = '2026-11-27T04:30:00Z'
const node02 = {
  instance_uid: '222e7332838142209668773a136e44c5',
  identifying: { 'service.name': 'otelcol-contrib', 'service.version': '0.120.1' },
  non_identifying: { 'host.name': 'node-02', 'os.type': 'linux' },
  capabilities: ['reports_status', 'reports_effective_config', 'reports_health'],
  healthy: false,
  health_status: 'StatusRecoverableError',
  components: {
    'pipeline:metrics': { healthy: true, status: 'StatusOK' },
    'pipeline:metrics/exporter:otlphttp': { healthy: false, status: 'StatusRecoverableError', last_error: '503 Service Unavailable' },
  },
  first_seen_at: '2026-11-27T03:00:00Z',
  last_seen_at: '2026-11-27T04:29:50Z',
}
const quiet = {
  instance_uid: 'aa',
  identifying: { 'service.name': 'otelcol-contrib' },
  non_identifying: {},
  capabilities: [],
  first_seen_at: '2026-11-26T00:00:00Z',
  last_seen_at: '2026-11-27T04:10:00Z',
}

function stub() {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url.endsWith(`/agents/${node02.instance_uid}`)) {
        return jsonResponse(200, { ...node02, effective_config: 'exporters:\n  otlphttp:\n    headers:\n      X-Secret-Token: [REDACTED]\n' })
      }
      if (url.endsWith('/agents')) return jsonResponse(200, { agents: [node02, quiet], now })
      return jsonResponse(404, { error: { code: 'not_found', message: url } })
    }),
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('the agents page', () => {
  it('lists each agent as it reported itself', async () => {
    stub()
    render(<MemoryRouter><Agents /></MemoryRouter>)

    const row = (await screen.findByText('node-02')).closest('tr')!
    expect(row).toHaveTextContent('otelcol-contrib 0.120.1')
    expect(row).toHaveTextContent('unhealthy')
    expect(row).toHaveTextContent('1 components failing')

    const quietRow = screen.getAllByRole('row')[2]!
    expect(quietRow).toHaveTextContent('not reported')
    expect(within(quietRow).getByText(/^last report /)).toBeInTheDocument()
  })

  it('opens an agent’s components and its configuration, secrets already replaced', async () => {
    const user = userEvent.setup()
    stub()
    render(<MemoryRouter><Agents /></MemoryRouter>)

    await screen.findByText('node-02')
    await user.click(screen.getAllByRole('button', { name: 'Details' })[0]!)

    expect(screen.getByText('503 Service Unavailable')).toBeInTheDocument()
    expect(await screen.findByText(/X-Secret-Token: \[REDACTED\]/)).toBeInTheDocument()
    expect(screen.getByText('reports_status, reports_effective_config, reports_health')).toBeInTheDocument()
  })

  it('says an agent without the supervisor cannot be changed from HELIOS', async () => {
    const user = userEvent.setup()
    stub()
    render(<MemoryRouter><Agents /></MemoryRouter>)
    await screen.findByText('node-02')
    await user.click(screen.getAllByRole('button', { name: 'Details' })[0]!)
    expect(await screen.findByText(/runs without the OpAMP supervisor/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Save' })).not.toBeInTheDocument()
  })

  it('sends the chosen settings and says the agent has not picked them up yet', async () => {
    const user = userEvent.setup()
    const supervised = {
      ...node02,
      instance_uid: 'sup',
      capabilities: ['reports_status', 'accepts_remote_config', 'reports_remote_config'],
      effective_config: 'receivers:\n  docker_stats: {}\n  hostmetrics: {}\n',
    }
    const puts: unknown[] = []
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input)
        if (url.endsWith('/agents/sup/config') && init?.method === 'PUT') {
          const body = JSON.parse(String(init.body))
          puts.push(body)
          return jsonResponse(200, {
            ...supervised,
            remote_config: { settings: body, body: '', hash: 'new', updated_at: now },
            remote_config_hash: 'old',
            remote_config_status: 'applied',
          })
        }
        if (url.endsWith('/agents/sup')) return jsonResponse(200, supervised)
        if (url.endsWith('/agents')) return jsonResponse(200, { agents: [supervised], now })
        return jsonResponse(404, { error: { code: 'not_found', message: url } })
      }),
    )
    render(<MemoryRouter><Agents /></MemoryRouter>)
    await screen.findByText('node-02')
    await user.click(screen.getByRole('button', { name: 'Details' }))

    expect(await screen.findByText('Nothing set: the agent runs the values in its own file.')).toBeInTheDocument()
    await user.click(screen.getByRole('combobox', { name: 'Host read interval' }))
    await user.click(screen.getByRole('option', { name: '1m' }))
    await user.click(screen.getByRole('combobox', { name: 'Agent log level' }))
    await user.click(screen.getByRole('option', { name: 'info' }))
    await user.click(screen.getByRole('button', { name: 'Save' }))

    expect(puts).toEqual([{ host_interval: '1m', log_level: 'info' }])
    expect(await screen.findByText(/picks it up on its next report/)).toBeInTheDocument()
  })

  it('shows the agent’s own error when it could not apply the settings', async () => {
    const user = userEvent.setup()
    const failed = {
      ...node02,
      instance_uid: 'bad',
      capabilities: ['accepts_remote_config'],
      effective_config: 'receivers:\n  hostmetrics: {}\n',
      remote_config: { settings: { host_interval: '10s' }, body: '', hash: 'h1', updated_at: now },
      // Rolled back: the agent reports the older configuration as applied.
      remote_config_hash: 'h0',
      remote_config_status: 'applied',
      remote_config_failed_hash: 'h1',
      remote_config_error: 'collector failed to start: invalid configuration',
    }
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input)
        if (url.endsWith('/agents/bad')) return jsonResponse(200, failed)
        if (url.endsWith('/agents')) return jsonResponse(200, { agents: [failed], now })
        return jsonResponse(404, { error: { code: 'not_found', message: url } })
      }),
    )
    render(<MemoryRouter><Agents /></MemoryRouter>)
    await screen.findByText('node-02')
    await user.click(screen.getByRole('button', { name: 'Details' }))

    expect(await screen.findByText('collector failed to start: invalid configuration')).toBeInTheDocument()
    expect(screen.queryByRole('combobox', { name: 'Container read interval' })).not.toBeInTheDocument()
  })
})
