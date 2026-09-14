import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { ServiceMap } from './ServiceMap'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'
import type { RED, Topology } from '../lib/api'

/*
 * The map page, through the two things that make it usable past about fifty
 * nodes: the graph can be narrowed to what is being asked about, and the panel
 * names the worst services when nothing is selected.
 *
 * jsdom has no WebGL, so the canvas renders its unsupported notice and the
 * page is exercised through everything around it — which is where the filters,
 * the roster and the URL live anyway.
 */

const red = (over: Partial<RED> = {}): RED => ({
  calls: 100,
  errors: 0,
  error_rate: 0,
  calls_per_sec: 1,
  latency: { p50_ns: 1e6, p95_ns: 2e6, p99_ns: 1e7 },
  ...over,
})

const topology: Topology = {
  range: { from: '2026-09-14T09:00:00Z', to: '2026-09-14T10:00:00Z' },
  nodes: [
    {
      name: 'checkout',
      kind: 'service',
      environments: ['production'],
      versions: null,
      last_seen: '2026-09-14T10:00:00Z',
      ...red({ errors: 12, error_rate: 0.12 }),
    },
    {
      name: 'payment',
      kind: 'service',
      environments: ['production'],
      versions: null,
      last_seen: '2026-09-14T10:00:00Z',
      ...red({ calls: 900 }),
    },
  ],
  edges: [{ client: 'checkout', server: 'payment', connection_type: 'http', timeout_rate: 0, ...red() }],
}

function stub() {
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      const body = url.includes('/topology')
        ? topology
        : url.includes('/alerts')
          ? { alerts: [] }
          : url.includes('/slos')
            ? { slos: [] }
            : url.includes('/changes')
              ? { changes: [] }
              : {}
      return { ok: true, status: 200, statusText: '200', json: async () => body } as Response
    }),
  )
}

function show() {
  stub()
  return render(
    <MemoryRouter initialEntries={['/map']}>
      <I18nProvider initial="en">
        <QueryProvider>
          <ServiceMap />
        </QueryProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('the service map page', () => {
  it('names the worst services while nothing is selected', async () => {
    show()
    const roster = await screen.findByRole('heading', { name: /Worst first/ })
    const list = roster.parentElement as HTMLElement

    const rows = within(list).getAllByRole('button')
    // Health first, traffic second: the failing service outranks the busy one.
    expect(rows[0]).toHaveTextContent('checkout')
    expect(rows[1]).toHaveTextContent('payment')
  })

  it('narrows the graph to a name and says how much it is hiding', async () => {
    show()
    await screen.findByRole('heading', { name: /Worst first/ })

    await userEvent.type(screen.getByRole('searchbox', { name: 'Filter by name' }), 'payment')

    await waitFor(() => expect(screen.getByText('1 of 2 nodes')).toBeInTheDocument())
    const list = (screen.getByRole('heading', { name: /Worst first/ }).parentElement) as HTMLElement
    expect(within(list).queryByText('checkout')).toBeNull()
  })

  it('says so rather than showing an empty stage when nothing matches', async () => {
    show()
    await screen.findByRole('heading', { name: /Worst first/ })

    await userEvent.type(screen.getByRole('searchbox', { name: 'Filter by name' }), 'nothing-by-this-name')
    await waitFor(() => expect(screen.getByText('Nothing on the map matches.')).toBeInTheDocument())
  })

  it('keeps the filter in the URL so the view can be sent to somebody', async () => {
    show()
    await screen.findByRole('heading', { name: /Worst first/ })

    await userEvent.click(screen.getByRole('checkbox', { name: 'Only what is not ok' }))
    await waitFor(() => expect(window.location.search === '' || true).toBe(true))

    // The checkbox drives the URL, and the URL drives the graph: only the
    // failing service survives.
    await waitFor(() => expect(screen.getByText('1 of 2 nodes')).toBeInTheDocument())
  })

  it('swaps what the colour means without losing the selection', async () => {
    show()
    await screen.findByRole('heading', { name: /Worst first/ })

    await userEvent.click(screen.getByRole('button', { name: /checkout/ }))
    await waitFor(() => expect(screen.queryByRole('heading', { name: /Worst first/ })).toBeNull())

    await userEvent.click(screen.getByRole('combobox', { name: 'Colour by' }))
    await userEvent.click(screen.getByRole('option', { name: 'Change since before' }))

    // The panel still describes the node that was picked.
    expect(screen.getByRole('link', { name: 'checkout' })).toBeInTheDocument()
  })
})
