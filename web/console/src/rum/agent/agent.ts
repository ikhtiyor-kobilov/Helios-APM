import { type Metric, onCLS, onFCP, onINP, onLCP, onTTFB } from 'web-vitals'

import {
  type Attrs,
  epochOf,
  nanos,
  randomHex,
  SEVERITY_ERROR,
  SEVERITY_INFO,
  SPAN_KIND_CLIENT,
  STATUS_ERROR,
  stripQuery,
  toKeyValues,
} from './otlp'
import { Sessions } from './session'
import { Transport } from './transport'
import { VERSION } from './version'

/*
 * The HELIOS browser agent: real user monitoring, as a classic APM's adrum.js.
 *
 * It reports what the person in front of the page lived through — the page
 * load and its timings, route changes, Core Web Vitals, script errors, and
 * every fetch and XHR as a client span whose traceparent makes the server's
 * span its child — and nothing it did not measure. It never throws into the
 * page: every hook is guarded, and a failure inside the agent costs a report,
 * not the host page's behaviour.
 */

export interface RumConfig {
  /** The HELIOS collector's origin, e.g. https://apm.example.com. */
  endpoint: string
  /** The RUM app's public key (hrum_...). */
  key: string
  /** The app's version, as the build knows it. */
  version?: string
  environment?: string
  /** Share of sessions reported, 0 < r <= 1. Default 1. */
  sampleRate?: number
  /**
   * Origins (or patterns) whose requests carry traceparent. The page's own
   * origin always does. Another origin only when listed: adding the header
   * to a server that does not allow it in CORS would break the request.
   */
  propagateTo?: (string | RegExp)[]
  /** Errors whose message matches are not reported (browser extensions, ...). */
  ignoreErrors?: (string | RegExp)[]
}

const MAX_ERRORS_PER_VIEW = 25
const MAX_SAME_ERROR = 3

export interface RumAgent {
  setUser(id: string | undefined): void
  setAttribute(key: string, value: string | number | boolean | undefined): void
  addError(error: unknown, attributes?: Attrs): void
  flush(): void
  stop(): void
}

interface View {
  id: string
  path: string
}

export function startAgent(config: RumConfig, win: Window & typeof globalThis = window): RumAgent | undefined {
  try {
    return new Agent(config, win)
  } catch {
    return undefined
  }
}

class Agent implements RumAgent {
  private readonly sessions: Sessions
  private readonly transport: Transport
  private readonly endpoint: string
  private readonly propagate: (string | RegExp)[]
  private readonly ignore: (string | RegExp)[]
  private readonly attributes: Attrs = {}
  private readonly undo: (() => void)[] = []
  private view: View
  private initialView: View
  private errorsInView = 0
  private seenErrors = new Map<string, number>()
  private pageViewSent = false
  private readonly originalFetch: typeof fetch

  constructor(
    config: RumConfig,
    private readonly win: Window & typeof globalThis,
  ) {
    if (!config.key || !config.endpoint) throw new Error('helios-rum: endpoint and key are required')
    this.endpoint = config.endpoint.replace(/\/+$/, '')
    this.propagate = config.propagateTo ?? []
    this.ignore = config.ignoreErrors ?? []
    const rate = config.sampleRate ?? 1
    this.sessions = new Sessions(rate > 0 && rate <= 1 ? rate : 1)
    this.originalFetch = win.fetch.bind(win)
    this.transport = new Transport({
      endpoint: this.endpoint,
      key: config.key,
      fetch: this.originalFetch,
      beacon: win.navigator.sendBeacon ? (url, body) => win.navigator.sendBeacon(url, body) : undefined,
      resource: () => ({
        'service.version': config.version,
        'deployment.environment.name': config.environment,
        'telemetry.sdk.name': 'helios-rum',
        'telemetry.sdk.language': 'webjs',
        'telemetry.sdk.version': VERSION,
        'browser.language': win.navigator.language,
      }),
    })

    this.view = { id: randomHex(8), path: this.path() }
    this.initialView = this.view
    if (!this.sampled()) return

    // Each part on its own: a browser without one API loses that report only.
    for (const watch of [
      () => this.watchPageLoad(),
      () => this.watchVitals(),
      () => this.watchErrors(),
      () => this.watchHistory(),
      () => this.wrapFetch(),
      () => this.wrapXHR(),
      () => this.watchHide(),
    ]) {
      this.guard(watch)
    }
  }

