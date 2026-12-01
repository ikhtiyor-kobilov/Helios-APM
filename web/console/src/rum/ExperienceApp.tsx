import type { ReactNode } from 'react'
import { Link, useParams, useSearchParams } from 'react-router'

import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import {
  getRumAppStarts,
  getRumEnvironments,
  getRumError,
  getRumErrors,
  getRumOverview,
  getRumPages,
  getRumRequests,
  getRumSession,
  getRumSessions,
  type RumBreakdownRow,
  type RumErrorGroup,
  type RumPage,
  type RumPlatform,
  type RumRequest,
  type RumSessionRow,
  type RumTimelineItem,
} from '../lib/api/rum'
import { formatClock, formatCount, formatPercent, formatRelative, shortId } from '../lib/format'
import { HEALTH_VAR } from '../lib/health'
import { useQueryState, useWindowResolver } from '../state/query'
import { DataTable, type Column } from '../ui/DataTable'
import { EmptyState, ErrorState, PageHeader, Panel, Pill, Spinner, Stat } from '../ui/primitives'
import { Sections } from '../ui/Sections'
import { VitalCell } from './VitalCell'
import { formatMs, formatVital, RATING_HEALTH, type Vital, VITAL_LIMITS, vitalTone } from './vitals'
import './experience.css'

/*
 * One RUM app: what its users lived through. A web app reads as a classic APM's
 * Browser App Dashboard (overview, pages, script errors, Ajax requests,
 * sessions, browsers and devices); a phone app as its Mobile App Dashboard
 * (crashes and ANRs, screens, app start, network requests, sessions,
 * devices). Every request row and error occurrence links to the trace it
 * started, so the walk from "the button did nothing" to the server line that
 * failed is clicks, not a search.
 */

type AppWindow = { app: string; from: string; to: string }

function useSlice(app: string): () => AppWindow {
  const resolve = useWindowResolver()
  return () => {
    const { from, to } = resolve()
    return { app, from, to }
  }
}

function traceHref(id: string | undefined): string | undefined {
  return id ? `/traces/${id}` : undefined
}

export function ExperienceApp() {
  const t = useT()
  const app = decodeURIComponent(useParams().app ?? '')
  const { range, refresh } = useQueryState()
  const slice = useSlice(app)
  const overview = useResource((signal) => getRumOverview(slice(), signal), [app, range.id], refresh.ms)
  const platform: RumPlatform = overview.data?.summary.platform ?? 'web'
  const mobile = platform !== 'web'

  const sections = mobile
    ? [
        { id: 'overview', label: t('rum.tab.overview'), content: <OverviewTab app={app} /> },
        { id: 'crashes', label: t('rum.tab.crashes'), content: <ErrorsTab app={app} mobile /> },
        { id: 'screens', label: t('rum.tab.screens'), content: <PagesTab app={app} mobile /> },
        { id: 'starts', label: t('rum.tab.starts'), content: <AppStartTab app={app} /> },
        { id: 'network', label: t('rum.tab.network'), content: <RequestsTab app={app} /> },
        { id: 'sessions', label: t('rum.tab.sessions'), content: <SessionsTab app={app} /> },
        { id: 'devices', label: t('rum.tab.devices'), content: <EnvironmentsTab app={app} mobile /> },
      ]
    : [
        { id: 'overview', label: t('rum.tab.overview'), content: <OverviewTab app={app} /> },
        { id: 'pages', label: t('rum.tab.pages'), content: <PagesTab app={app} /> },
        { id: 'errors', label: t('rum.tab.errors'), content: <ErrorsTab app={app} /> },
        { id: 'network', label: t('rum.tab.ajax'), content: <RequestsTab app={app} /> },
        { id: 'sessions', label: t('rum.tab.sessions'), content: <SessionsTab app={app} /> },
        { id: 'environments', label: t('rum.tab.environments'), content: <EnvironmentsTab app={app} /> },
      ]

  return (
    <>
      <PageHeader
        title={app}
        meta={
          <>
            <Pill>{t(`rum.platform.${platform}`)}</Pill>
            <span>{range.label.toLowerCase()}</span>
          </>
        }
      />
      {overview.error ? (
        <Panel>
          <ErrorState error={overview.error} onRetry={overview.reload} />
        </Panel>
      ) : (
        <Sections label={app} sections={sections} />
      )}
    </>
  )
}

