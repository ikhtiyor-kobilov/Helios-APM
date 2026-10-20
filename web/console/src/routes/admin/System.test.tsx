import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { System } from './System'
import { I18nProvider } from '../../i18n/I18nProvider'
import { QueryProvider } from '../../state/query'

/*
 * The system health page: each section from its own part of /system, and a
 * failed part said in its own place rather than blanking the page.
 */

function stub(body: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const hit = String(input).includes('/system') ? body : {}
      return { ok: true, status: 200, statusText: '200', json: async () => hit }
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

const now = new Date().toISOString()

function show() {
  return render(
    <MemoryRouter initialEntries={['/admin/system']}>
      <I18nProvider initial="en">
        <QueryProvider>
          <System />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('the system health page', () => {
  it('names a failing loop, and keeps the page when ClickHouse cannot be read', async () => {
    stub({
      version: '1.2.3', started_at: now, now,
      ready: [{ name: 'clickhouse', ok: false, latency_ms: 2000, error: 'did not answer' }, { name: 'postgres', ok: true, latency_ms: 1 }],
      workers: [
        { name: 'alert-evaluator', leader: true, runs: 5, failures: 2, last_run: now, last_duration_ms: 40, last_error: 'clickhouse: timeout' },
        { name: 'deploy-verdict', leader: false, runs: 0, failures: 0, last_duration_ms: 0 },
      ],
      api: { routes: [{ route: 'GET /api/v1/services', count: 10, errors: 1, client_errors: 0, mean_ms: 12.5, max_ms: 80 }], active_streams: 2, opened_streams: 7 },
      storage_error: 'storage could not be read',
      control_plane: { pool_max: 10, pool_total: 3, pool_acquired: 9, pool_idle: 1, empty_acquires: 4, oldest_transaction_seconds: 2, waiting_locks: 0 },
    })
    show()

    expect(await screen.findByText('Not ready')).toBeInTheDocument()
    expect(screen.getByText('clickhouse: timeout')).toBeInTheDocument()
    expect(screen.getByText('Failing')).toBeInTheDocument()
    expect(screen.getByText('Not run yet')).toBeInTheDocument()
    expect(screen.getAllByText('storage could not be read').length).toBeGreaterThan(0)
    expect(screen.getByText('9 / 10')).toBeInTheDocument()
    expect(screen.getByText('GET /api/v1/services')).toBeInTheDocument()
  })

  it('says how to get collector counters when none were reported', async () => {
    stub({
      version: '1', started_at: now, now, ready: [], workers: [],
      api: { routes: [], active_streams: 0, opened_streams: 0 },
      // An older API sent null for an empty pipeline; the page must not fall over on it.
      storage: { disks: [{ name: 'default', path: '/var/lib/clickhouse', free_bytes: 5, total_bytes: 100 }], active_parts: 12, merges: 0, mutations: 0, tables: [], pipeline: null },
    })
    show()
    expect(await screen.findByText(/HELIOS_SELF_METRICS_ENABLED=true/)).toBeInTheDocument()
    expect(screen.getByText('5.0%')).toBeInTheDocument()
  })
})
