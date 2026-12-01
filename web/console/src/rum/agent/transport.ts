import { type Attrs, type LogRecord, type Span, logsPayload, tracesPayload } from './otlp'

/*
 * Batches records and sends them to the collector's RUM door.
 *
 * Every request is JSON sent as text/plain with the key in the query string:
 * a CORS "simple" request, which needs no preflight, so the last batch of a
 * page that is closing can go through navigator.sendBeacon (which cannot set
 * headers) and every other batch through fetch with keepalive. Both cap a
 * body at 64 KiB, so a batch is split below that.
 */

const MAX_BODY = 60_000
const FLUSH_EVERY_MS = 5_000
const FLUSH_AT = 50
// A page that cannot reach the collector stops queueing here rather than
// growing without bound.
const MAX_QUEUE = 1_000

export interface TransportOptions {
  endpoint: string
  key: string
  resource: () => Attrs
  fetch: typeof fetch
  /** navigator.sendBeacon; a string body goes as text/plain;charset=UTF-8. */
  beacon?: (url: string, body: string) => boolean
}

export class Transport {
  private logs: LogRecord[] = []
  private spans: Span[] = []
  private timer: ReturnType<typeof setTimeout> | undefined

  constructor(private readonly opts: TransportOptions) {}

  addLog(record: LogRecord): void {
    if (this.logs.length >= MAX_QUEUE) return
    this.logs.push(record)
    this.schedule()
  }

  addSpan(span: Span): void {
    if (this.spans.length >= MAX_QUEUE) return
    this.spans.push(span)
    this.schedule()
  }

  /** Whether the agent's own request goes to this URL, so it is never traced. */
  isOwn(url: string): boolean {
    return url.startsWith(this.opts.endpoint + '/v1/rum/')
  }

  private schedule(): void {
    if (this.logs.length + this.spans.length >= FLUSH_AT) {
      this.flush(false)
      return
    }
    this.timer ??= setTimeout(() => this.flush(false), FLUSH_EVERY_MS)
  }

  /** Sends what is queued. unloading uses sendBeacon, which outlives the page. */
  flush(unloading: boolean): void {
    if (this.timer !== undefined) {
      clearTimeout(this.timer)
      this.timer = undefined
    }
    const logs = this.logs
    const spans = this.spans
    this.logs = []
    this.spans = []
    if (logs.length > 0) this.sendChunks('logs', logs, (part) => logsPayload(this.resource(), part), unloading)
    if (spans.length > 0) this.sendChunks('traces', spans, (part) => tracesPayload(this.resource(), part), unloading)
  }

  private resource(): Attrs {
    // The send time lets the collector correct a device clock that is off.
    return { ...this.opts.resource(), 'helios.rum.sent_at': Date.now() }
  }

  private sendChunks<T>(signal: string, items: T[], encode: (part: T[]) => string, unloading: boolean): void {
    let part: T[] = []
    for (const item of items) {
      part.push(item)
      if (part.length > 1 && encode(part).length > MAX_BODY) {
        const last = part.pop() as T
        this.send(signal, encode(part), unloading)
        part = [last]
      }
    }
    if (part.length > 0) {
      const body = encode(part)
      // A single record above the cap is dropped: it would be refused.
      if (body.length <= MAX_BODY) this.send(signal, body, unloading)
    }
  }

  private send(signal: string, body: string, unloading: boolean): void {
    const url = `${this.opts.endpoint}/v1/rum/${signal}?key=${encodeURIComponent(this.opts.key)}`
    try {
      if (unloading && this.opts.beacon) {
        if (this.opts.beacon(url, body)) return
      }
      void this.opts
        .fetch(url, {
          method: 'POST',
          body,
          keepalive: true,
          credentials: 'omit',
          headers: { 'Content-Type': 'text/plain' },
        })
        .catch(() => undefined)
    } catch {
      // A report that cannot be sent is lost; the page must not notice.
    }
  }
}
