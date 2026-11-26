import type { Params } from '../i18n/i18n'
import type { ErrorClass } from '../lib/api'

type Translate = (key: string, params?: Params) => string

type Failure = Pick<ErrorClass, 'advice' | 'kind' | 'http_statuses' | 'type' | 'message' | 'log_message'>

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
 *  status message, then the line the request wrote to its log. */
export function failureMessage(failure: Failure): { text: string; source: MessageSource } | null {
  if (failure.message) return { text: failure.message, source: failure.type ? 'exception' : 'status' }
  if (failure.log_message) return { text: failure.log_message, source: 'log' }
  return null
}