// --- overview -------------------------------------------------------------------

const WEB_VITALS: Vital[] = ['lcp', 'inp', 'cls', 'fcp', 'ttfb']

function OverviewTab({ app }: { app: string }) {
  const t = useT()
  const { range, refresh } = useQueryState()
  const slice = useSlice(app)
  const loaded = useResource((signal) => getRumOverview(slice(), signal), [app, range.id], refresh.ms)
  if (loaded.loading && !loaded.data) return <Panel><Spinner /></Panel>
  if (loaded.error) return <Panel><ErrorState error={loaded.error} onRetry={loaded.reload} /></Panel>
  const ov = loaded.data
  if (!ov) return null
  const s = ov.summary
  const mobile = s.platform !== 'web'
  if (s.sessions === 0 && s.page_views === 0 && s.errors === 0 && s.requests === 0) {
    return (
      <Panel>
        <EmptyState title={t('rum.app.empty')} hint={t(mobile ? 'rum.app.empty.mobile' : 'rum.app.empty.web')} />
      </Panel>
    )
  }
  const series = ov.series
  const p75: Record<Vital, number | null> = {
    lcp: s.lcp_p75_ms,
    inp: s.inp_p75_ms,
    cls: s.cls_p75,
    fcp: s.fcp_p75_ms,
    ttfb: s.ttfb_p75_ms,
  }
  const ratings = new Map(ov.ratings.map((r) => [r.metric, r]))

  return (
    <>
      <div className="stat-row">
        <Stat label={t('rum.stat.sessions')} value={formatCount(s.sessions)} trend={series.map((p) => p.sessions)} />
        <Stat
          label={t(mobile ? 'rum.stat.screens' : 'rum.stat.views')}
          value={formatCount(s.page_views)}
          trend={series.map((p) => p.page_views)}
        />
        {mobile ? (
          <>
            <Stat
              label={t('rum.stat.crashFree')}
              value={s.sessions > 0 ? formatPercent(1 - Math.min(s.error_sessions, s.sessions) / s.sessions) : '—'}
              hint={t('rum.stat.crashFree.hint', { crashes: formatCount(s.crashes), anrs: formatCount(s.anrs) })}
              tone={s.crashes + s.anrs > 0 ? 'warn' : 'ok'}
            />
          </>
        ) : (
          <>
            <Stat
              label={t('rum.stat.jsErrors')}
              value={formatCount(s.errors)}
              hint={t('rum.stat.errorSessions.hint', { count: formatCount(s.error_sessions) })}
              tone={s.errors > 0 ? 'warn' : 'ok'}
              trend={series.map((p) => p.errors)}
            />
            <Stat
              label={t('rum.stat.load')}
              value={formatVital('load', s.load_p75_ms)}
              hint={t('rum.stat.load.hint')}
              trend={series.filter((p) => p.load_p75_ms !== null).map((p) => p.load_p75_ms as number)}
            />
          </>
        )}
        <Stat
          label={t('rum.stat.failedRequests')}
          value={s.requests > 0 ? formatPercent(s.failed_requests / s.requests) : '—'}
          hint={t('rum.stat.requests.hint', { count: formatCount(s.requests) })}
          tone={s.failed_requests > 0 ? 'warn' : 'ok'}
        />
      </div>

      {!mobile && (
        <Panel title={t('rum.vitals')} subtitle={t('rum.vitals.hint')}>
          <div className="rum-vitals">
            {WEB_VITALS.map((v) => {
              const r = ratings.get(v)
              const total = r ? r.good + r.needs_improvement + r.poor : 0
              const tone = vitalTone(v, p75[v])
              const [good, poor] = VITAL_LIMITS[v]
              return (
                <div className="rum-vital-card" key={v}>
                  <div className="rum-vital-name">{v.toUpperCase()}</div>
                  <div className="rum-vital-value num" style={tone ? { color: HEALTH_VAR[tone] } : undefined}>
                    {formatVital(v, p75[v])}
                  </div>
                  <div className="rum-vital-limit">
                    {t('rum.vitals.limits', { good: formatVital(v, good), poor: formatVital(v, poor) })}
                  </div>
                  {total > 0 ? (
                    <>
                      <div className="rum-rating-bar" role="img" aria-label={t('rum.vitals.split', {
                        good: formatCount(r!.good), ni: formatCount(r!.needs_improvement), poor: formatCount(r!.poor),
                      })}>
                        {(['good', 'needs_improvement', 'poor'] as const).map((k) =>
                          r![k] > 0 ? (
                            <span
                              key={k}
                              style={{
                                flexGrow: r![k],
                                background: HEALTH_VAR[RATING_HEALTH[k === 'needs_improvement' ? 'needs-improvement' : k]],
                              }}
                            />
                          ) : null,
                        )}
                      </div>
                      <div className="rum-vital-limit">
                        {t('rum.vitals.split', {
                          good: formatCount(r!.good),
                          ni: formatCount(r!.needs_improvement),
                          poor: formatCount(r!.poor),
                        })}
                      </div>
                    </>
                  ) : (
                    <div className="rum-vital-limit">{t('rum.vitals.none')}</div>
                  )}
                </div>
              )
            })}
          </div>
        </Panel>
      )}
    </>
  )
}

