import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'

import { App } from '../App'

/*
 * The deploy timeline, end to end: the window query, the day grouping, the
 * kind filter in the URL, and an event that arrives on the stream while the
 * page is open. The last one is the point of the page — a deploy that happens
 * while somebody is watching is the deploy they need to see — so it is tested
 * through the same provider the app uses rather than against the hook.
 */

const now = new Date()

/** Today, far enough back that the row reads as history rather than "just now".
 *  In the first 90 seconds after midnight that would be yesterday, and the
 *  day grouping test would see two yesterdays (CI ran at 00:00:11 once), so
 *  then it is now itself: the day is what the tests read, not the minutes. */
const earlier = (() => {
  const date = new Date(now.getTime() - 90_000)
  return date.toDateString() === now.toDateString() ? date : new Date(now)
})()

/** Yesterday at a fixed hour, so the day heading does not depend on the clock
 *  the test happens to run at. */
const yesterday = (() => {
  const date = new Date(now)
  date.setDate(date.getDate() - 1)
  date.setHours(10, 15, 0, 0)
  return date
})()

const deploy = {
  id: 12,
  kind: 'deploy',
  service: 'checkout',
  environment: 'production',
  version: 'v2.4.1',
  previous_version: 'v2.4.0',
  title: 'Ship the new pricing rules',
  description: 'Replaces the flat fee with the tiered table.',
  author: 'release-bot',
  source: 'github-actions',
  commit_sha: 'a1b2c3d4e5f60718293a',
  links: { 'pull request': 'https://example.invalid/pr/412' },
  occurred_at: earlier.toISOString(),
}

const configChange = {
  id: 11,
  kind: 'config',
  service: 'payment',
  environment: 'production',
  title: 'Raise the connection pool to 64',
  author: 'ikhtiyor',
  occurred_at: yesterday.toISOString(),
}

function stubApi(changes: { status?: number; body: unknown } = { body: { range: { from: '', to: '' }, changes: [deploy, configChange] } }) {
  const urls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      urls.push(url)

      if (url.startsWith('/api/v1/changes')) {
        return new Response(JSON.stringify(changes.body), {
          status: changes.status ?? 200,
          headers: { 'Content-Type': 'application/json' },
        })
      }

      const body = url.startsWith('/api/v1/health')
        ? { status: 'ok', version: 'v2.4.1' }
        : { range: { from: '', to: '' }, services: [] }

      return new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      })
    }),
  )
  return urls
}

/** The stream the console subscribes to. jsdom has no EventSource, so the page
 *  is offline unless a test asks for one. */
class FakeEventSource {
  static instances: FakeEventSource[] = []

  readonly listeners = new Map<string, ((event: MessageEvent<string>) => void)[]>()
  onerror: (() => void) | null = null

  constructor(readonly url: string) {
    FakeEventSource.instances.push(this)
  }

  addEventListener(name: string, handler: (event: MessageEvent<string>) => void) {
    this.listeners.set(name, [...(this.listeners.get(name) ?? []), handler])
  }

  close() {}

  emit(name: string, data: unknown) {
    const event = new MessageEvent(name, { data: JSON.stringify(data) })
    for (const handler of this.listeners.get(name) ?? []) handler(event)
  }
}

function stubStream() {
  FakeEventSource.instances = []
  vi.stubGlobal('EventSource', FakeEventSource)
  return () => FakeEventSource.instances[FakeEventSource.instances.length - 1]!
}

function renderChanges(path = '/changes?range=6h') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <App />
    </MemoryRouter>,
  )
}

afterEach(() => {
  vi.unstubAllGlobals()
})

/*
 * Pay for the lazy route before the assertions start.
 *
 * The console's routes are `lazy` imports, so a test that renders <App /> and
 * then waits for the page is also waiting for Vite to transform that module —
 * once per file, in the first test, inside a `waitFor` that is measuring
 * something else. On a loaded box that is seconds, and what fails is whichever
 * assertion happened to be first. It is the test environment's cost and not
 * the console's: a browser fetches a built chunk of a few kilobytes rather
 * than transforming TypeScript.
 */
