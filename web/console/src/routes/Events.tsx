import { useMemo } from 'react'
import { Link, useSearchParams } from 'react-router'

import { getAlerts, getAnomalies, getChanges, getIncidents } from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { useAppMembers } from '../hooks/useAppMembers'
import { useQueryState, useWindowResolver } from '../state/query'
import { useI18n, useT } from '../i18n/I18nProvider'
import { useSay } from '../i18n/phrase'
import { NameSearch, useFilteredPage } from '../ui/NameSearch'
import { Pager, isPageParam } from '../ui/Pager'
import { formatClock, formatDay, formatDecimal } from '../lib/format'
import type { MetricKind } from '../lib/api'
import { formatMetricValue } from '../rca/evidence'
import { EmptyState, ErrorState, PageHeader, Panel, Spinner } from '../ui/primitives'
import { EVENT_TYPES, buildEvents, countByType, density, inApplication } from '../events/events'
import type { EventSources, EventType, StreamEvent } from '../events/events'
import '../events/events.css'
import { WidenRange } from '../ui/WidenRange'

/*
 * Events: what fired, what shipped, what was declared and what looked strange,
 * on one list, in the order it happened.
 *
 * The four sources are read side by side and settled rather than awaited
 * together: a viewer who may not read incidents, or a change log that is not
 * configured, costs the stream that source and nothing else. Which sources are
 * missing is said under the list, so an empty stretch is never mistaken for a
 * quiet one.
 */

type SourceName = 'changes' | 'alerts' | 'incidents' | 'anomalies'

interface Loaded {
  sources: EventSources
  missing: SourceName[]
  from: number
  to: number
}

const EVENTS_PER_PAGE = 50

