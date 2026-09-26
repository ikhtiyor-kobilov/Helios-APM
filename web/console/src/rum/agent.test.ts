import { readFileSync } from 'node:fs'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

/*
 * The browser agent the monitored site loads from /rum.js. It is plain
 * JavaScript with no build step, so it is tested the way a browser runs it:
 * the file's text, evaluated with a <script> element as its currentScript.
 */

const SOURCE = readFileSync(`${process.cwd()}/public/rum.js`, 'utf8')

interface Sent {
  url: string
  init: RequestInit
}

let sent: Sent[]
let appFetch: ReturnType<typeof vi.fn>

function load(data: Record<string, string>) {
  const script = document.createElement('script')
  for (const [k, v] of Object.entries(data)) script.dataset[k] = v
  Object.defineProperty(document, 'currentScript', { value: script, configurable: true })
  new Function(SOURCE)()
}

function spansSent() {
  return sent
    .filter((s) => s.url.endsWith('/v1/traces'))
    .flatMap((s) => {
      const body = JSON.parse(String(s.init.body))
      return body.resourceSpans[0].scopeSpans[0].spans as {
        name: string
        kind: number
        traceId: string
        spanId: string
        parentSpanId?: string
        status: { code: number; message?: string }
        attributes: { key: string; value: { stringValue: string } }[]
        events?: { name: string; attributes: { key: string; value: { stringValue: string } }[] }[]
      }[]
    })
}

function attr(span: { attributes: { key: string; value: { stringValue: string } }[] }, key: string) {
  return span.attributes.find((a) => a.key === key)?.value.stringValue
}

beforeEach(() => {
  sent = []
  appFetch = vi.fn(async (url: string, init: RequestInit) => {
    sent.push({ url: String(url), init: init ?? {} })
    return { status: 200 } as Response
  })
  vi.stubGlobal('fetch', appFetch)
  delete (window as unknown as Record<string, unknown>).__heliosRum
  sessionStorage.clear()
  window.history.replaceState(null, '', '/orders/8412')
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('the RUM agent', () => {
  it('sends the page view under its page, not its URL, with the service as a resource', async () => {
    load({ endpoint: 'https://helios.example.com:4318/', service: 'shop-web', env: 'production' })
    ;(window as unknown as { __heliosRumFlush: () => void }).__heliosRumFlush()

    const [view] = spansSent()
    expect(view.name).toBe('/orders/:id')
    expect(view.kind).toBe(2)
    expect(attr(view, 'rum.page')).toBe('/orders/:id')
    expect(view.status.code).toBe(1)

    const body = JSON.parse(String(sent[0].init.body))
    const resource = body.resourceSpans[0].resource.attributes
    expect(resource).toContainEqual({ key: 'service.name', value: { stringValue: 'shop-web' } })
    expect(resource).toContainEqual({ key: 'helios.rum', value: { stringValue: 'true' } })
    expect(sent[0].url).toBe('https://helios.example.com:4318/v1/traces')
    expect(sent[0].init.credentials).toBe('omit')
  })

  it('files a script error as an exception and marks the page it broke', async () => {
    load({ endpoint: 'https://helios.example.com:4318', service: 'shop-web' })
    window.dispatchEvent(
      new ErrorEvent('error', { message: 'x is undefined', error: new TypeError('x is undefined') }),
    )
    ;(window as unknown as { __heliosRumFlush: () => void }).__heliosRumFlush()

    const spans = spansSent()
    const error = spans.find((s) => s.name === 'script error')!
    expect(error.status.code).toBe(2)
    expect(error.events?.[0].name).toBe('exception')
    expect(attr(error.events![0], 'exception.type')).toBe('TypeError')

    const view = spans.find((s) => s.kind === 2)!
    expect(view.status.code).toBe(2)
    expect(error.parentSpanId).toBe(view.spanId)
  })

  it('puts a traceparent on same-origin calls and on nothing else', async () => {
    load({ endpoint: 'https://helios.example.com:4318', service: 'shop-web' })

    await window.fetch('/api/cart')
    await window.fetch('https://ads.example.net/pixel')

    const sameOrigin = appFetch.mock.calls[0][1] as RequestInit
    const traceparent = new Headers(sameOrigin.headers).get('traceparent')
    expect(traceparent).toMatch(/^00-[0-9a-f]{32}-[0-9a-f]{16}-01$/)
    const thirdParty = appFetch.mock.calls[1][1] as RequestInit | undefined
    expect(thirdParty?.headers ? new Headers(thirdParty.headers).get('traceparent') : null).toBeNull()

    ;(window as unknown as { __heliosRumFlush: () => void }).__heliosRumFlush()
    const call = spansSent().find((s) => s.name === 'GET /api/cart')!
    expect(call.kind).toBe(3)
    expect(traceparent).toContain(call.traceId)
    expect(traceparent).toContain(call.spanId)
  })

  it('does nothing without an endpoint', () => {
    load({ service: 'shop-web' })
    expect((window as unknown as Record<string, unknown>).__heliosRum).toBeUndefined()
  })
})
