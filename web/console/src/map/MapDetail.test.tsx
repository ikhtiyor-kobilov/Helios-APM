import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { MapDetail } from './MapDetail'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import type { MapNode } from './scene'
import { identify } from './technology'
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
  return {
    node: topologyNode,
    health: 'ok',
    shown: 'ok',
    radius: 90,
    width: 150,
    height: 58,
    tech: identify(topologyNode),
    color: [0, 1, 0],
  }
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
    expect(screen.queryByText(/Where this service’s own time goes/)).toBeNull()
    expect(screen.getByText(/reports nothing of its own/)).toBeInTheDocument()
  })

  /*
   * What the node *is*, before how it is doing.
   *
   * A reader who does not know that `orders` is a PostgreSQL database rather
   * than a service is reading every number under it wrong, and the name alone
   * has never told anybody which it is.
   */
  it('says what a node is built on, from the facet the API reported', () => {
    stubFetch({ points: [] })
    show(
      <MapDetail
        {...empty}
        detail={node({ facet: { language: 'go', runtime: 'go', runtime_version: '1.25' } })}
      />,
    )

    expect(screen.getByText('Go')).toBeInTheDocument()
    expect(screen.getByText(/go 1\.25/)).toBeInTheDocument()
  })

  it('admits when the instrumentation never said what a node is', () => {
    stubFetch({ points: [] })
    show(<MapDetail {...empty} detail={node()} />)

    // Not a guess from the name. A service called `postgres-proxy` is a
    // service, and saying otherwise would be the console inventing a fact.
    expect(screen.getByText(/did not say what this is written in/)).toBeInTheDocument()
  })

  /*
   * The two columns. This is the whole point of the panel: a console that
   * shows somebody a red number and stops has handed them a problem, not a
   * tool.
   */
  it('puts what was measured beside what to do about it', async () => {
    stubFetch({ points: [] })
    show(
      <MapDetail
        {...empty}
        detail={node({
          ...red({ calls: 4000, errors: 400, error_rate: 0.1 }),
        })}
      />,
    )

    await waitFor(() =>
      expect(screen.getByText(/10% of the calls to checkout are failing/)).toBeInTheDocument(),
    )
    expect(screen.getByText(/Open one of the failing traces/)).toBeInTheDocument()
    // The numbers the sentence was derived from, so a reader can disagree with
    // it rather than take it on faith.
    expect(screen.getByText('400 / 4k')).toBeInTheDocument()
  })

  it('says nothing at all about a node with nothing wrong with it', () => {
    stubFetch({ points: [] })
    const { container } = show(<MapDetail {...empty} detail={node()} />)

    // An empty "what is wrong" heading reads as a claim that the console
    // looked and is confident, which is not the same as having found nothing.
    expect(container.querySelector('.map-diagnosis')).toBeNull()
  })
})