  // --- public ---------------------------------------------------------------

  setUser(id: string | undefined): void {
    this.sessions.setUser(id)
  }

  setAttribute(key: string, value: string | number | boolean | undefined): void {
    this.attributes[key] = value
  }

  addError(error: unknown, attributes?: Attrs): void {
    this.guard(() => this.reportError(error, 'handled', attributes))
  }

  flush(): void {
    this.transport.flush(false)
  }

  stop(): void {
    for (const fn of this.undo.splice(0)) this.guard(fn)
    this.transport.flush(false)
  }

  // --- context --------------------------------------------------------------

  private sampled(): boolean {
    return this.sessions.touch().sampled
  }

  private path(): string {
    return stripQuery(this.win.location.pathname || '/')
  }

  /** What every record carries: session, view, page, user, custom attributes. */
  private context(view: View = this.view): Attrs {
    const s = this.sessions.touch()
    return {
      ...this.attributes,
      'session.id': s.id,
      'enduser.id': s.user,
      'helios.rum.view.id': view.id,
      'url.path': view.path,
    }
  }

  private event(name: string, attrs: Attrs, atEpochMs = Date.now(), extra: { traceId?: string; spanId?: string; severity?: number } = {}): void {
    if (!this.sessions.touch().sampled) return
    if (this.sessions.takeStarted()) {
      this.transport.addLog({
        timeUnixNano: nanos(atEpochMs),
        observedTimeUnixNano: nanos(Date.now()),
        eventName: 'session.start',
        severityNumber: SEVERITY_INFO,
        attributes: toKeyValues(this.context()),
      })
    }
    this.transport.addLog({
      timeUnixNano: nanos(atEpochMs),
      observedTimeUnixNano: nanos(Date.now()),
      eventName: name,
      severityNumber: extra.severity ?? SEVERITY_INFO,
      traceId: extra.traceId,
      spanId: extra.spanId,
      attributes: toKeyValues(attrs),
    })
  }

  private guard(fn: () => void): void {
    try {
      fn()
    } catch {
      // The agent's failure is never the page's.
    }
  }

  private listen<K extends keyof WindowEventMap>(type: K, fn: (e: WindowEventMap[K]) => void, capture = false): void {
    const handler = (e: WindowEventMap[K]) => this.guard(() => fn(e))
    this.win.addEventListener(type, handler, capture)
    this.undo.push(() => this.win.removeEventListener(type, handler, capture))
  }

  // --- page load ------------------------------------------------------------

  private watchPageLoad(): void {
    const send = () => this.guard(() => this.sendPageView())
    if (this.win.document.readyState === 'complete') {
      setTimeout(send, 0)
    } else {
      // After load has finished: loadEventEnd is set only once its handlers ran.
      this.listen('load', () => setTimeout(send, 0))
    }
  }

