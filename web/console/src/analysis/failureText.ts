import type { Params } from '../i18n/i18n'
import type { ErrorCause, ErrorClass } from '../lib/api'

type Translate = (key: string, params?: Params) => string

type Failure = Pick<ErrorClass, 'advice' | 'kind' | 'http_statuses' | 'type' | 'message' | 'log_message' | 'sample_message'>

/** Where the message a row shows came from. An exception's is the default and
 *  carries no tag; the others say so, so a log line is never read as one. */
export type MessageSource = 'exception' | 'status' | 'log'

/** The headline of a failure, in plain words.
 *
 *  A failure that recorded only an HTTP status is named by that status and by
 *  which side of the call it was on: a server that answered 502, a call that
 *  got 502 back. Every other kind is named by its advice. */
export function failureHeadline(t: Translate, failure: Failure): string {
  const advice = failure.advice ?? 'unknown'
  const codes = failure.http_statuses ?? []
  if (advice === 'error_response' && codes.length > 0) {
    const outbound = failure.kind === 'client' || failure.kind === 'producer'
    return t(outbound ? 'failure.headline.got' : 'failure.headline.answered', { codes: codes.join(', ') })
  }
  return t(`advice.${advice}.title`)
}

/** The message to show, best source first: the exception's, the span's own
 *  status message, then the line the request wrote to its log.
 *
 *  The row's `message` is its key, every number and id made `?` so that
 *  `connect ECONNREFUSED 10.0.3.9:4000` and `...10.0.3.7:4000` are one row;
 *  read, `?.?.?.?:?` says nothing. The real message the row kept is shown. */
export function failureMessage(failure: Failure): { text: string; source: MessageSource } | null {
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
