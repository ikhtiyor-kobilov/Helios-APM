import type { ErrorClass } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { CodeBlock } from '../ui/CodeBlock'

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
          {failure.location}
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
