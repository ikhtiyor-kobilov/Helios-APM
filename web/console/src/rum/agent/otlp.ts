import { VERSION } from './version'

/*
 * OTLP/JSON shapes, as the collector's /v1/rum door reads them
 * (internal/rum/door.go). Ids are hex, times are nanosecond strings, and an
 * event is a log record with an eventName — OpenTelemetry's own way of
 * sending RUM.
 */

export type AttrValue = string | number | boolean
export type Attrs = Record<string, AttrValue | undefined>

interface KeyValue {
  key: string
  value: { stringValue: string } | { doubleValue: number } | { intValue: string } | { boolValue: boolean }
}

export function toKeyValues(attrs: Attrs): KeyValue[] {
  const out: KeyValue[] = []
  for (const [key, v] of Object.entries(attrs)) {
    if (v === undefined || v === '') continue
    if (typeof v === 'boolean') out.push({ key, value: { boolValue: v } })
    else if (typeof v === 'number') {
      if (!Number.isFinite(v)) continue
      out.push({ key, value: Number.isInteger(v) ? { intValue: String(v) } : { doubleValue: v } })
    } else out.push({ key, value: { stringValue: v } })
  }
  return out
}

/** Nanoseconds since the epoch, as a string, from epoch milliseconds with a fraction. */
export function nanos(epochMs: number): string {
  // ms * 1e6 passes 2^53; BigInt keeps every digit.
  return (BigInt(Math.round(epochMs * 1000)) * 1000n).toString()
}

/** The wall-clock time of a performance.now() reading. */
export function epochOf(perfNow: number): number {
  return performance.timeOrigin + perfNow
}

export function randomHex(bytes: number): string {
  const buf = new Uint8Array(bytes)
  crypto.getRandomValues(buf)
  let s = ''
  for (const b of buf) s += b.toString(16).padStart(2, '0')
  // An all-zero id is invalid in W3C trace context.
  return /^0+$/.test(s) ? randomHex(bytes) : s
}

export interface LogRecord {
  timeUnixNano: string
  observedTimeUnixNano: string
  eventName: string
  severityNumber?: number
  traceId?: string
  spanId?: string
  attributes: KeyValue[]
}

export interface Span {
  traceId: string
  spanId: string
  parentSpanId?: string
  name: string
  kind: number
  startTimeUnixNano: string
  endTimeUnixNano: string
  attributes: KeyValue[]
  status?: { code: number; message?: string }
}

export const SPAN_KIND_CLIENT = 3
export const STATUS_ERROR = 2
export const SEVERITY_ERROR = 17
export const SEVERITY_INFO = 9

const SCOPE = { name: 'helios-rum', version: VERSION }

export function logsPayload(resource: Attrs, records: LogRecord[]): string {
  return JSON.stringify({
    resourceLogs: [{ resource: { attributes: toKeyValues(resource) }, scopeLogs: [{ scope: SCOPE, logRecords: records }] }],
  })
}

export function tracesPayload(resource: Attrs, spans: Span[]): string {
  return JSON.stringify({
    resourceSpans: [{ resource: { attributes: toKeyValues(resource) }, scopeSpans: [{ scope: SCOPE, spans }] }],
  })
}

/** Drops a URL's query and fragment: they carry tokens and search terms, never the page. */
export function stripQuery(url: string): string {
  const i = url.search(/[?#]/)
  return i < 0 ? url : url.slice(0, i)
}
