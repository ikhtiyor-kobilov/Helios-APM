import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Resources } from './Resources'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * What each service holds of its machine, why, and what to change.
 */

const MIB = 1024 * 1024
const GIB = 1024 * MIB

function stub(body: unknown) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const hit = String(input).includes('/resources') ? body : {}
      return { ok: true, status: 200, statusText: '200', json: async () => hit }
    }) as unknown as typeof fetch,
  )
}

afterEach(() => vi.unstubAllGlobals())

function show(search = '?range=1h') {
  return render(
    <MemoryRouter initialEntries={[`/resources${search}`]}>
      <I18nProvider initial="en">
        <QueryProvider>
          <Resources />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const javaService = {
  service: 'orders',
  language: 'java',
  depth: 'runtime',
  replicas: 1,
  memory_bytes: 3.8 * GIB,
  memory_limit_bytes: 4 * GIB,
  cpu_cores: 0.4,
  containers: [],
  processes: [
    {
      instance: 'orders-1',
      resources: { heap_limit_bytes: 4 * GIB },
      heap: {
        instance: 'orders-1',
        metric: 'jvm.memory.used',
        limit_bytes: 4 * GIB,
        floors: [
          { timestamp: '2026-11-07T10:00:00Z', bytes: 280 * MIB },
          { timestamp: '2026-11-07T10:30:00Z', bytes: 300 * MIB },
        ],
      },
    },
  ],
  findings: [
    {
      code: 'heap_oversized',
      severity: 'info',
      subject: 'orders-1',
      summary: 'english summary',
      summary_phrase: {
        key: 'say.resource.heap_oversized',
        args: { subject: 'orders-1', floor_bytes: 300 * MIB, limit_bytes: 4 * GIB, share_ratio: 0.073 },
      },
      fix: 'english fix',
      fix_phrase: { key: 'say.resource.heap_oversized.fix', args: { flag: '-Xmx960m' } },
      saving_bytes: 3136 * MIB,
    },
  ],
}

const pythonService = {
  service: 'payments',
  language: 'python',
  depth: 'container',
  replicas: 2,
  memory_bytes: 1.95 * GIB,
  memory_limit_bytes: 2 * GIB,
  containers: [
    {
      id: 'c1',
      name: 'payments-1',
      memory_peak_bytes: 1.95 * GIB,
      memory_limit_bytes: 2 * GIB,
      floors: [{ timestamp: '2026-11-07T10:00:00Z', bytes: 1.5 * GIB }],
    },
  ],
  processes: [],
  findings: [
    {
      code: 'container_near_limit',
      severity: 'critical',
      subject: 'payments-1',
      others: 1,
      summary: 'english',
      summary_phrase: {
        key: 'say.resource.container_near_limit',
        args: { subject: 'payments-1', peak_bytes: 1.95 * GIB, limit_bytes: 2 * GIB, share_ratio: 0.975 },
      },
      fix: 'english',
      fix_phrase: { key: 'say.resource.container_near_limit.fix' },
    },
    {
      code: 'runtime_blind',
      severity: 'info',
      subject: 'payments',
      summary: 'english',
      summary_phrase: { key: 'say.resource.runtime_blind', args: { subject: 'payments' } },
      fix: 'english',
      fix_phrase: { key: 'say.resource.runtime_blind.fix', args: { how: 'opentelemetry-instrumentation-system-metrics' } },
    },
  ],
}

const calmDatabase = {
  service: 'postgres',
  depth: 'container',
  replicas: 1,
  memory_bytes: 200 * MIB,
  containers: [{ id: 'c9', memory_peak_bytes: 200 * MIB, floors: [] }],
  processes: [],
  findings: [],
}

const window = { from: '2026-11-07T10:00:00Z', to: '2026-11-07T11:00:00Z' }

describe('the resources page', () => {
  it('adds up what the estate holds and what it could give back', async () => {
    stub({ range: window, services: [pythonService, javaService, calmDatabase] })
    show()

    await screen.findByRole('heading', { name: 'payments' })
    const stats = screen.getByTestId('resources-stats')
    // 1.95 + 3.8 GiB + 200 MiB
    expect(within(stats).getByText('5.95 GiB')).toBeInTheDocument()
    // the only saving, the Java heap's 3136 MiB
    expect(within(stats).getByText('3.06 GiB')).toBeInTheDocument()
    // one service has something urgent; an oversized heap alone is not urgent
    expect(within(stats).getByText('1')).toBeInTheDocument()
  })

  it('shows the cause and the change in the numbers of the language at hand', async () => {
    stub({ range: window, services: [javaService] })
    show()

    await screen.findByRole('heading', { name: 'orders' })
    expect(screen.getByText(/needs at most 300 MiB after collections/)).toBeInTheDocument()
    expect(screen.getByText(/-Xmx960m/)).toBeInTheDocument()
    expect(screen.getByText(/3\.06 GiB back/)).toBeInTheDocument()
    expect(screen.getByText('java')).toBeInTheDocument()
  })

  it('draws what a service needs against what it holds and may hold', async () => {
    stub({ range: window, services: [javaService] })
    show()

    await screen.findByRole('heading', { name: 'orders' })
    const bar = screen.getByRole('img', { name: /needs 300 MiB.*holds 3\.80 GiB.*may hold 4\.00 GiB/ })
    expect(bar).toBeInTheDocument()
  })

  it('says how many other replicas share a finding', async () => {
    stub({ range: window, services: [pythonService] })
    show()
    await screen.findByRole('heading', { name: 'payments' })
    expect(screen.getByText(/and 1 more replica/)).toBeInTheDocument()
  })

  it('says how far it can see, rather than leaving a blank', async () => {
    stub({ range: window, services: [pythonService, javaService] })
    show()
    await screen.findByRole('heading', { name: 'payments' })
    const python = screen.getByRole('heading', { name: 'payments' }).closest('article')!
    expect(within(python).getByText('Container only')).toBeInTheDocument()
    const java = screen.getByRole('heading', { name: 'orders' }).closest('article')!
    expect(within(java).getByText('Runtime')).toBeInTheDocument()
  })

  it('does not call a service with only something worth knowing idle', async () => {
    stub({ range: window, services: [javaService] })
    show()
    const heading = await screen.findByRole('heading', { name: 'orders' })
    const card = heading.closest('article')!
    expect(within(card).queryByRole('img', { name: 'No traffic' })).not.toBeInTheDocument()
  })

  it('tucks calm services away until they are asked for', async () => {
    stub({ range: window, services: [pythonService, calmDatabase] })
    show()

    await screen.findByRole('heading', { name: 'payments' })
    expect(screen.queryByRole('heading', { name: 'postgres' })).not.toBeInTheDocument()

    await userEvent.click(screen.getByRole('button', { name: /1 service with nothing to change/ }))
    expect(screen.getByRole('heading', { name: 'postgres' })).toBeInTheDocument()
  })

  it('warns when the window is too short to judge a size or a leak', async () => {
    stub({ range: { from: '2026-11-07T10:45:00Z', to: '2026-11-07T11:00:00Z' }, services: [pythonService] })
    show()
    await waitFor(() => expect(screen.getByText(/at least 30 minutes/)).toBeInTheDocument())
  })

  it('does not warn about a window long enough', async () => {
    stub({ range: window, services: [pythonService] })
    show()
    await screen.findByRole('heading', { name: 'payments' })
    expect(screen.queryByText(/at least 30 minutes/)).not.toBeInTheDocument()
  })

  it('tells an empty estate how to fill it', async () => {
    stub({ range: window, services: [] })
    show()
    expect(await screen.findByText(/No resource metrics/)).toBeInTheDocument()
    expect(screen.getByText(/deploy\/agent/)).toBeInTheDocument()
  })
})
