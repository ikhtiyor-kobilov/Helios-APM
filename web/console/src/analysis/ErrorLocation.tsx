import type { ErrorClass } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { CodeBlock } from '../ui/CodeBlock'
import { failureMessage, shownPlace } from './failureText'
import './failure.css'

/*
 * Where in the code a failure was thrown: `OrderService.java:142 · place`,
 * the application's own innermost frame as the API read it from the most
 * recent stack. The whole stack stays one click away, with a copy, because
 * the next step is pasting it to whoever owns that file.
 *
 * `withStack` is off inside a table whose rows are links: a disclosure inside
 * a link is a click that both opens and navigates.
 */
export function ErrorLocation({ failure, withStack = true }: { failure: Pick<ErrorClass, 'location' | 'stack' | 'in_library'>; withStack?: boolean }) {
  const t = useT()
  const stack = withStack ? failure.stack : undefined
  if (!failure.location && !stack) return null

  return (
    <span className="error-location">
      {failure.location && (
        <code className="error-location-line" title={failure.in_library ? t('problem.inLibrary') : t('errors.location')}>
          {/* A runtime's or a library's own frame: its file and line, not the
              internal function name after them, which says nothing to the
              reader and stays in the stack. */}
          {shownPlace(failure.location, failure.in_library)}
        </code>
      )}
      {stack && (
        <details className="error-location-stack">
          <summary>{t('errors.stack')}</summary>
          <CodeBlock text={stack} lang="log" />
        </details>
      )}
    </span>
  )
}

/*
 * The message a failure carries, with where it came from when that is not
 * the exception: the span's status message, or the line the request wrote to
 * its log. A log line read as an exception would claim a throw that never
 * happened.
 */
export function FailureMessage({
  failure,
  className,
  besides,
}: {
  failure: Parameters<typeof failureMessage>[0]
  className: string
  /** The headline above it: a message that is already the headline (a span
   *  status message with no exception) is not said twice. */
  besides?: string
}) {
  const t = useT()
  const shown = failureMessage(failure)
  if (!shown || shown.text === besides) return null
  return (
    <span className={className} title={shown.text}>
      {shown.source !== 'exception' && <span className="failure-source">{t(`failure.source.${shown.source}`)}</span>}
      {shown.text}
    </span>
  )
}

/*
 * What else a failure with no exception recorded: for a client span, the
 * address it called, and with no message from any source, why the logs had
 * none, because each reason has its own fix.
 */
export function ErrorEvidence({ failure }: { failure: Pick<ErrorClass, 'type' | 'message' | 'location' | 'stack' | 'target' | 'log_message' | 'logs'> }) {
  const t = useT()
  if (failure.type || failure.location || failure.stack) return null
  const silent = !failure.message && !failure.log_message && failure.logs
  if (!failure.target && !silent) return null

  return (
    <span className="error-evidence">
      {failure.target && t('errors.evidence.target', { target: failure.target })}
      {failure.target && silent && ' '}
      {silent && t(`failure.logs.${failure.logs}`)}
    </span>
  )
}
