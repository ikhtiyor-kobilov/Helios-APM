import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { type RumAgent, startAgent } from './agent'
import { IDLE_MS, Sessions } from './session'
import { nanos, stripQuery } from './otlp'

const ENDPOINT = 'https://apm.example.com'
const KEY = 'hrum_AAAAAAAAAAAAAAAAAAAAAAAA'

interface Sent {
  url: string
  body: unknown
  via: 'fetch' | 'beacon'
}

function payloads(sent: Sent[], signal: 'logs' | 'traces') {
  return sent.filter((s) => s.url.includes(`/v1/rum/${signal}?key=`)).map((s) => s.body as Record<string, unknown>)
}

type KV = { key: string; value: Record<string, unknown> }
function attr(list: KV[], key: string): unknown {
  const v = list.find((a) => a.key === key)?.value
  return v ? Object.values(v)[0] : undefined
}

function records(sent: Sent[]) {
  return payloads(sent, 'logs').flatMap(
    (p) => (p as { resourceLogs: { scopeLogs: { logRecords: { eventName: string; attributes: KV[] }[] }[] }[] })
      .resourceLogs[0].scopeLogs[0].logRecords,
  )
}

function spans(sent: Sent[]) {
  return payloads(sent, 'traces').flatMap(
    (p) => (p as { resourceSpans: { scopeSpans: { spans: { name: string; traceId: string; spanId: string; attributes: KV[]; status?: { code: number } }[] }[] }[] })
      .resourceSpans[0].scopeSpans[0].spans,
  )
}

