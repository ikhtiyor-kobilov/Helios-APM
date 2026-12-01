import { Link, useLocation } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { getRumSummary, type RumSummaryRow } from '../lib/api/rum'
import { formatCount, formatPercent, formatRelative } from '../lib/format'
import { useQueryState, useWindowResolver } from '../state/query'
import { DataTable, type Column } from '../ui/DataTable'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner, Stat } from '../ui/primitives'
import { VitalCell } from './VitalCell'
import './experience.css'

/*
 * Experience: every application whose users HELIOS measures in their browser
 * or on their phone (a classic APM's User Experience tab). One row per RUM app,
 * with what its users went through over the window: how many sessions, how
 * many met an error, and the Core Web Vitals at p75 coloured by Google's
 * thresholds. A number that was not measured is a dash.
 */

export function Experience() {
  const t = useT()
  const { search } = useLocation()
  const { can } = useAuth()
  const { range, refresh } = useQueryState()
  const resolveWindow = useWindowResolver()
  const loaded = useResource(
    (signal) => {
      const { from, to } = resolveWindow()
      return getRumSummary({ from, to }, signal)
    },
    [range.id],
    refresh.ms,
  )
  const apps = loaded.data?.apps ?? []
  const keep = new URLSearchParams(search)
  keep.delete('tab')
  const qs = keep.toString() ? `?${keep.toString()}` : ''

  const totals = apps.reduce(
    (acc, a) => ({ sessions: acc.sessions + a.sessions, errorSessions: acc.errorSessions + a.error_sessions, views: acc.views + a.page_views }),
    { sessions: 0, errorSessions: 0, views: 0 },
  )

  const columns: Column<RumSummaryRow>[] = [
    {
      key: 'app',
      header: t('rum.col.app'),
      render: (a) => (
        <span className="rum-app-name">
          <Link to={`/experience/${encodeURIComponent(a.app)}${qs}`}>{a.app}</Link>
          <Pill>{t(`rum.platform.${a.platform}`)}</Pill>
          {!a.enabled && <Pill>{t('rum.off')}</Pill>}
        </span>
      ),
      compare: (a, b) => a.app.localeCompare(b.app),
    },
    {
      key: 'sessions',
      header: t('rum.col.sessions'),
      numeric: true,
      align: 'right',
      render: (a) => formatCount(a.sessions),
      compare: (a, b) => a.sessions - b.sessions,
      magnitude: (a) => a.sessions,
    },
    {
      key: 'views',
      header: t('rum.col.views'),
      numeric: true,
      align: 'right',
      render: (a) => formatCount(a.page_views),
      compare: (a, b) => a.page_views - b.page_views,
    },
    {
      key: 'errors',
      header: t('rum.col.errors'),
      numeric: true,
      align: 'right',
      render: (a) => formatCount(a.errors),
      compare: (a, b) => a.errors - b.errors,
    },
    {
      key: 'errorSessions',
      header: t('rum.col.errorSessions'),
      numeric: true,
      align: 'right',
      render: (a) => (a.sessions > 0 ? formatPercent(a.error_sessions / a.sessions) : '—'),
      compare: (a, b) => (a.sessions ? a.error_sessions / a.sessions : 0) - (b.sessions ? b.error_sessions / b.sessions : 0),
    },
    { key: 'lcp', header: 'LCP p75', align: 'right', render: (a) => <VitalCell vital="lcp" value={a.lcp_p75_ms} /> },
    { key: 'inp', header: 'INP p75', align: 'right', render: (a) => <VitalCell vital="inp" value={a.inp_p75_ms} /> },
    { key: 'cls', header: 'CLS p75', align: 'right', render: (a) => <VitalCell vital="cls" value={a.cls_p75} /> },
    {
      key: 'requests',
      header: t('rum.col.failedRequests'),
      numeric: true,
      align: 'right',
      render: (a) => (a.requests > 0 ? formatPercent(a.failed_requests / a.requests) : '—'),
    },
    {
      key: 'seen',
      header: t('rum.col.lastSeen'),
      render: (a) => (a.last_seen ? formatRelative(a.last_seen) : t('rum.never')),
    },
  ]

  return (
    <>
      <PageHeader title={t('rum.title')} meta={<span>{range.label.toLowerCase()}</span>} />
      {loaded.loading && !loaded.data ? (
        <Panel>
          <Spinner />
        </Panel>
      ) : loaded.error ? (
        <Panel>
          <ErrorState error={loaded.error} onRetry={loaded.reload} />
        </Panel>
      ) : apps.length === 0 ? (
        <Panel>
          <EmptyState
            title={t('rum.none')}
            hint={
              can('settings:write') ? (
                <>
                  {t('rum.none.hint')} <Link to="/admin/rum">{t('rum.none.setup')}</Link>
                </>
              ) : (
                t('rum.none.ask')
              )
            }
          />
        </Panel>
      ) : (
        <>
          <div className="stat-row">
            <Stat label={t('rum.stat.apps')} value={formatCount(apps.length)} />
            <Stat label={t('rum.stat.sessions')} value={formatCount(totals.sessions)} hint={t('rum.stat.sessions.hint')} />
            <Stat label={t('rum.stat.views')} value={formatCount(totals.views)} />
            <Stat
              label={t('rum.stat.errorSessions')}
              value={totals.sessions > 0 ? formatPercent(totals.errorSessions / totals.sessions) : '—'}
              hint={t('rum.stat.errorSessions.hint', { count: formatCount(totals.errorSessions) })}
              tone={totals.errorSessions > 0 ? 'warn' : 'ok'}
            />
          </div>
          <Panel flush title={t('rum.apps')} subtitle={t('rum.apps.hint')}>
            <DataTable
              columns={columns}
              rows={apps}
              rowKey={(a) => a.app}
              initialSort={{ key: 'sessions', direction: 'desc' }}
            />
          </Panel>
        </>
      )}
    </>
  )
}