// --- pages --------------------------------------------------------------------

function PagesTab({ app, mobile = false }: { app: string; mobile?: boolean }) {
  const t = useT()
  const { range, refresh } = useQueryState()
  const slice = useSlice(app)
  const loaded = useResource((signal) => getRumPages(slice(), signal), [app, range.id], refresh.ms)
  const columns: Column<RumPage>[] = [
    {
      key: 'route',
      header: t(mobile ? 'rum.col.screen' : 'rum.col.page'),
      render: (p) => <code className="rum-route">{p.route}</code>,
      compare: (a, b) => a.route.localeCompare(b.route),
    },
    { key: 'views', header: t(mobile ? 'rum.col.screenViews' : 'rum.col.views'), numeric: true, align: 'right',
      render: (p) => formatCount(p.views), compare: (a, b) => a.views - b.views, magnitude: (p) => p.views },
    { key: 'sessions', header: t('rum.col.sessions'), numeric: true, align: 'right', render: (p) => formatCount(p.sessions),
      compare: (a, b) => a.sessions - b.sessions },
    { key: 'errors', header: t(mobile ? 'rum.col.crashes' : 'rum.col.errors'), numeric: true, align: 'right',
      render: (p) => formatCount(p.errors), compare: (a, b) => a.errors - b.errors },
  ]
  if (!mobile) {
    columns.push(
      { key: 'load', header: t('rum.col.load'), align: 'right', render: (p) => <span className="num">{formatVital('load', p.load_p75_ms)}</span>,
        compare: (a, b) => (a.load_p75_ms ?? -1) - (b.load_p75_ms ?? -1) },
      { key: 'lcp', header: 'LCP p75', align: 'right', render: (p) => <VitalCell vital="lcp" value={p.lcp_p75_ms} />,
        compare: (a, b) => (a.lcp_p75_ms ?? -1) - (b.lcp_p75_ms ?? -1) },
      { key: 'inp', header: 'INP p75', align: 'right', render: (p) => <VitalCell vital="inp" value={p.inp_p75_ms} /> },
      { key: 'cls', header: 'CLS p75', align: 'right', render: (p) => <VitalCell vital="cls" value={p.cls_p75} /> },
    )
  }
  return (
    <Panel flush title={t(mobile ? 'rum.tab.screens' : 'rum.tab.pages')} subtitle={t(mobile ? 'rum.screens.hint' : 'rum.pages.hint')}>
      <Loaded resource={loaded}>
        {(data) => (
          <DataTable columns={columns} rows={data.pages} rowKey={(p) => p.route}
            initialSort={{ key: 'views', direction: 'desc' }} empty={t('rum.pages.none')} />
        )}
      </Loaded>
    </Panel>
  )
}

