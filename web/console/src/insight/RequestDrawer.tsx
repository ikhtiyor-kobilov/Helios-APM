import { Link, useLocation } from 'react-router'

import { getRequests, requestParams } from '../lib/api'
import type { RequestCategory, RequestScope } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { useDialog } from '../ui/useDialog'
import { EmptyState, ErrorState, Spinner } from '../ui/primitives'
import { formatClock, formatDurationNs } from '../lib/format'
import { formatSpan } from '../lib/timeRange'
import type { Drill } from './RequestInsight'
import { GRADE_VAR } from './grades'

/*
 * The requests behind a number.
 *
 * Every count on the scorecard and every bucket of every chart opens this:
 * the requests themselves, worst first, each a link to its trace. The tabs
 * move between categories without losing the bucket, because "these were
 * slow — were any of them also failing" is the next question.
 */

const TABS: readonly (RequestCategory | '')[] = ['', 'error', '5xx', '4xx', 'stalled', 'very_slow', 'slow', 'suspicious']

export function RequestDrawer({
  drill,
  scope,
  title,
  onClose,
  onDrill,
}: {
  drill: Drill
  scope: RequestScope
  title: string
  onClose: () => void
  onDrill: (drill: Drill) => void
}) {
  const t = useT()
  const { search } = useLocation()
  const resolveWindow = useWindowResolver()
  const { env } = useQueryState()
  const ref = useDialog<HTMLDivElement>({ open: true, onClose })

  const window = drill.from && drill.to ? { from: drill.from, to: drill.to, ...(env ? { env } : {}) } : resolveWindow()

  const list = useResource(
    (signal) =>
      getRequests(
        { ...window, ...requestParams(scope), ...(drill.category ? { category: drill.category } : {}), limit: 100 },
        signal,
      ),
    [drill.category, drill.from, drill.to, scope.services?.join(','), scope.entry, scope.operation, env],
  )
  const requests = list.data?.requests ?? []
  const span = formatSpan(window.from, window.to)

  return (
    <div className="drawer-scrim" onPointerDown={(event) => event.target === event.currentTarget && onClose()}>
      <div className="drawer" role="dialog" aria-modal="true" aria-label={t('insight.drawer.title')} ref={ref}>
        <header className="drawer-head">
          <div>
            <h2 className="drawer-title">{t('insight.drawer.title')}</h2>
            <p className="drawer-sub">
              {title} · <span className="num">{span}</span>
            </p>
          </div>
          <div className="drawer-actions">
            {drill.from && (
              <button type="button" className="button" onClick={() => onDrill({ category: drill.category })}>
                {t('insight.drawer.wholeWindow')}
              </button>
            )}
            <button type="button" className="drawer-close" onClick={onClose} aria-label={t('common.close')}>
              <svg viewBox="0 0 16 16" aria-hidden="true">
                <path d="M4 4l8 8M12 4l-8 8" />
              </svg>
            </button>
          </div>
        </header>

        <div className="drawer-tabs" role="tablist">
          {TABS.map((tab) => (
            <button
              key={tab || 'all'}
              type="button"
              role="tab"
              aria-selected={drill.category === tab}
              className={drill.category === tab ? 'drawer-tab is-active' : 'drawer-tab'}
              onClick={() => onDrill({ ...drill, category: tab })}
            >
              {tab && <i className="grade-dot" style={{ background: GRADE_VAR[tab] }} />}
              {t(`insight.category.${tab || 'all'}`)}
            </button>
          ))}
        </div>

        <div className="drawer-body">
          {list.loading ? (
            <Spinner label={t('insight.drawer.loading')} />
          ) : list.error ? (
            <ErrorState error={list.error} onRetry={list.reload} />
          ) : requests.length === 0 ? (
            <EmptyState title={t('insight.drawer.empty')} hint={t('insight.drawer.empty.hint')} />
          ) : (
            <table className="request-table">
              <thead>
                <tr>
                  <th scope="col">{t('insight.column.time')}</th>
                  <th scope="col">{t('insight.column.request')}</th>
                  <th scope="col" className="num-col">
                    {t('insight.column.duration')}
                  </th>
                  <th scope="col">{t('insight.column.status')}</th>
                </tr>
              </thead>
              <tbody>
                {requests.map((request) => (
                  <tr key={`${request.trace_id}-${request.ts}`}>
                    <td className="num cell-sub">{formatClock(request.ts)}</td>
                    <td>
                      <Link className="request-link" to={{ pathname: `/traces/${request.trace_id}`, search }}>
                        <i className="grade-dot" style={{ background: GRADE_VAR[request.category] }} title={t(`insight.category.${request.category}`)} />
                        <span className="request-op">{request.operation}</span>
                      </Link>
                      <span className="request-service">{request.service}</span>
                    </td>
                    <td className="num num-col">
                      {formatDurationNs(request.duration_ns)}
                      {request.slow_ns ? (
                        <span className="cell-sub" title={t('insight.slowAbove')}>
                          {' '}
                          / {formatDurationNs(request.slow_ns)}
                        </span>
                      ) : null}
                    </td>
                    <td>
                      {request.http_status ? (
                        <span className={request.http_status >= 500 ? 'http-code http-5xx' : request.http_status >= 400 ? 'http-code http-4xx' : 'http-code'}>
                          {request.http_status}
                        </span>
                      ) : null}
                      {request.status === 'error' && !request.http_status && <span className="http-code http-5xx">ERR</span>}
                      {request.message && (
                        <span className="request-message" title={request.message}>
                          {request.message}
                        </span>
                      )}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </div>
    </div>
  )
}
