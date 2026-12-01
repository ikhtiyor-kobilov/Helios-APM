import { Link, useLocation } from 'react-router'

import { problemHref } from '../problem/problemLink'
import { getErrors } from '../lib/api'
import type { ErrorClass } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { useSay } from '../i18n/phrase'
import { EmptyState, Panel, Spinner } from '../ui/primitives'
import { formatCount, formatRelative } from '../lib/format'
import { ErrorLocation, FailureMessage } from './ErrorLocation'

/*
 * What is failing, as opposed to how much is failing.
 *
 * An error rate says a service is broken. It does not say what the break is,
 * and that gap is most of an incident: four hundred timeouts against one
 * database and four hundred null dereferences in one handler are the same 2%
 * on the chart above and two entirely different afternoons.
 *
 * Rows are kinds of failure, not occurrences. The identity is the exception
 * type and the shape of its message — `order 8412 not found` and `order 8413
 * not found` are one failure that happened twice, and a list that does not say
 * so is a list of unique strings nobody can count.
 *
 * Each row carries the most recent trace it happened in, so the next click is
 * the thing itself rather than a search that might not find it.
 */

interface Props {
  service: string
  refreshMs: number
}

export function ErrorClasses({ service, refreshMs }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()

  const loaded = useResource(
    (signal) => getErrors({ ...resolveWindow(), service, limit: 12 }, signal),
    [resolveWindow, service],
    refreshMs,
  )

  const classes = loaded.data?.errors ?? []

  return (
    <Panel title={t('errors.title')} subtitle={t('errors.hint')}>
      {loaded.loading && classes.length === 0 ? (
        <Spinner label={t('errors.loading')} />
      ) : classes.length === 0 ? (
        <EmptyState title={t('errors.none')} hint={t('errors.none.hint')} />
      ) : (
        <ol className="error-classes">
          {classes.map((failure) => (
            <ErrorRow key={rowKey(failure)} failure={failure} />
          ))}
        </ol>
      )}
    </Panel>
  )
}

function rowKey(failure: ErrorClass): string {
  return `${failure.operation}|${failure.type}|${failure.message}`
}

function ErrorRow({ failure }: { failure: ErrorClass }) {
  const t = useT()
  const say = useSay()
  const { search } = useLocation()
  // A failure with no exception event — a returned error, a 500 with nothing
  // thrown — has no type. It still has a message and it is still the thing
  // going wrong, so the row says what it can rather than showing a blank.
  const title = failure.type || failure.operation

  return (
    <li className="error-class">
      <span className="error-class-head">
        {/* The whole problem, not only one trace of it. */}
        <Link className="error-class-type" to={problemHref(failure, search)}>
          {title}
        </Link>
        <span className="error-class-count">
          {t('errors.occurrences', { count: formatCount(failure.occurrences) })}
        </span>
      </span>
      {/* As on the errors page: a network code in words, then the error as
          recorded — the real message, never the row's key with `?` for every
          number — or the line the request logged. */}
      {failure.plain && <span className="error-class-plain">{say(failure.plain)}</span>}
      <FailureMessage failure={failure} className="error-class-message" />
      <ErrorLocation failure={failure} />
      <span className="error-class-meta">
        <span>{failure.operation}</span>
        <span>{t('errors.lastSeen', { when: formatRelative(failure.last_seen) })}</span>
        {/* An all-zero id is a failure the store kept no trace for: the span
            was sampled away, or its trace has aged out. A link to it would be
            a link to a 404. */}
        {failure.sample_trace && !/^0+$/.test(failure.sample_trace) && (
          <Link to={`/traces/${failure.sample_trace}`}>{t('errors.openTrace')}</Link>
        )}
      </span>
    </li>
  )
}