// --- errors -------------------------------------------------------------------

function eventLabel(t: ReturnType<typeof useT>, event: string): string {
  switch (event) {
    case 'app.crash':
    case 'device.crash':
      return t('rum.event.crash')
    case 'device.anr':
      return t('rum.event.anr')
    default:
      return t('rum.event.exception')
  }
}

function ErrorsTab({ app, mobile = false }: { app: string; mobile?: boolean }) {
  const t = useT()
  const [params, setParams] = useSearchParams()
  const { range, refresh } = useQueryState()
  const slice = useSlice(app)
  const loaded = useResource((signal) => getRumErrors(slice(), signal), [app, range.id], refresh.ms)
  const open = params.get('error') ?? ''
  const select = (fp: string) =>
    setParams((prev) => {
      const next = new URLSearchParams(prev)
      if (fp) next.set('error', fp)
      else next.delete('error')
      return next
    })

  const columns: Column<RumErrorGroup>[] = [
    {
      key: 'message',
      header: t('rum.col.error'),
      render: (g) => (
        <div className="rum-error-cell">
          <div className="rum-error-head">
            <Pill>{eventLabel(t, g.event)}</Pill> <strong>{g.type || t('rum.error.untyped')}</strong>
          </div>
          {g.message && <div className="rum-error-message">{g.message}</div>}
          {g.source && <code className="rum-error-source">{g.source}</code>}
        </div>
      ),
    },
    { key: 'count', header: t('rum.col.count'), numeric: true, align: 'right', render: (g) => formatCount(g.count),
      compare: (a, b) => a.count - b.count, magnitude: (g) => g.count },
    { key: 'sessions', header: t('rum.col.sessions'), numeric: true, align: 'right', render: (g) => formatCount(g.sessions),
      compare: (a, b) => a.sessions - b.sessions },
    { key: 'pages', header: t(mobile ? 'rum.col.screen' : 'rum.col.page'), render: (g) => (g.pages ?? []).join(', ') },
    { key: 'versions', header: t('rum.col.version'), render: (g) => (g.versions ?? []).join(', ') },
    { key: 'last', header: t('rum.col.lastSeen'), render: (g) => formatRelative(g.last_seen),
      compare: (a, b) => a.last_seen.localeCompare(b.last_seen) },
  ]

  return (
    <>
      {open && <ErrorDetailPanel app={app} fingerprint={open} onClose={() => select('')} />}
      <Panel flush title={t(mobile ? 'rum.tab.crashes' : 'rum.tab.errors')} subtitle={t(mobile ? 'rum.crashes.hint' : 'rum.errors.hint')}>
        <Loaded resource={loaded}>
          {(data) => (
            <DataTable columns={columns} rows={data.errors} rowKey={(g) => g.fingerprint}
              initialSort={{ key: 'count', direction: 'desc' }} onRowClick={(g) => select(g.fingerprint)}
              isRowActive={(g) => g.fingerprint === open} empty={t(mobile ? 'rum.crashes.none' : 'rum.errors.none')} />
          )}
        </Loaded>
      </Panel>
    </>
  )
}

