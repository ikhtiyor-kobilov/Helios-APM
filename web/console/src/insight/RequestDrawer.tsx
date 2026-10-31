import { createPortal } from 'react-dom'
import { Link, useLocation } from 'react-router'

import { getRequests, requestParams } from '../lib/api'
import type { RequestCategory, RequestSample, RequestScope } from '../lib/api'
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
 *
 * The instance's data collectors (business attributes such as user.id) are
 * columns, a classic APM's snapshot data. A value is a button: "every request of
 * this customer" is one click, and the chip in the header undoes it.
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
        {
          ...window,
          ...requestParams(scope),
          ...(drill.category ? { category: drill.category } : {}),
          ...(drill.attr ? { attr: drill.attr } : {}),
          limit: 100,
        },
        signal,
      ),
    [drill.category, drill.from, drill.to, drill.attr, scope.services?.join(','), scope.entry, scope.operation, env],
  )
  const requests = list.data?.requests ?? []
  const collected = collectedKeys(requests)
  const span = formatSpan(window.from, window.to)

  // Portalled to the body: .shell-main is its own stacking context (z-index 1),
  // so an overlay inside it, whatever its z-index, sat under the top bar.
  return createPortal(
    <div className="drawer-scrim" onPointerDown={(event) => event.target === event.currentTarget && onClose()}>
      <div className={collected.length > 0 ? 'drawer has-collected' : 'drawer'} role="dialog" aria-modal="true" aria-label={t('insight.drawer.title')} ref={ref}>
        <header className="drawer-head">
          <div>
            <h2 className="drawer-title">{t('insight.drawer.title')}</h2>
            <p className="drawer-sub">
              {title} · <span className="num">{span}</span>
            </p>
          </div>
          <div className="drawer-actions">
            {drill.attr && (
              <button
                type="button"
                className="button attr-chip"
                onClick={() => onDrill({ ...drill, attr: undefined })}
                aria-label={t('insight.attr.clear', { attr: drill.attr })}
              >
                {drill.attr} ×
              </button>
            )}
            {drill.from && (
              <button type="button" className="button" onClick={() => onDrill({ category: drill.category, ...(drill.attr ? { attr: drill.attr } : {}) })}>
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
            <div className="table-scroll">
              <table className="request-table">
                <thead>
                  <tr>
                    <th scope="col">{t('insight.column.time')}</th>
                    <th scope="col">{t('insight.column.request')}</th>
                    <th scope="col" className="num-col">
                      {t('insight.column.duration')}
                    </th>
                    <th scope="col">{t('insight.column.status')}</th>
                    {collected.map((key) => (
                      <th key={key} scope="col" className="collected-col">
                        {key}
                      </th>
                    ))}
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
                      {collected.map((key) => {
                        const value = request.collected?.[key]
                        return (
                          <td key={key}>
                            {value === undefined ? (
                              <span className="cell-sub">—</span>
                            ) : (
                              <button
                                type="button"
                                className="attr-value"
                                title={t('insight.attr.only', { attr: `${key}=${value}` })}
                                onClick={() => onDrill({ ...drill, attr: `${key}=${value}` })}
                              >
                                {value}
                              </button>
                            )}
                          </td>
                        )
                      })}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </div>
      </div>
    </div>,
    document.body,
  )
}

/** The data collectors any listed request set, in the order they first appear. */
function collectedKeys(requests: readonly RequestSample[]): string[] {
  const keys = new Set<string>()
  for (const request of requests) for (const key of Object.keys(request.collected ?? {})) keys.add(key)
  return [...keys]
}