describe('helios-rum agent', () => {
  let sent: Sent[]
  let pageFetch: ReturnType<typeof vi.fn>
  let agent: RumAgent | undefined
  const realFetch = window.fetch

  beforeEach(() => {
    localStorage.clear()
    sent = []
    pageFetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input instanceof Request ? input.url : input)
      if (url.includes('/v1/rum/')) {
        sent.push({ url, body: JSON.parse(String(init?.body)), via: 'fetch' })
        return new Response('{}', { status: 200 })
      }
      const status = url.includes('/broken') ? 502 : 200
      return new Response('ok', { status })
    })
    window.fetch = pageFetch as unknown as typeof fetch
    Object.defineProperty(navigator, 'sendBeacon', {
      configurable: true,
      value: vi.fn((url: string, body: string) => {
        sent.push({ url, body: JSON.parse(body), via: 'beacon' })
        return true
      }),
    })
  })

  afterEach(() => {
    agent?.stop()
    agent = undefined
    window.fetch = realFetch
    history.replaceState(null, '', '/')
  })

  it('traces the page’s own requests with traceparent, and not another origin’s', async () => {
    agent = startAgent({ endpoint: ENDPOINT, key: KEY, version: '2.4.1', environment: 'production' })
    await window.fetch('/api/orders/1842?token=secret', { method: 'post' })
    await window.fetch('https://cdn.other.example/lib.js')
    await window.fetch('/broken')
    agent?.flush()

    const own = pageFetch.mock.calls[0][1] as RequestInit
    const header = new Headers(own.headers).get('traceparent') ?? ''
    expect(header).toMatch(/^00-[0-9a-f]{32}-[0-9a-f]{16}-01$/)
    const other = pageFetch.mock.calls[1][1] as RequestInit | undefined
    expect(new Headers(other?.headers).get('traceparent')).toBeNull()

    const s = spans(sent)
    expect(s).toHaveLength(3)
    expect(s[0].name).toBe('POST')
    expect(`00-${s[0].traceId}-${s[0].spanId}-01`).toBe(header)
    expect(attr(s[0].attributes, 'url.full')).toBe('http://localhost:3000/api/orders/1842')
    expect(attr(s[0].attributes, 'http.response.status_code')).toBe('200')
    expect(attr(s[0].attributes, 'session.id')).toMatch(/^[0-9a-f]{32}$/)
    expect(s[2].status?.code).toBe(2)
    // The agent's own requests are never traced.
    expect(sent.every((x) => !JSON.stringify(x.body).includes('/v1/rum/'))).toBe(true)
  })

  it('propagates to a listed origin', async () => {
    agent = startAgent({ endpoint: ENDPOINT, key: KEY, propagateTo: ['https://api.shop.example'] })
    await window.fetch('https://api.shop.example/cart')
    const init = pageFetch.mock.calls[0][1] as RequestInit
    expect(new Headers(init.headers).get('traceparent')).not.toBeNull()
  })

  it('reports script errors with their stack, at most three of one kind', () => {
    agent = startAgent({ endpoint: ENDPOINT, key: KEY, ignoreErrors: [/ResizeObserver/] })
    for (let i = 0; i < 5; i++) {
      const error = new TypeError("Cannot read properties of undefined (reading 'id')")
      window.dispatchEvent(new ErrorEvent('error', { error, message: error.message }))
    }
    window.dispatchEvent(new ErrorEvent('error', { message: 'ResizeObserver loop limit exceeded' }))
    agent?.addError('payment declined')
    agent?.flush()

    const errors = records(sent).filter((r) => r.eventName === 'exception')
    expect(errors).toHaveLength(4)
    expect(attr(errors[0].attributes, 'exception.type')).toBe('TypeError')
    expect(attr(errors[0].attributes, 'helios.rum.error.kind')).toBe('uncaught')
    expect(String(attr(errors[0].attributes, 'exception.stacktrace'))).toContain('TypeError')
    expect(attr(errors[3].attributes, 'exception.message')).toBe('payment declined')
    expect(attr(errors[3].attributes, 'helios.rum.error.kind')).toBe('handled')
  })

  it('opens a new view on a route change', () => {
    agent = startAgent({ endpoint: ENDPOINT, key: KEY })
    history.pushState(null, '', '/orders/7?tab=items')
    history.pushState(null, '', '/orders/7?tab=history') // same path: no new view
    agent?.flush()
    const changes = records(sent).filter((r) => r.eventName === 'browser.route_change')
    expect(changes).toHaveLength(1)
    expect(attr(changes[0].attributes, 'url.path')).toBe('/orders/7')
    expect(attr(changes[0].attributes, 'helios.rum.route.from')).toBe('/')
  })

  it('hands the last batch to sendBeacon as text/plain when the page is hidden', async () => {
    agent = startAgent({ endpoint: ENDPOINT, key: KEY })
    agent?.addError(new Error('late'))
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'hidden' })
    document.dispatchEvent(new Event('visibilitychange'))
    Object.defineProperty(document, 'visibilityState', { configurable: true, value: 'visible' })
    await vi.waitFor(() => expect(sent.some((s) => s.via === 'beacon')).toBe(true))
    const beacon = sent.find((s) => s.via === 'beacon')
    expect(beacon?.url).toBe(`${ENDPOINT}/v1/rum/logs?key=${KEY}`)
    const names = records(sent).map((r) => r.eventName)
    // Hidden before load had been reported: the page view goes too.
    expect(names).toContain('browser.page_view')
    expect(names).toContain('exception')
  })

  it('reports nothing from a session left out of the sample', async () => {
    vi.spyOn(Math, 'random').mockReturnValue(0.99)
    agent = startAgent({ endpoint: ENDPOINT, key: KEY, sampleRate: 0.5 })
    await window.fetch('/api/orders')
    agent?.addError(new Error('x'))
    agent?.flush()
    expect(sent).toHaveLength(0)
    expect(new Headers((pageFetch.mock.calls[0][1] as RequestInit | undefined)?.headers).get('traceparent')).toBeNull()
  })

  it('refuses to start without a key', () => {
    expect(startAgent({ endpoint: ENDPOINT, key: '' })).toBeUndefined()
  })
})

describe('session', () => {
  beforeEach(() => localStorage.clear())

  it('lasts across touches and ends after 30 idle minutes', () => {
    let now = 1_000_000
    const sessions = new Sessions(1, () => now)
    const first = sessions.touch().id
    expect(sessions.takeStarted()).toBe(true)
    now += IDLE_MS - 1000
    expect(sessions.touch().id).toBe(first)
    expect(sessions.takeStarted()).toBe(false)
    now += IDLE_MS + 1
    expect(sessions.touch().id).not.toBe(first)
  })
})

describe('otlp helpers', () => {
  it('keeps every digit of a nanosecond time', () => {
    expect(nanos(1764590400123.456)).toBe('1764590400123456000')
  })
  it('strips query and fragment', () => {
    expect(stripQuery('https://a.example/x?token=1#y')).toBe('https://a.example/x')
  })
})