function CountList({ title, rows }: { title: string; rows: { value: string; count: number }[] }) {
  const t = useT()
  return (
    <div className="rum-countlist">
      <h3>{title}</h3>
      {rows.length === 0 ? (
        <p className="rum-muted">{t('rum.unrecorded')}</p>
      ) : (
        <ul>
          {rows.map((r) => (
            <li key={r.value}>
              <span>{r.value || t('rum.unrecorded')}</span>
              <span className="num">{formatCount(r.count)}</span>
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

function ErrorDetailPanel({ app, fingerprint, onClose }: { app: string; fingerprint: string; onClose: () => void }) {
  const t = useT()
  const { range } = useQueryState()
  const slice = useSlice(app)
  const loaded = useResource((signal) => getRumError(slice(), fingerprint, signal), [app, fingerprint, range.id])
  const d = loaded.data
  return (
    <Panel
      title={d ? `${d.group.type || t('rum.error.untyped')}` : t('rum.error.detail')}
      actions={<button type="button" className="button" onClick={onClose}>{t('common.close')}</button>}
    >
      {loaded.loading && !d ? (
        <Spinner />
      ) : loaded.error ? (
        <ErrorState error={loaded.error} onRetry={loaded.reload} />
      ) : d ? (
        <div className="rum-error-detail">
          {/* The error as the browser or phone recorded it, before anything
              HELIOS says about it. */}
          {d.group.message && <p className="rum-error-message rum-error-verbatim">{d.group.message}</p>}
          <p className="rum-muted">
            {t('rum.error.counts', {
              count: formatCount(d.group.count),
              sessions: formatCount(d.group.sessions),
              first: formatRelative(d.group.first_seen),
              last: formatRelative(d.group.last_seen),
            })}
          </p>
          {d.group.source && (
            <p>
              {t('rum.error.where')} <code>{d.group.source}</code>
            </p>
          )}
          {d.stack && <pre className="rum-stack">{d.stack}</pre>}
          <div className="rum-countlists">
            <CountList title={t('rum.col.page')} rows={d.pages} />
            <CountList title={t('rum.env.browsers')} rows={d.browsers} />
            <CountList title={t('rum.env.oses')} rows={d.oses} />
            <CountList title={t('rum.col.version')} rows={d.versions} />
          </div>
          <h3 className="rum-subhead">{t('rum.error.occurrences')}</h3>
          <table className="rum-mini">
            <thead>
              <tr>
                <th>{t('rum.col.time')}</th>
                <th>{t('rum.col.page')}</th>
                <th>{t('rum.col.browser')}</th>
                <th>{t('rum.col.session')}</th>
                <th>{t('rum.col.trace')}</th>
              </tr>
            </thead>
            <tbody>
              {d.occurrences.map((o, i) => (
                <tr key={`${o.at}-${i}`}>
                  <td className="num">{formatClock(o.at)}</td>
                  <td><code>{o.page}</code></td>
                  <td>{[o.browser, o.os, o.device].filter(Boolean).join(' · ')}</td>
                  <td>
                    {o.session_id ? (
                      <Link to={`?tab=sessions&session=${encodeURIComponent(o.session_id)}`}>{shortId(o.session_id)}</Link>
                    ) : '—'}
                  </td>
                  <td>{o.trace_id ? <Link to={traceHref(o.trace_id)!}>{shortId(o.trace_id)}</Link> : '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      ) : null}
    </Panel>
  )
}

// --- network --------------------------------------------------------------------

function RequestsTab({ app }: { app: string }) {
  const t = useT()
  const { range, refresh } = useQueryState()
  const slice = useSlice(app)
  const loaded = useResource((signal) => getRumRequests(slice(), signal), [app, range.id], refresh.ms)
  const columns: Column<RumRequest>[] = [
    {
      key: 'request',
      header: t('rum.col.request'),
      render: (r) => (
        <code className="rum-route">
          {r.method} {r.host}
          {r.path}
        </code>
      ),
    },
    { key: 'calls', header: t('rum.col.calls'), numeric: true, align: 'right', render: (r) => formatCount(r.calls),
      compare: (a, b) => a.calls - b.calls, magnitude: (r) => r.calls },
    { key: 'failed', header: t('rum.col.failed'), numeric: true, align: 'right',
      render: (r) => (r.failed > 0 ? <span style={{ color: HEALTH_VAR.critical }}>{formatPercent(r.failed / r.calls)}</span> : formatPercent(0)),
      compare: (a, b) => a.failed / a.calls - b.failed / b.calls },
    { key: 'p50', header: 'p50', numeric: true, align: 'right', render: (r) => formatMs(r.p50_ms), compare: (a, b) => a.p50_ms - b.p50_ms },
    { key: 'p95', header: 'p95', numeric: true, align: 'right', render: (r) => formatMs(r.p95_ms), compare: (a, b) => a.p95_ms - b.p95_ms },
    { key: 'statuses', header: t('rum.col.statuses'), render: (r) => (r.statuses ?? []).join(', ') },
    {
      key: 'trace',
      header: t('rum.col.slowest'),
      render: (r) => (r.slow_trace_id ? <Link to={traceHref(r.slow_trace_id)!}>{t('rum.openTrace')}</Link> : '—'),
    },
  ]
  return (
    <Panel flush title={t('rum.tab.ajax')} subtitle={t('rum.requests.hint')}>
      <Loaded resource={loaded}>
        {(data) => (
          <DataTable columns={columns} rows={data.requests} rowKey={(r) => `${r.method} ${r.host}${r.path}`}
            initialSort={{ key: 'calls', direction: 'desc' }} empty={t('rum.requests.none')} />
        )}
      </Loaded>
    </Panel>
  )
}

// --- sessions -----------------------------------------------------------------------

function SessionsTab({ app }: { app: string }) {
  const t = useT()
  const [params, setParams] = useSearchParams()
  const { range, refresh } = useQueryState()
  const slice = useSlice(app)
  const onlyErrors = params.get('with') === 'errors'
  const loaded = useResource(
    (signal) => getRumSessions({ ...slice(), ...(onlyErrors ? { errors: 'true' as const } : {}) }, signal),
    [app, range.id, onlyErrors],
    refresh.ms,
  )
  const open = params.get('session') ?? ''
  const set = (key: string, value: string) =>
    setParams((prev) => {
      const next = new URLSearchParams(prev)
      if (value) next.set(key, value)
      else next.delete(key)
      return next
    })

  const columns: Column<RumSessionRow>[] = [
    { key: 'start', header: t('rum.col.start'), render: (s) => formatClock(s.start), compare: (a, b) => a.start.localeCompare(b.start) },
    { key: 'length', header: t('rum.col.length'), numeric: true, align: 'right',
      render: (s) => formatMs(Date.parse(s.end) - Date.parse(s.start)) },
    { key: 'views', header: t('rum.col.views'), numeric: true, align: 'right', render: (s) => formatCount(s.views) },
    { key: 'errors', header: t('rum.col.errors'), numeric: true, align: 'right',
      render: (s) => (s.errors > 0 ? <span style={{ color: HEALTH_VAR.critical }}>{formatCount(s.errors)}</span> : '0'),
      compare: (a, b) => a.errors - b.errors },
    { key: 'entry', header: t('rum.col.entry'), render: (s) => <code>{s.entry_page || '—'}</code> },
    { key: 'last', header: t('rum.col.exit'), render: (s) => <code>{s.last_page || '—'}</code> },
    { key: 'client', header: t('rum.col.browser'), render: (s) => [s.browser, s.os, s.device].filter(Boolean).join(' · ') || '—' },
    { key: 'user', header: t('rum.col.user'), render: (s) => s.user || '—' },
  ]

  return (
    <>
      {open && <SessionPanel app={app} id={open} onClose={() => set('session', '')} />}
      <Panel
        flush
        title={t('rum.tab.sessions')}
        subtitle={t('rum.sessions.hint')}
        actions={
          <label className="rum-toggle">
            <input type="checkbox" checked={onlyErrors} onChange={(e) => set('with', e.target.checked ? 'errors' : '')} />
            {t('rum.sessions.withErrors')}
          </label>
        }
      >
        <Loaded resource={loaded}>
          {(data) => (
            <DataTable columns={columns} rows={data.sessions} rowKey={(s) => s.id} onRowClick={(s) => set('session', s.id)}
              isRowActive={(s) => s.id === open} initialSort={{ key: 'start', direction: 'desc' }} empty={t('rum.sessions.none')} />
          )}
        </Loaded>
      </Panel>
    </>
  )
}

function timelineText(t: ReturnType<typeof useT>, item: RumTimelineItem): string {
  if (item.kind === 'span') return item.detail || item.name
  switch (item.name) {
    case 'browser.page_view':
      return t('rum.tl.pageView')
    case 'browser.route_change':
      return t('rum.tl.route')
    case 'browser.web_vital':
      return `${(item.metric ?? '').toUpperCase()} ${formatVital((item.metric as Vital) || 'load', item.value)}`
    case 'session.start':
      return t('rum.tl.sessionStart')
    case 'session.end':
      return t('rum.tl.sessionEnd')
    default:
      return item.detail || item.name
  }
}

function SessionPanel({ app, id, onClose }: { app: string; id: string; onClose: () => void }) {
  const t = useT()
  const { range } = useQueryState()
  const slice = useSlice(app)
  const loaded = useResource((signal) => getRumSession(slice(), id, signal), [app, id, range.id])
  const d = loaded.data
  return (
    <Panel
      title={t('rum.session.title', { id: shortId(id) })}
      actions={<button type="button" className="button" onClick={onClose}>{t('common.close')}</button>}
    >
      {loaded.loading && !d ? (
        <Spinner />
      ) : loaded.error ? (
        <ErrorState error={loaded.error} onRetry={loaded.reload} />
      ) : d ? (
        <>
          <p className="rum-muted">
            {[d.session.browser, d.session.os, d.session.device, d.session.app_version, d.session.user].filter(Boolean).join(' · ')}
          </p>
          <ol className="rum-timeline">
            {d.timeline.map((item, i) => {
              const failed = item.failed || item.name === 'exception' || item.name.endsWith('crash') || item.name === 'device.anr'
              return (
                <li key={`${item.at}-${i}`} className={failed ? 'rum-tl rum-tl-bad' : 'rum-tl'}>
                  <span className="num rum-tl-at">{formatClock(item.at)}</span>
                  <span className="rum-tl-kind">{item.kind === 'span' ? t('rum.tl.request') : t('rum.tl.event')}</span>
                  <span className="rum-tl-text">
                    {timelineText(t, item)}
                    {item.page && item.kind === 'event' && <code> {item.page}</code>}
                    {item.status ? <span className="num"> · {item.status}</span> : null}
                    {item.duration_ms !== undefined && <span className="num"> · {formatMs(item.duration_ms)}</span>}
                  </span>
                  {item.trace_id && <Link className="rum-tl-trace" to={traceHref(item.trace_id)!}>{t('rum.openTrace')}</Link>}
                </li>
              )
            })}
          </ol>
          {d.truncated && <p className="rum-muted">{t('rum.session.truncated')}</p>}
        </>
      ) : null}
    </Panel>
  )
}

// --- environments -------------------------------------------------------------------

function EnvironmentsTab({ app, mobile = false }: { app: string; mobile?: boolean }) {
  const t = useT()
  const { range, refresh } = useQueryState()
  const slice = useSlice(app)
  const loaded = useResource((signal) => getRumEnvironments(slice(), signal), [app, range.id], refresh.ms)
  const columns = (title: string): Column<RumBreakdownRow>[] => [
    { key: 'value', header: title, render: (r) => r.value },
    { key: 'sessions', header: t('rum.col.sessions'), numeric: true, align: 'right', render: (r) => formatCount(r.sessions),
      compare: (a, b) => a.sessions - b.sessions, magnitude: (r) => r.sessions },
    { key: 'errors', header: t(mobile ? 'rum.col.crashes' : 'rum.col.errors'), numeric: true, align: 'right', render: (r) => formatCount(r.errors) },
    ...(mobile
      ? []
      : [
          { key: 'lcp', header: 'LCP p75', align: 'right' as const, render: (r: RumBreakdownRow) => <VitalCell vital="lcp" value={r.lcp_p75_ms} /> },
          { key: 'load', header: t('rum.col.load'), align: 'right' as const,
            render: (r: RumBreakdownRow) => <span className="num">{formatVital('load', r.load_p75_ms)}</span> },
        ]),
  ]
  const table = (key: string, title: string, rows: RumBreakdownRow[] | null) => (
    <Panel flush title={title} key={key}>
      <DataTable columns={columns(title)} rows={rows ?? []} rowKey={(r) => r.value}
        initialSort={{ key: 'sessions', direction: 'desc' }} empty={t('rum.unrecorded')} pageSize={10} />
    </Panel>
  )
  return (
    <Loaded resource={loaded}>
      {(data) => (
        <div className="rum-env-grid">
          {mobile ? (
            <>
              {table('models', t('rum.env.models'), data.models)}
              {table('oses', t('rum.env.oses'), data.oses)}
              {table('versions', t('rum.col.version'), data.versions)}
            </>
          ) : (
            <>
              {table('browsers', t('rum.env.browsers'), data.browsers)}
              {table('oses', t('rum.env.oses'), data.oses)}
              {table('devices', t('rum.env.devices'), data.devices)}
              {table('versions', t('rum.col.version'), data.versions)}
            </>
          )}
        </div>
      )}
    </Loaded>
  )
}

// --- app start --------------------------------------------------------------------------

function AppStartTab({ app }: { app: string }) {
  const t = useT()
  const { range, refresh } = useQueryState()
  const slice = useSlice(app)
  const loaded = useResource((signal) => getRumAppStarts(slice(), signal), [app, range.id], refresh.ms)
  return (
    <Panel flush title={t('rum.tab.starts')} subtitle={t('rum.starts.hint')}>
      <Loaded resource={loaded}>
        {(data) => (
          <DataTable
            columns={[
              { key: 'type', header: t('rum.col.startType'), render: (s) => s.type || t('rum.unrecorded') },
              { key: 'count', header: t('rum.col.count'), numeric: true, align: 'right', render: (s) => formatCount(s.count) },
              { key: 'p50', header: 'p50', numeric: true, align: 'right', render: (s) => formatMs(s.p50_ms) },
              { key: 'p90', header: 'p90', numeric: true, align: 'right', render: (s) => formatMs(s.p90_ms) },
              { key: 'slow', header: t('rum.col.slowest'),
                render: (s) => (s.slow_trace_id ? <Link to={traceHref(s.slow_trace_id)!}>{t('rum.openTrace')}</Link> : '—') },
            ]}
            rows={data.starts}
            rowKey={(s) => s.type}
            empty={t('rum.starts.none')}
          />
        )}
      </Loaded>
    </Panel>
  )
}

// --- shared -------------------------------------------------------------------------------

function Loaded<T>({
  resource,
  children,
}: {
  resource: { data: T | null; loading: boolean; error: Error | null; reload: () => void }
  children: (data: T) => ReactNode
}) {
  if (resource.loading && !resource.data) return <Spinner />
  if (resource.error) return <ErrorState error={resource.error} onRetry={resource.reload} />
  return resource.data ? <>{children(resource.data)}</> : null
}
