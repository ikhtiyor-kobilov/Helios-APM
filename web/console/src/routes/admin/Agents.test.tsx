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
const cluster2 = {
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
      if (url.endsWith(`/agents/${cluster2.instance_uid}`)) {
        return jsonResponse(200, { ...cluster2, effective_config: 'exporters:\n  otlphttp:\n    headers:\n      X-Secret-Token: [REDACTED]\n' })
      }
      if (url.endsWith('/agents')) return jsonResponse(200, { agents: [cluster2, quiet], now })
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
})