beforeAll(async () => {
  await import('./Changes')
})

describe('the deploy timeline', () => {
  it('groups the change log by day, newest first', async () => {
    stubApi()
    renderChanges()

    await waitFor(() => expect(screen.getByText('Ship the new pricing rules')).toBeInTheDocument())

    const days = screen.getAllByRole('heading', { level: 3 })
    expect(days.map((day) => day.textContent)).toEqual(['Today', 'Yesterday'])

    const events = screen.getAllByRole('listitem').filter((item) => item.className.includes('timeline-event'))
    expect(within(events[0]!).getByText('Ship the new pricing rules')).toBeInTheDocument()
    expect(within(events[1]!).getByText('Raise the connection pool to 64')).toBeInTheDocument()
  })

  it('says how a judged deploy went, and why, without being opened first', async () => {
    const user = userEvent.setup()
    stubApi({
      body: {
        range: { from: '', to: '' },
        changes: [
          {
            ...deploy,
            verdict: {
              change_id: 12, service: 'checkout', environment: 'production',
              verdict: 'regressed', method: 'version', base: 'v2.4.0', target: 'v2.4.1',
              operations: [
                { name: 'POST /pay', verdict: 'regressed', reasons: ['p95 900ms, was 200ms'] },
                { name: 'GET /cart', verdict: 'unchanged' },
              ],
              judged_at: earlier.toISOString(),
            },
          },
          configChange,
        ],
      },
    })
    renderChanges()

    const mark = await screen.findByText('Made it worse')
    expect(mark.closest('.deploy-verdict')).toHaveClass('deploy-verdict-regressed')
    // The config change has nothing to judge, so it carries no mark.
    expect(screen.getAllByText(/Made it worse|No change|Better|Too little traffic/)).toHaveLength(1)

    await user.click(screen.getByRole('button', { name: 'More' }))
    expect(screen.getByText('POST /pay')).toBeInTheDocument()
    expect(screen.getByText('p95 900ms, was 200ms')).toBeInTheDocument()
    expect(screen.queryByText('GET /cart')).not.toBeInTheDocument()
  })

  it('shows what a deploy replaced, and who shipped it', async () => {
    stubApi()
    renderChanges()

    await waitFor(() => expect(screen.getByText('v2.4.0 → v2.4.1')).toBeInTheDocument())
    expect(screen.getByText('by release-bot · github-actions · production')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'checkout' })).toHaveAttribute(
      'href',
      expect.stringContaining('/services/checkout'),
    )
  })

  // No pipeline on prod posts its deploys; the version watcher writes the ones
  // the spans show, and the row names that evidence instead of a raw source.
  it('says a deploy was found in the telemetry and links its first trace', async () => {
    const found = {
      id: 13,
      kind: 'deploy',
      service: 'edgeproof-api',
      environment: 'production',
      version: '9c41e0aa',
      previous_version: '17b8df8c',
      source: 'telemetry',
      metadata: { detected_from: 'service.version', first_trace_id: '4bf92f3577b34da6a3ce929d0e0e4736' },
      occurred_at: earlier.toISOString(),
    }
    stubApi({ body: { range: { from: '', to: '' }, changes: [found] } })
    renderChanges()

    await waitFor(() => expect(screen.getByText('17b8df8c → 9c41e0aa')).toBeInTheDocument())
    expect(screen.getByText(/No pipeline reported it: Helios saw the first span with this version/)).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'first trace' })).toHaveAttribute(
      'href',
      expect.stringContaining('/traces/4bf92f3577b34da6a3ce929d0e0e4736'),
    )
    // The raw source is not printed beside the environment.
    expect(screen.getByText('production')).toBeInTheDocument()
  })

  it('keeps the commit and the links out of the way until they are asked for', async () => {
    const user = userEvent.setup()
    stubApi()
    renderChanges()

    await waitFor(() => expect(screen.getByRole('button', { name: 'More' })).toBeInTheDocument())
    expect(screen.queryByText('Replaces the flat fee with the tiered table.')).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'More' }))

    expect(screen.getByText('Replaces the flat fee with the tiered table.')).toBeInTheDocument()
    expect(screen.getByText('commit a1b2c3d4e5f6')).toBeInTheDocument()
    // Out of the console is out of our control: new tab, no referrer.
    expect(screen.getByRole('link', { name: 'pull request' })).toHaveAttribute('rel', 'noreferrer noopener')
  })

  /*
   * The filters were a titled panel wrapping one row of buttons, above a
   * titled panel wrapping the list — so a window with no deploys in it read as
   * two empty things rather than one. The row is a named group now and the
   * page has one panel.
   */
  it('offers its filters as a row rather than as a panel of their own', async () => {
    stubApi()
    renderChanges()

    const filters = await screen.findByRole('group', { name: 'What kind of change to show' })
    expect(within(filters).getByRole('button', { name: 'Everything' })).toBeInTheDocument()
    expect(screen.queryByRole('heading', { name: 'Filter' })).not.toBeInTheDocument()
  })

  it('puts the kind filter in the URL and asks the API for it', async () => {
    const user = userEvent.setup()
    const urls = stubApi()
    renderChanges()

    // "Deploy", not `deploy`: the kinds are the API's identifiers and the
    // buttons are words, in whatever language the console is being read in.
    await waitFor(() => expect(screen.getByRole('button', { name: 'Deploy' })).toBeInTheDocument())
    await user.click(screen.getByRole('button', { name: 'Deploy' }))

    await waitFor(() => expect(urls.some((url) => url.includes('kind=deploy'))).toBe(true))
    expect(screen.getByRole('button', { name: 'Deploy' })).toHaveAttribute('aria-pressed', 'true')

    // Clicking it again is how an operator gets back to everything.
    await user.click(screen.getByRole('button', { name: 'Deploy' }))
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Everything' })).toHaveAttribute('aria-pressed', 'true'),
    )
  })

  it('merges a deploy that lands while the page is open', async () => {
    const latest = stubStream()
    stubApi()
    renderChanges()

    await waitFor(() => expect(screen.getByText('Ship the new pricing rules')).toBeInTheDocument())
    expect(screen.getByText('2 changes')).toBeInTheDocument()

    act(() => latest().emit('hello', { version: 'test', changes: true }))
    await waitFor(() => expect(screen.getByText('live')).toBeInTheDocument())

    act(() =>
      latest().emit('changes', {
        changes: [
          {
            id: 13,
            kind: 'rollback',
            service: 'payment',
            environment: 'production',
            version: 'v9.0.0',
            title: 'Roll back the pool change',
            occurred_at: new Date().toISOString(),
          },
        ],
      }),
    )

    await waitFor(() => expect(screen.getByText('Roll back the pool change')).toBeInTheDocument())
    expect(screen.getByText('3 changes')).toBeInTheDocument()
  })

  it('does not merge an event the current filter excludes', async () => {
    const latest = stubStream()
    stubApi()
    renderChanges('/changes?range=6h&kind=deploy')

    await waitFor(() => expect(screen.getByText('Ship the new pricing rules')).toBeInTheDocument())

    act(() =>
      latest().emit('changes', {
        changes: [
          {
            id: 14,
            kind: 'config',
            service: 'payment',
            environment: 'production',
            title: 'Something the filter hides',
            occurred_at: new Date().toISOString(),
          },
        ],
      }),
    )

    await waitFor(() => expect(screen.queryByText('Something the filter hides')).not.toBeInTheDocument())
  })

  it('explains a server with no change log instead of showing an error', async () => {
    stubApi({
      status: 503,
      body: { error: { code: 'unavailable', message: 'no change log configured' } },
    })
    renderChanges()

    expect(await screen.findByText('No change log on this server')).toBeInTheDocument()
    expect(screen.queryByText('Could not load this view')).not.toBeInTheDocument()
  })

  it('says nothing changed rather than leaving the panel blank', async () => {
    stubApi({ body: { range: { from: '', to: '' }, changes: [] } })
    renderChanges()

    expect(await screen.findByText('No change recorded in this window')).toBeInTheDocument()
  })
})
