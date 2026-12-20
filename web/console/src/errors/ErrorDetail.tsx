import type { ReactNode } from 'react'
import { Link, useLocation } from 'react-router'

import type { ErrorClass } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { causeText, failureHeadline, failureMessage, shownPlace } from '../analysis/failureText'
import { hasTrace, problemHref } from '../problem/problemLink'
import { txHref } from '../transactions/status'
import { CodeBlock } from '../ui/CodeBlock'
import { CopyButton } from '../ui/CopyButton'
import { formatClock, formatCount, formatRelative } from '../lib/format'
import { TrendBars } from './TrendBars'
import { isLive, sideOf, statusClass, transactionLabel, worstStatus } from './facets'

/*
 * One failure, read top to bottom in the order an operator asks: what did the
 * service say, where did it happen (service, endpoint, URL, host, status,
 * line of code), when and how often, and where to go next. Everything shown
 * is a field the API returned; a field the telemetry did not carry says so
 * rather than leaving a hole that reads as "fine".
 */
export function ErrorDetail({ row, from, to }: { row: ErrorClass; from?: string; to?: string }) {
  const t = useT()
  const { search } = useLocation()
  const headline = failureHeadline(t, row)
  const shown = failureMessage(row)
  const side = sideOf(row)
  const status = worstStatus(row)
  const live = isLive(row)
  const codes = row.http_statuses ?? []
  const cause = row.caused_by

  return (
    <article className="errx-detail" aria-label={headline}>
      <header className="errx-detail-head">
        <div className="errx-badges">
          <span className={`errx-side errx-side-${side}`}>{t(`errx.kind.${side}`)}</span>
          {status > 0 && <span className={statusClass(status)}>HTTP {status}</span>}
          <span className={live ? 'errx-state is-live' : 'errx-state'}>
            {live
              ? t('problem.state.live')
              : t('problem.state.quiet', {
                  ago: formatRelative(row.last_seen),
                })}
          </span>
        </div>
        <h2 className="errx-detail-title">{headline}</h2>
        <div className="errx-actions">
          <Link className="button button-primary" to={problemHref(row, search)}>
            {t('errx.detail.full')}
          </Link>
          {hasTrace(row) && (
            <Link className="button" to={{ pathname: `/traces/${row.sample_trace}`, search }}>
              {t('problem.open.trace')}
            </Link>
          )}
          <Link className="button" to={{ pathname: '/logs', search: logsSearch(search, row) }}>
            {t('problem.open.logs')}
          </Link>
        </div>
      </header>

      <section className="errx-block" aria-labelledby="errx-msg">
        <h3 id="errx-msg" className="errx-block-title">
          {t(shown ? `errx.message.${shown.source}` : 'errx.message.none')}
        </h3>
        {shown ? (
          <div className="errx-message">
            {/* Word for word, as the service recorded it. */}
            <pre>{shown.text}</pre>
            <CopyButton text={shown.text} className="errx-copy" />
          </div>
        ) : (
          <p className="errx-note">{row.logs ? t(`failure.logs.${row.logs}`) : t('errx.message.missing')}</p>
        )}
        {cause && (
          <p className="errx-cause" role="note">
            <strong>
              {cause.service === row.service
                ? t('problem.cause.same', {
                    share: Math.round(cause.share * 100),
                  })
                : t('problem.cause.in', {
                    share: Math.round(cause.share * 100),
                    service: cause.service,
                  })}
            </strong>{' '}
            <code>{causeText(cause)}</code>
          </p>
        )}
      </section>

      <section className="errx-block" aria-labelledby="errx-where">
        <h3 id="errx-where" className="errx-block-title">
          {t('errx.detail.where')}
        </h3>
        <dl className="errx-facts">
          <Fact label={t('common.service')}>
            <Link
              to={{
                pathname: `/services/${encodeURIComponent(row.service)}`,
                search,
              }}
            >
              {row.service}
            </Link>
          </Fact>
          <Fact label={t('errx.detail.transaction')}>
            {row.transaction ? (
              <Link to={txHref(row.transaction, search)}>
                <code className="errx-wrap">{transactionLabel(row.transaction)}</code>
                {row.transaction.service !== row.service && <span className="errx-faint"> · {row.transaction.service}</span>}
              </Link>
            ) : (
              <span className="errx-none">{t('errx.detail.transaction.none')}</span>
            )}
          </Fact>
          <Fact label={t(row.source === 'log' ? 'problem.logger' : 'problem.endpoint')}>
            <code>{row.operation || '—'}</code>
            {row.also_on && row.also_on.length > 0 && <span className="errx-sub">{t('problem.alsoOn', { names: row.also_on.join(', ') })}</span>}
          </Fact>
          <Fact label={t('errx.detail.url')}>{row.url ? <code className="errx-wrap">{row.url}</code> : <span className="errx-none">{t('errx.detail.url.none')}</span>}</Fact>
          {row.target && row.target !== row.url && (
            <Fact label={t('problem.target')}>
              <code className="errx-wrap">{row.target}</code>
            </Fact>
          )}
          <Fact label={t('errx.detail.hosts')}>
            {row.hosts && row.hosts.length > 0 ? (
              <span className="errx-chips">
                {row.hosts.map((host) => (
                  <code key={host}>{host}</code>
                ))}
              </span>
            ) : (
              <span className="errx-none">{t('errx.detail.hosts.none')}</span>
            )}
          </Fact>
          <Fact label={t('errx.detail.status')}>
            {codes.length > 0 ? (
              <span className="errx-chips">
                {codes.map((code) => (
                  <span key={code} className={statusClass(code)}>
                    {code}
                  </span>
                ))}
              </span>
            ) : (
              <span className="errx-none">{t('errx.detail.status.none')}</span>
            )}
          </Fact>
          <Fact label={t('problem.line')}>
            {row.location ? (
              <>
                <code className="errx-wrap">{shownPlace(row.location, row.in_library)}</code>
                {row.in_library && <span className="errx-sub">{t('problem.inLibrary')}</span>}
              </>
            ) : (
              <span className="errx-none">{t('problem.line.none')}</span>
            )}
          </Fact>
        </dl>
      </section>

      <section className="errx-block" aria-labelledby="errx-when">
        <h3 id="errx-when" className="errx-block-title">
          {t('errx.detail.when')}
        </h3>
        <dl className="errx-facts errx-facts-3">
          <Fact label={t('problem.count')}>
            <span className="num errx-big">{formatCount(row.occurrences)}</span>
          </Fact>
          <Fact label={t('problem.since')}>{formatRelative(row.first_seen)}</Fact>
          <Fact label={t('problem.last')}>{formatRelative(row.last_seen)}</Fact>
        </dl>
        {row.trend && row.trend.length > 1 && (
          <figure className="errx-trend">
            <TrendBars
              values={row.trend}
              height={44}
              label={t('errx.trend.row', {
                count: formatCount(row.occurrences),
              })}
            />
            {from && to && (
              <figcaption className="errx-axis">
                <span>{formatClock(from, undefined, false)}</span>
                <span>{formatClock(to, undefined, false)}</span>
              </figcaption>
            )}
          </figure>
        )}
      </section>

      {row.stack && (
        <section className="errx-block">
          <details className="errx-stack">
            <summary>{t('errors.stack')}</summary>
            <CodeBlock text={row.stack} lang="log" />
          </details>
        </section>
      )}
    </article>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="errx-fact">
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  )
}

/** The logs a failure's reader opens: the request's own lines when a trace
 *  was kept, the service's errors otherwise. */
function logsSearch(search: string, row: ErrorClass): string {
  const next = new URLSearchParams(search)
  next.delete('w')
  next.delete('tab')
  next.set('service', row.service)
  if (hasTrace(row)) next.set('trace_id', row.sample_trace)
  else next.set('level', 'error')
  return `?${next.toString()}`
}