  private sendPageView(): void {
    if (this.pageViewSent) return
    this.pageViewSent = true
    const nav = this.win.performance.getEntriesByType?.('navigation')[0] as PerformanceNavigationTiming | undefined
    const attrs: Attrs = { ...this.context(this.initialView) }
    if (nav) {
      const ms = (v: number) => (v > 0 ? Math.round(v) : undefined)
      attrs['helios.rum.navigation.type'] = nav.type
      attrs['helios.rum.timing.dns_ms'] = Math.round(nav.domainLookupEnd - nav.domainLookupStart)
      attrs['helios.rum.timing.connect_ms'] = Math.round(nav.connectEnd - nav.connectStart)
      if (nav.secureConnectionStart > 0) {
        attrs['helios.rum.timing.tls_ms'] = Math.round(nav.connectEnd - nav.secureConnectionStart)
      }
      attrs['helios.rum.timing.ttfb_ms'] = ms(nav.responseStart)
      attrs['helios.rum.timing.response_ms'] = Math.round(nav.responseEnd - nav.responseStart)
      attrs['helios.rum.timing.dom_interactive_ms'] = ms(nav.domInteractive)
      attrs['helios.rum.timing.dom_complete_ms'] = ms(nav.domComplete)
      attrs['helios.rum.timing.load_ms'] = ms(nav.loadEventEnd)
      if (nav.transferSize > 0) attrs['helios.rum.transfer_bytes'] = nav.transferSize
    }
    // A server that rendered the page can name its trace in
    // <meta name="traceparent">, joining the page to the request that made it.
    const meta = this.win.document.querySelector('meta[name="traceparent"]')?.getAttribute('content') ?? ''
    const m = /^00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}$/.exec(meta)
    this.event('browser.page_view', attrs, this.win.performance.timeOrigin, m ? { traceId: m[1], spanId: m[2] } : {})
  }

  // --- vitals -------------------------------------------------------------------

  private watchVitals(): void {
    const report = (metric: Metric) =>
      this.guard(() => {
        // Vitals measure the page as loaded, so they belong to its first view.
        this.event('browser.web_vital', {
          ...this.context(this.initialView),
          'browser.web_vital.name': metric.name.toLowerCase(),
          'browser.web_vital.value': metric.value,
          'browser.web_vital.delta': metric.delta,
          'browser.web_vital.id': metric.id,
          'browser.web_vital.rating': metric.rating,
          'browser.web_vital.navigation_type': metric.navigationType,
        })
      })
    onLCP(report)
    onINP(report)
    onCLS(report)
    onFCP(report)
    onTTFB(report)
  }

  // --- errors ---------------------------------------------------------------------

  private watchErrors(): void {
    this.listen('error', (e: ErrorEvent) => {
      // A failed <img> or <script> fires here too, without a message; only
      // script errors are reported.
      if (!(e instanceof ErrorEvent) || (!e.message && !e.error)) return
      this.reportError(e.error ?? e.message, 'uncaught', undefined, e)
    })
    this.listen('unhandledrejection', (e: PromiseRejectionEvent) => {
      this.reportError(e.reason, 'unhandledrejection')
    })
  }

  private reportError(error: unknown, kind: string, extra?: Attrs, event?: ErrorEvent): void {
    let type = 'Error'
    let message = ''
    let stack = ''
    if (error instanceof Error) {
      type = error.name || 'Error'
      message = error.message
      stack = error.stack ?? ''
    } else if (typeof error === 'string') {
      message = error
    } else {
      try {
        message = JSON.stringify(error) ?? String(error)
      } catch {
        message = String(error)
      }
    }
    if (kind === 'unhandledrejection' && !(error instanceof Error)) type = 'UnhandledRejection'
    if (!stack && event?.filename) stack = `${type}: ${message}\n    at ${event.filename}:${event.lineno}:${event.colno}`
    if (!message && !stack) return
    if (this.ignore.some((p) => (typeof p === 'string' ? message.includes(p) : p.test(message)))) return

    const key = `${type}|${message}|${stack.split('\n')[1] ?? ''}`
    const seen = this.seenErrors.get(key) ?? 0
    if (seen >= MAX_SAME_ERROR || this.errorsInView >= MAX_ERRORS_PER_VIEW) return
    this.seenErrors.set(key, seen + 1)
    this.errorsInView++

    this.event(
      'exception',
      {
        ...this.context(),
        ...extra,
        'exception.type': type,
        'exception.message': message.slice(0, 2000),
        'exception.stacktrace': stack.slice(0, 16000),
        'helios.rum.error.kind': kind,
      },
      Date.now(),
      { severity: SEVERITY_ERROR },
    )
  }

  // --- route changes -----------------------------------------------------------

  private watchHistory(): void {
    const history = this.win.history
    const onChange = () =>
      this.guard(() => {
        const path = this.path()
        if (path === this.view.path) return
        const from = this.view.path
        this.view = { id: randomHex(8), path }
        this.errorsInView = 0
        this.seenErrors.clear()
        this.event('browser.route_change', { ...this.context(), 'helios.rum.route.from': from })
      })
    for (const method of ['pushState', 'replaceState'] as const) {
      const original = history[method]
      history[method] = function (this: History, ...args: Parameters<History['pushState']>) {
        const result = original.apply(this, args)
        onChange()
        return result
      }
      this.undo.push(() => {
        history[method] = original
      })
    }
    this.listen('popstate', onChange)
  }

  // --- requests ----------------------------------------------------------------

  private shouldPropagate(url: URL): boolean {
    if (url.origin === this.win.location.origin) return true
    return this.propagate.some((p) => (typeof p === 'string' ? url.href.startsWith(p) : p.test(url.href)))
  }

  private span(
    method: string,
    url: URL,
    traceId: string,
    spanId: string,
    start: number,
    end: number,
    status: number,
    failure?: string,
  ): void {
    if (!this.sessions.touch().sampled) return
    const failed = status === 0 || status >= 400
    this.transport.addSpan({
      traceId,
      spanId,
      name: method,
      kind: SPAN_KIND_CLIENT,
      startTimeUnixNano: nanos(epochOf(start)),
      endTimeUnixNano: nanos(epochOf(end)),
      attributes: toKeyValues({
        ...this.context(),
        'http.request.method': method,
        'url.full': stripQuery(url.href),
        'server.address': url.hostname,
        'server.port': url.port ? Number(url.port) : undefined,
        'http.response.status_code': status > 0 ? status : undefined,
        'error.type': failure ?? (status >= 400 ? String(status) : undefined),
      }),
      status: failed ? { code: STATUS_ERROR, message: failure } : undefined,
    })
  }

  private wrapFetch(): void {
    const win = this.win
    const original = win.fetch
    const agent = this
    const wrapped = function (this: unknown, input: RequestInfo | URL, init?: RequestInit): Promise<Response> {
      let url: URL
      let method: string
      try {
        const raw = input instanceof Request ? input.url : String(input)
        url = new URL(raw, win.location.href)
        method = (init?.method ?? (input instanceof Request ? input.method : 'GET')).toUpperCase()
        if (agent.transport.isOwn(url.href) || !agent.sessions.touch().sampled) {
          return original.call(win, input, init)
        }
      } catch {
        return original.call(win, input, init)
      }
      const traceId = randomHex(16)
      const spanId = randomHex(8)
      if (agent.shouldPropagate(url)) {
        try {
          const headers = new Headers(init?.headers ?? (input instanceof Request ? input.headers : undefined))
          headers.set('traceparent', `00-${traceId}-${spanId}-01`)
          init = { ...init, headers }
        } catch {
          // Headers that cannot be copied are left alone.
        }
      }
      const start = win.performance.now()
      return original.call(win, input, init).then(
        (response) => {
          agent.guard(() => agent.span(method, url, traceId, spanId, start, win.performance.now(), response.status))
          return response
        },
        (error: unknown) => {
          agent.guard(() =>
            agent.span(method, url, traceId, spanId, start, win.performance.now(), 0,
              error instanceof Error && error.name === 'AbortError' ? 'aborted' : 'network_error'),
          )
          throw error
        },
      )
    }
    win.fetch = wrapped as typeof fetch
    this.undo.push(() => {
      win.fetch = original
    })
  }

  private wrapXHR(): void {
    const proto = this.win.XMLHttpRequest?.prototype
    if (!proto) return
    const open = proto.open
    const send = proto.send
    const agent = this
    type Tracked = XMLHttpRequest & { __heliosRum?: { method: string; url: URL } }
    proto.open = function (this: Tracked, method: string, url: string | URL, ...rest: unknown[]) {
      agent.guard(() => {
        this.__heliosRum = { method: method.toUpperCase(), url: new URL(String(url), agent.win.location.href) }
      })
      return (open as (...a: unknown[]) => void).call(this, method, url, ...rest)
    } as typeof proto.open
    proto.send = function (this: Tracked, body?: Document | XMLHttpRequestBodyInit | null) {
      const info = this.__heliosRum
      if (info && !agent.transport.isOwn(info.url.href) && agent.sessions.touch().sampled) {
        const traceId = randomHex(16)
        const spanId = randomHex(8)
        agent.guard(() => {
          if (agent.shouldPropagate(info.url)) this.setRequestHeader('traceparent', `00-${traceId}-${spanId}-01`)
        })
        const start = agent.win.performance.now()
        this.addEventListener('loadend', () =>
          agent.guard(() =>
            agent.span(info.method, info.url, traceId, spanId, start, agent.win.performance.now(), this.status,
              this.status === 0 ? 'network_error' : undefined),
          ),
        )
      }
      return send.call(this, body)
    }
    this.undo.push(() => {
      proto.open = open
      proto.send = send
    })
  }

  // --- leaving -------------------------------------------------------------------

  private watchHide(): void {
    const leave = () => {
      // A page closed before it loaded still counts as a page view, with no
      // load time.
      this.sendPageView()
      this.transport.flush(true)
    }
    const doc = this.win.document
    const onVisibility = () =>
      this.guard(() => {
        if (doc.visibilityState === 'hidden') leave()
      })
    doc.addEventListener('visibilitychange', onVisibility)
    this.undo.push(() => doc.removeEventListener('visibilitychange', onVisibility))
    this.listen('pagehide', leave)
  }
}
