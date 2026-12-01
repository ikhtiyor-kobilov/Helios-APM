import type { Params } from '../i18n/i18n'
import type { ErrorCause, ErrorClass } from '../lib/api'

type Translate = (key: string, params?: Params) => string

type Failure = Pick<ErrorClass, 'advice' | 'kind' | 'http_statuses' | 'type' | 'message' | 'log_message' | 'sample_message' | 'source'>

/** Where the message a row shows came from. An exception's is the default and
 *  carries no tag; the others say so, so a log line is never read as one. */
export type MessageSource = 'exception' | 'status' | 'log'

/** The headline of a failure: what the service itself recorded.
 *
 *  As an error tracker names an issue, by the exception's own type
 *  (`TypeError`, `httpx.ConnectTimeout`), with its message under it word for
 *  word. A failure with no exception is named by its HTTP status and by which
 *  side of the call it was on, or by the span's own status message. Only a
 *  failure that recorded none of these falls back to its advice's title. A
 *  sentence written about the error is not the error: the reader searches
 *  logs, code and the web with what the service said. */
export function failureHeadline(t: Translate, failure: Failure): string {
  if (failure.type) return failure.type
  const advice = failure.advice ?? 'unknown'
  const codes = failure.http_statuses ?? []
  if (advice === 'error_response' && codes.length > 0) {
    const outbound = failure.kind === 'client' || failure.kind === 'producer'
    return t(outbound ? 'failure.headline.got' : 'failure.headline.answered', { codes: codes.join(', ') })
  }
  // A span's status message, or a line no failed span is behind: what the
  // service said is the name.
  const shown = failureMessage(failure)
  if (shown?.source === 'status' || (shown && failure.source === 'log')) return shown.text
  return t(`advice.${advice}.title`)
}

/** The message to show, best source first: the exception's, the span's own
 *  status message, then the line the request wrote to its log.
 *
 *  The row's `message` is its key, every number and id made `?` so that
 *  `connect ECONNREFUSED 10.0.3.9:4000` and `...10.0.3.7:4000` are one row;
 *  read, `?.?.?.?:?` says nothing. The real message the row kept is shown. */
export function failureMessage(failure: Pick<Failure, 'type' | 'message' | 'log_message' | 'sample_message' | 'source'>): { text: string; source: MessageSource } | null {
  // A row read from the log alone: its message is the line's.
  if (failure.source === 'log' && failure.message) return { text: failure.sample_message || failure.message, source: 'log' }
  if (failure.message) return { text: failure.sample_message || failure.message, source: failure.type ? 'exception' : 'status' }
  if (failure.log_message) return { text: failure.log_message, source: 'log' }
  return null
}

/** What a symptom's cause was: its type and real message, the type once when
 *  the message already names it (`ECONNREFUSED connect ECONNREFUSED ...`). */
export function causeText(cause: Pick<ErrorCause, 'type' | 'message' | 'sample_message'>): string {
  const type = cause.type ?? ''
  const text = cause.sample_message || cause.message || ''
  if (!type || text.includes(type)) return text || type
  return text ? `${type}: ${text}` : type
}

/** Where a failure was thrown, as shown: a runtime's or a library's own frame
 *  keeps its file and line (`node:net:2083`); the internal function after it
 *  (`TCPConnectWrap.afterConnect [as oncomplete]`) says nothing to the reader
 *  and stays in the stack. The application's own frame is shown whole. */
export function shownPlace(location: string, inLibrary?: boolean): string {
  return inLibrary ? (location.split(' · ')[0] ?? location) : location
}

// A network code the failure's plain sentence named (`say.failure.refused.at`
// → `refused`): each has one meaning, so its reasons and steps are its own.
const NET_CODE = /^say\.failure\.([a-z_]+?)(?:\.at)?$/

/** One part of what to say about a failure (`why`, `fix1`, `verify`), or
 *  undefined when that part is not written (where the steps end).
 *
 *  A failure whose plain sentence named a network code is told in that code's
 *  words, all of them: a refused connection is a host that answered with
 *  nothing on the port, not "down, restarting, elsewhere or blocked". Steps
 *  are never mixed from two sets; the code's are used whole when it has any. */
export function adviceText(t: Translate, failure: Pick<ErrorClass, 'advice' | 'plain'>, part: string): string | undefined {
  const code = NET_CODE.exec(failure.plain?.key ?? '')?.[1]
  const net = code && code !== 'peer' ? `advice.net.${code}` : ''
  // A key nobody wrote comes back as itself.
  const prefix = net && t(`${net}.why`) !== `${net}.why` ? net : `advice.${failure.advice ?? 'unknown'}`
  const key = `${prefix}.${part}`
  const text = t(key)
  return text === key ? undefined : text
}
