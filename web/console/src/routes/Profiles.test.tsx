import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import { MemoryRouter } from 'react-router'

import { AuthProvider } from '../auth/AuthProvider'
import { QueryProvider } from '../state/query'
import { explain, Profiles } from './Profiles'
import { optionLabels, pickOption } from '../test/select'

/*
 * The profile page, through what it is for: choosing a measurement that
 * actually has samples, and reading one fetch two ways.
 */

function jsonResponse(status: number, body: unknown): Response {
  return { ok: status < 400, status, statusText: String(status), json: async () => body } as Response
}

let urls: string[]

function stub(handlers: { match: string; body: unknown }[]) {
  urls = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      urls.push(url)
      if (url.includes('/auth/me')) {
        return jsonResponse(200, {
          user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
          permissions: ['telemetry:read'],
          scope: { mode: 'all', services: [] },
          auth_enabled: true,
        })
      }
      for (const handler of handlers) {
        if (url.includes(handler.match)) return jsonResponse(200, handler.body)
      }
      return jsonResponse(200, {})
    }),
  )
}

function summary(service: string, type: string, sampleType: string, unit = 'nanoseconds') {
  return {
    service,
    environment: 'production',
    profile_type: type,
    sample_type: sampleType,
    unit,
    samples: 4096,
    last_seen: '2026-09-06T10:00:00Z',
  }
}

const CATALOGUE = {
  range: {},
  types: [
    summary('checkout', 'cpu', 'samples', 'count'),
    summary('checkout', 'heap', 'inuse_space', 'bytes'),
    summary('checkout', 'heap', 'alloc_objects', 'count'),
    summary('payments', 'cpu', 'samples', 'count'),
  ],
}

const GRAPH = {
  service: 'checkout',
  profile_type: 'cpu',
  sample_type: 'samples',
  unit: 'count',
  total: 1000,
  shown: 2,
  truncated: false,
  rows: [
    { stack: ['main', 'serve', 'encodeJSON'], value: 700 },
    { stack: ['main', 'serve', 'query'], value: 300 },
  ],
}

function renderProfiles() {
  return render(
    <MemoryRouter initialEntries={['/profiles']}>
      <AuthProvider>
        <QueryProvider>
          <Profiles />
        </QueryProvider>
      </AuthProvider>
    </MemoryRouter>,
  )
}

describe('Profiles', () => {
  beforeEach(() => {
    stub([
      { match: '/profiles/types', body: CATALOGUE },
      { match: '/profiles/flamegraph', body: GRAPH },
      { match: '/services', body: { range: {}, services: [{ name: 'checkout' }] } },
    ])
  })

  afterEach(() => vi.unstubAllGlobals())

  it('picks the first measurement in the catalogue so the page is useful with no query string', async () => {
    renderProfiles()

    await waitFor(() => {
      expect(
        urls.some(
          (url) =>
            url.includes('/profiles/flamegraph') &&
            url.includes('service=checkout') &&
            url.includes('type=cpu') &&
            url.includes('sample_type=samples'),
        ),
      ).toBe(true)
    })
  })

  it('offers only the profile types the chosen service actually has', async () => {
    renderProfiles()

    const picker = await screen.findByRole('combobox', { name: 'Profile' })
    await waitFor(() => expect(picker).toHaveTextContent('cpu'))

    // The names alone: each option carries a second line saying what that
    // profile is, so its text content is the name plus the explanation.
    expect(await optionLabels('Profile')).toEqual(['cpu', 'heap'])
  })

  it('re-picks a measurement the chosen profile type does not carry', async () => {
    renderProfiles()

    // The pickers render before the catalogue answers, so waiting for the
    // label alone would race an empty one.
    const profile = await screen.findByRole('combobox', { name: 'Profile' })
    await waitFor(() => expect(profile).toHaveTextContent('cpu'))

    await pickOption('Profile', /^heap/)

    // "samples" belongs to the CPU profile; heap carries neither, so the page
    // must move to one of heap's own rather than ask for a combination that
    // has no rows.
    await waitFor(() =>
      expect(screen.getByRole('combobox', { name: 'Measurement' })).toHaveTextContent(
        'alloc_objects',
      ),
    )
  })

  it('reads one fetch two ways: the tree and the ranking', async () => {
    renderProfiles()

    // The flamegraph's frames and the table's rows come from the same rows,
    // so the ranking must appear without a second request for it.
    expect(await screen.findByRole('tree', { name: 'Flamegraph' })).toBeInTheDocument()
    const table = await screen.findByRole('table')
    expect(within(table).getByText('encodeJSON')).toBeInTheDocument()
    expect(urls.filter((url) => url.includes('/profiles/flamegraph')).length).toBe(1)
  })
})

/*
 * pprof's own vocabulary, explained.
 *
 * `alloc_space` and `inuse_space` are one character apart and mean "everything
 * this process has ever allocated" and "what it is holding right now" — the
 * page used to print both raw and let the reader work it out. The allow-list
 * is the part worth a test: a `t()` on whatever name arrived would put
 * `profiles.type.sampled_cpu.hint` on the screen the first time an exporter
 * sent one of its own.
 */
describe('explain', () => {
  const t = (key: string) => (key === 'profiles.type.heap.hint' ? 'what it holds' : key)

  it('explains a name it knows', () => {
    expect(explain(t, ['heap'], 'type', 'heap')).toBe('what it holds')
  })

  it('says nothing about a name it does not', () => {
    expect(explain(t, ['heap'], 'type', 'sampled_cpu')).toBeUndefined()
  })
})