export function Events() {
  const { t, tn } = useI18n()
  const { can } = useAuth()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()
  // Inside an application the stream is its events, and the ones that name
  // no service; nothing at all until its members are known.
  const { app, members } = useAppMembers()
  const [params, setParams] = useSearchParams()
  const only = (params.get('type') ?? '') as EventType | ''
  const service = params.get('service') ?? ''
  // In the deps below: the principal arrives after the first render, and a
  // stream read before it would have left alerts and incidents out for good.
  const mayAlerts = can('alerts:read')
  const mayIncidents = can('incidents:read')

  const loaded = useResource<Loaded>(
    async (signal) => {
      const window = resolveWindow()
      const [changes, alerts, incidents, anomalies] = await Promise.allSettled([
        getChanges({ ...window, limit: 500 }, signal),
        // A source the viewer may not read is not missing; it was never theirs.
        mayAlerts ? getAlerts(true, signal) : Promise.resolve(null),
        mayIncidents ? getIncidents({ limit: 200 }, signal) : Promise.resolve(null),
        getAnomalies(window, signal),
      ])
      if (signal.aborted) throw new DOMException('aborted', 'AbortError')
      const missing: SourceName[] = []
      const value = <T,>(name: SourceName, result: PromiseSettledResult<T | null>): T | undefined => {
        if (result.status === 'fulfilled') return result.value ?? undefined
        missing.push(name)
        return undefined
      }
      return {
        sources: {
          changes: value('changes', changes)?.changes,
          alerts: value('alerts', alerts)?.alerts,
          incidents: value('incidents', incidents)?.incidents,
          anomalies: value('anomalies', anomalies)?.anomalies,
        },
        missing,
        from: Date.parse(window.from),
        to: Date.parse(window.to),
      }
    },
    [range.id, env, mayAlerts, mayIncidents],
    refresh.ms,
  )

  const all = useMemo(
    () =>
      loaded.data && (!app || members)
        ? inApplication(buildEvents(loaded.data.sources, loaded.data.from, loaded.data.to), app ? members : null)
        : [],
    [loaded.data, app, members],
  )
  const counts = useMemo(() => countByType(all), [all])
  const shown = useMemo(
    () => all.filter((event) => (!only || event.type === only) && (!service || event.service === service)),
    [all, only, service],
  )
  const bins = useMemo(
    () => (loaded.data ? density(shown, loaded.data.from, loaded.data.to) : []),
    [shown, loaded.data],
  )
  const named = useFilteredPage(shown, (event) => [event.service, event.title, event.detail], EVENTS_PER_PAGE)

  const setParam = (key: string, value: string) =>
    setParams(
      (previous) => {
        const next = new URLSearchParams(previous)
        if (value) next.set(key, value)
        else next.delete(key)
        for (const name of [...next.keys()]) if (isPageParam(name)) next.delete(name)
        return next
      },
      { replace: true },
    )

  return (
    <>
      <PageHeader
        title={t('events.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {loaded.data && <span>{tn('events.count', all.length)}</span>}
          </>
        }
        actions={all.length > 0 ? <NameSearch /> : undefined}
      />

      <Panel flush className="events-panel">
        <div className="events-toolbar">
          <div className="events-types" role="group" aria-label={t('events.filter.type')}>
            <button
              type="button"
              className={only === '' ? 'events-chip is-active' : 'events-chip'}
              aria-pressed={only === ''}
              onClick={() => setParam('type', '')}
            >
              {t('events.type.all')} <span className="num">{all.length}</span>
            </button>
            {EVENT_TYPES.map((type) => (
              <button
                key={type}
                type="button"
                className={only === type ? `events-chip is-active type-${type}` : `events-chip type-${type}`}
                aria-pressed={only === type}
                disabled={counts[type] === 0 && only !== type}
                onClick={() => setParam('type', only === type ? '' : type)}
              >
                <span className="events-chip-mark" aria-hidden="true" />
                {t(`events.type.${type}`)} <span className="num">{counts[type]}</span>
              </button>
            ))}
          </div>
          {service && (
            <button type="button" className="button" onClick={() => setParam('service', '')}>
              {t('events.filter.clearService', { service })}
            </button>
          )}
        </div>

        {(loaded.loading && !loaded.data) || (app && !members) ? (
          <Spinner label={t('events.loading')} />
        ) : loaded.error ? (
          <ErrorState error={loaded.error} onRetry={loaded.reload} />
        ) : (
          <>
            <Density bins={bins} label={t('events.density')} />
            {shown.length === 0 ? (
              <EmptyState title={t('events.none')} hint={t('events.none.hint')} action={<WidenRange />} />
            ) : named.filtered.length === 0 ? (
              <EmptyState title={t('list.filter.none')} />
            ) : (
              <>
                <Timeline events={named.shown} onService={(name) => setParam('service', name)} />
                <Pager page={named.page} />
              </>
            )}
            {loaded.data && loaded.data.missing.length > 0 && (
              <p className="events-missing">
                {t('events.missing', {
                  sources: loaded.data.missing.map((name) => t(`events.source.${name}`)).join(', '),
                })}
              </p>
            )}
          </>
        )}
      </Panel>
    </>
  )
}

/** Where in the window things clustered, before anybody reads a row. */
function Density({ bins, label }: { bins: ReturnType<typeof density>; label: string }) {
  const peak = Math.max(1, ...bins.map((bin) => bin.critical + bin.warning + bin.info))
  return (
    <div className="events-density" role="img" aria-label={label}>
      {bins.map((bin) => {
        const total = bin.critical + bin.warning + bin.info
        return (
          <span key={bin.from} className="events-bin" title={`${formatClock(new Date(bin.from))} · ${total}`}>
            <span className="events-bin-stack" style={{ height: `${(total / peak) * 100}%` }}>
              {bin.critical > 0 && <span className="lvl-critical" style={{ flexGrow: bin.critical }} />}
              {bin.warning > 0 && <span className="lvl-warning" style={{ flexGrow: bin.warning }} />}
              {bin.info > 0 && <span className="lvl-info" style={{ flexGrow: bin.info }} />}
            </span>
          </span>
        )
      })}
    </div>
  )
}

function dayOf(at: number): string {
  return formatDay(new Date(at), true)
}

const KNOWN_METRICS = new Set(['latency_p99', 'latency_p50', 'error_rate', 'rate'])

/** An anomaly in the reader's words and units; anything else as recorded. */
function eventTitle(event: StreamEvent, t: (key: string, params?: Record<string, string | number>) => string): string {
  const measure = event.measure
  if (!measure || !KNOWN_METRICS.has(measure.metric)) return event.title
  const metric = measure.metric as MetricKind
  return t('events.anomaly', {
    metric: t(`rca.metric.${metric}`),
    current: formatMetricValue(metric, measure.current),
    baseline: formatMetricValue(metric, measure.baseline),
    ratio: measure.baseline > 0 ? formatDecimal(measure.current / measure.baseline, 1) : '∞',
  })
}

function Timeline({ events, onService }: { events: StreamEvent[]; onService: (service: string) => void }) {
  const t = useT()
  const say = useSay()
  let lastDay = ''
  return (
    <ol className="events-timeline">
      {events.map((event) => {
        const day = dayOf(event.at)
        const heading = day !== lastDay
        lastDay = day
        return (
          <li key={event.id} className={`events-row lvl-${event.level} type-${event.type}`}>
            {heading && <div className="events-day">{day}</div>}
            <span className="events-time num">{formatClock(new Date(event.at))}</span>
            <span className="events-marker" aria-hidden="true" />
            <span className="events-type">{t(`events.kind.${event.type}`)}</span>
            <span className="events-body">
              <Link className="events-title" to={event.href}>
                {eventTitle(event, t)}
              </Link>
              {event.detail && <span className="events-detail">{say(event.detailPhrase, event.detail)}</span>}
            </span>
            {event.service && (
              <button type="button" className="events-service" onClick={() => onService(event.service)}>
                {event.service}
              </button>
            )}
          </li>
        )
      })}
    </ol>
  )
}
