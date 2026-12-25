import { timeOf } from '../lib/clock'
import { useEffect, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'

import { useAuth } from '../auth/AuthProvider'
import { Sparkline } from '../charts/Sparkline'
import { useResource } from '../hooks/useResource'
import { useI18n } from '../i18n/I18nProvider'
import { getIncidents, getServiceTrends } from '../lib/api'
import { formatDurationNs, formatPercent, formatRate, formatRelative } from '../lib/format'
import { HEALTH_KEY, HEALTH_VAR, healthOf } from '../lib/health'
import { ruleTitle } from '../lib/ruleTitle'
import { severityLabel } from '../lib/severity'
import { alignTrends } from '../lib/trends'
import { useQueryState, useWindowResolver } from '../state/query'
import { useWatchlist } from '../watchlist/WatchlistProvider'
import { tvOrder, tvPage } from './tvLayout'
import './tv.css'

/*
 * The wall display: a screen in the office that a room reads from across it.
 *
 * No rail, no header, no controls — big numbers, the worst service top-left,
 * the open incidents along the bottom and a clock that proves the picture is
 * live. It shows the starred services when there are any, otherwise all of
 * them, a page at a time, turning every 15 seconds. Esc goes back.
 */

const PER_PAGE = 12
const TURN_MS = 15_000
const POLL_MS = 30_000

export function TvMode() {
  const { t, tn } = useI18n()
  const navigate = useNavigate()
  const { search } = useLocation()
  const { can } = useAuth()
  const { services, range, env, live } = useQueryState()
  const resolveWindow = useWindowResolver()
  const { watched } = useWatchlist()
  const now = useClock()
  const [page, setPage] = useState(0)
  const idle = useIdleCursor()
  useWakeLock()

  const trends = useResource(
    (signal) => getServiceTrends({ ...resolveWindow(), buckets: 30 }, signal).catch(() => null),
    [range.id, env],
    POLL_MS,
  )
  const readIncidents = can('incidents:read')
  const incidents = useResource(
    (signal) => (readIncidents ? getIncidents({ status: 'unresolved', limit: 50 }, signal) : Promise.resolve({ incidents: [] })),
    [readIncidents],
    POLL_MS,
  )

  const rows = useMemo(() => {
    const summaries = services.data?.services ?? []
    const byName = new Map(summaries.map((service) => [service.name, service]))
    return tvOrder(
      summaries.map((service) => ({ name: service.name, health: healthOf(service), calls: service.calls })),
      watched,
    ).map((row) => ({ ...row, summary: byName.get(row.name) }))
  }, [services.data, watched])
  const trendOf = useMemo(
    () => (trends.data ? alignTrends(trends.data.trends ?? [], trends.data).byService : null),
    [trends.data],
  )

  const shown = tvPage(rows, PER_PAGE, page)
  useEffect(() => {
    if (shown.pages < 2) return
    const timer = setInterval(() => setPage((at) => at + 1), TURN_MS)
    return () => clearInterval(timer)
  }, [shown.pages])

  // The wall screen is outside the shell, whose hook names every other tab.
  useEffect(() => {
    document.title = `${t('tv.title')} · SIRIUS`
    return () => {
      document.title = 'SIRIUS'
    }
  }, [t])

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape' && !document.fullscreenElement) navigate({ pathname: '/', search })
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [navigate, search])

  const open = incidents.data?.incidents ?? []
  const unhealthy = rows.filter((row) => row.health === 'critical' || row.health === 'error' || row.health === 'warn').length

  return (
    <div className={idle ? 'tv is-idle' : 'tv'}>
      <header className="tv-head">
        {/* The screen's name for a screen reader; the wall shows the brand. */}
        <h1 className="visually-hidden">{t('tv.title')}</h1>
        <div className="tv-brand">
          SIRIUS
          <span className="tv-scope">{watched.length > 0 ? t('tv.scope.watched') : t('tv.scope.all')}</span>
        </div>
        <div className="tv-live" role="status">
          <span className={live.connected ? 'tv-live-dot is-on' : 'tv-live-dot'} aria-hidden="true" />
          {live.connected ? t('tv.live') : t('tv.notLive')}
          <span className="tv-window">{range.label}</span>
        </div>
        <time className="tv-clock num" dateTime={now.toISOString()}>
          {timeOf(now, true)}
        </time>
        <div className="tv-actions">
          <button
            type="button"
            className="button"
            onClick={() => {
              if (document.fullscreenElement) void document.exitFullscreen()
              else void document.documentElement.requestFullscreen?.().catch(() => {})
            }}
          >
            {t('tv.fullscreen')}
          </button>
          <Link className="button" to={{ pathname: '/', search }}>
            {t('tv.exit')}
          </Link>
        </div>
      </header>

      <section className="tv-kpis" aria-label={t('tv.summary')}>
        <Kpi label={t('tv.kpi.services')} value={String(rows.length)} />
        <Kpi label={t('tv.kpi.unhealthy')} value={String(unhealthy)} tone={unhealthy > 0 ? 'error' : 'ok'} />
        {readIncidents && <Kpi label={t('tv.kpi.incidents')} value={String(open.length)} tone={open.length > 0 ? 'critical' : 'ok'} />}
      </section>

      {rows.length === 0 ? (
        <p className="tv-empty">{services.loading ? t('tv.loading') : t('tv.empty')}</p>
      ) : (
        <ul className="tv-grid">
          {shown.items.map((row) => (
            <li key={row.name} className={`tv-tile tv-${row.health}`}>
              <div className="tv-tile-head">
                <span className="tv-name">{row.name}</span>
                <span className="tv-health">
                  <span className="tv-health-dot" style={{ background: HEALTH_VAR[row.health] }} aria-hidden="true" />
                  {t(HEALTH_KEY[row.health])}
                </span>
              </div>
              {row.summary ? (
                <dl className="tv-numbers num">
                  <div>
                    <dt>{t('watch.rate')}</dt>
                    <dd>{formatRate(row.summary.calls_per_sec)}</dd>
                  </div>
                  <div>
                    <dt>{t('watch.errors')}</dt>
                    <dd>{formatPercent(row.summary.error_rate)}</dd>
                  </div>
                  <div>
                    <dt>p95</dt>
                    <dd>{formatDurationNs(row.summary.latency.p95_ns)}</dd>
                  </div>
                </dl>
              ) : (
                <p className="tv-quiet">{t('watch.quiet')}</p>
              )}
              {trendOf?.has(row.name) && (
                <Sparkline values={trendOf.get(row.name)!.calls} label={t('watch.trend', { name: row.name })} color={HEALTH_VAR[row.health]} width={320} height={40} />
              )}
            </li>
          ))}
        </ul>
      )}

      <footer className="tv-foot">
        {shown.pages > 1 && <span className="tv-page num">{t('tv.page', { page: shown.page + 1, pages: shown.pages })}</span>}
        {readIncidents && (
          <ol className="tv-incidents" aria-label={tn('tv.incidents', open.length)}>
            {open.length === 0 ? (
              <li className="tv-incident is-calm">{t('tv.noIncidents')}</li>
            ) : (
              open.slice(0, 4).map((incident) => (
                <li key={incident.id} className={`tv-incident sev-${incident.severity}`}>
                  <strong>{severityLabel(t, incident.severity)}</strong>
                  {/* The service first: "No telemetry" four times over says
                      nothing until it says from where. */}
                  {incident.service && <span className="tv-incident-service">{incident.service}</span>}
                  <span className="tv-incident-title">{ruleTitle(t, incident.title)}</span>
                  <span className="tv-incident-age">{formatRelative(incident.started_at, now)}</span>
                </li>
              ))
            )}
          </ol>
        )}
      </footer>
    </div>
  )
}

