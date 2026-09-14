import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { MapDetail } from './MapDetail'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import type { MapNode } from './scene'
import type { RED, TopologyNode } from '../lib/api'

/*
 * The detail panel, through the question it exists to answer: not "how is this
 * service" — the node's colour already said that — but "what changed, and
 * where do I look next".
 */

function red(over: Partial<RED> = {}): RED {
  return {
    calls: 100,
    errors: 0,
    error_rate: 0,
    calls_per_sec: 1,
    latency: { p50_ns: 1e6, p95_ns: 5e6, p99_ns: 9e6 },
    ...over,
  }
}

function node(over: Partial<TopologyNode> = {}): MapNode {
  const topologyNode: TopologyNode = {
    name: 'checkout',
    kind: 'service',
    environments: ['production'],
    versions: null,
    last_seen: new Date().toISOString(),
    ...red(),
    ...over,
  }
  return { node: topologyNode, health: 'ok', radius: 20, color: [0, 1, 0] }
}

function stubFetch(body: Record<string, unknown> = {}) {
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => ({
      ok: true,
      status: 200,
      statusText: '200',
      json: async () => body,
    })) as unknown as typeof fetch,
  )
}

function show(ui: React.ReactNode) {
  return render(
    <MemoryRouter initialEntries={['/map?range=1h&env=production']}>
      <I18nProvider initial="en">
        <QueryProvider>{ui}</QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

const empty = {
  detail: undefined,
  inbound: [],
  outbound: [],
  onSelect: () => {},
  search: '?range=1h',
  refreshMs: 0,
  nodes: 3,
  edges: 2,
  overlay: undefined,
}

afterEach(() => vi.unstubAllGlobals())

describe('the map detail panel', () => {
  it('says what changed since the window before', () => {
    stubFetch({ points: [] })
    show(
      <MapDetail
        {...empty}
        detail={node({
          ...red({ errors: 5, error_rate: 0.05, latency: { p50_ns: 1e6, p95_ns: 5e6, p99_ns: 2e7 } }),
          previous: red({ error_rate: 0.01, latency: { p50_ns: 1e6, p95_ns: 5e6, p99_ns: 1e7 } }),
        })}
      />,
    )

    // Points for a rate, a ratio for a duration: "+4 pp" and "+100%" are both
    // readable; "+400%" on an error rate is not.
    expect(screen.getByText('+4.0 pp')).toHaveAttribute('data-verdict', 'bad')
    expect(screen.getByText('+100%')).toHaveAttribute('data-verdict', 'bad')
  })

  it('shows no comparison at all for a node with no history', () => {
    stubFetch({ points: [] })
    const { container } = show(<MapDetail {...empty} detail={node()} />)
    // Not "+0%" on every metric: that teaches the reader to ignore the column.
    expect(container.querySelectorAll('.delta')).toHaveLength(0)
  })

  it('names the versions in flight, which is what a rollout looks like', () => {
    stubFetch({ points: [] })
    show(<MapDetail {...empty} detail={node({ versions: ['1.4.2', '1.5.0'] })} />)
    expect(screen.getByText('1.4.2')).toBeInTheDocument()
    expect(screen.getByText('1.5.0')).toBeInTheDocument()
  })

  it('carries the window into every link it offers', () => {
    stubFetch({ points: [] })
    show(<MapDetail {...empty} detail={node()} search="?range=1h&env=production" />)

    const traces = screen.getByRole('link', { name: 'Traces' })
    expect(traces).toHaveAttribute('href', expect.stringContaining('range=1h'))
    expect(traces).toHaveAttribute('href', expect.stringContaining('service=checkout'))
  })

  it('offers an infrastructure node no service page and no endpoint list', () => {
    stubFetch({ points: [] })
    show(<MapDetail {...empty} detail={node({ name: 'postgres', kind: 'infrastructure', environments: null })} />)

    expect(screen.queryByRole('link', { name: 'postgres' })).toBeNull()
    expect(screen.queryByText('Busiest endpoints')).toBeNull()
    expect(screen.getByText(/reports nothing of its own/)).toBeInTheDocument()
  })

  it('draws the window behind the numbers for a service', async () => {
    stubFetch({
      service: 'checkout',
      step_seconds: 60,
      points: [
        { timestamp: '2026-09-14T10:00:00Z', ...red() },
        { timestamp: '2026-09-14T10:01:00Z', ...red({ error_rate: 0.2 }) },
      ],
    })
    show(<MapDetail {...empty} detail={node()} />)

    await waitFor(() => expect(screen.getByRole('img', { name: 'Error rate' })).toBeInTheDocument())
  })
})