function Kpi({ label, value, tone }: { label: string; value: string; tone?: 'ok' | 'error' | 'critical' }) {
  return (
    <div className={tone ? `tv-kpi tv-kpi-${tone}` : 'tv-kpi'}>
      <span className="tv-kpi-value num">{value}</span>
      <span className="tv-kpi-label">{label}</span>
    </div>
  )
}

/** The time, a tick a second: the one moving thing that says the screen has
 *  not frozen. */
function useClock(): Date {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 1000)
    return () => clearInterval(timer)
  }, [])
  return now
}

/** True after three seconds without the mouse moving: a pointer parked in the
 *  middle of a wall screen is a smudge on it. */
function useIdleCursor(): boolean {
  const [idle, setIdle] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => {
    const wake = () => {
      setIdle(false)
      clearTimeout(timer.current)
      timer.current = setTimeout(() => setIdle(true), 3000)
    }
    wake()
    window.addEventListener('pointermove', wake)
    return () => {
      window.removeEventListener('pointermove', wake)
      clearTimeout(timer.current)
    }
  }, [])
  return idle
}

/** Keeps the screen from sleeping where the browser allows it (a secure
 *  context); elsewhere the display's own power settings decide. */
function useWakeLock() {
  useEffect(() => {
    let lock: { release: () => Promise<void> } | null = null
    const nav = navigator as Navigator & { wakeLock?: { request: (type: 'screen') => Promise<{ release: () => Promise<void> }> } }
    const take = () => {
      if (document.visibilityState !== 'visible' || !nav.wakeLock) return
      nav.wakeLock
        .request('screen')
        .then((taken) => {
          lock = taken
        })
        .catch(() => {})
    }
    take()
    // The browser lets go of the lock when the tab is hidden; take it again.
    document.addEventListener('visibilitychange', take)
    return () => {
      document.removeEventListener('visibilitychange', take)
      void lock?.release().catch(() => {})
    }
  }, [])
}
