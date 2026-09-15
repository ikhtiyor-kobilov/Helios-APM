import { Link, useLocation } from 'react-router'

import { getAlerts, getIncidents, getSLOs } from '../lib/api'
import type { Alert, Incident, SLO } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState } from '../state/query'
import { useI18n } from '../i18n/I18nProvider'
import { formatRelative } from '../lib/format'
import { rankConcerns } from './concerns'
import type { Concern } from './concerns'
import './now.css'

/*
 * The first thing the overview says: whether anything is wrong.
 *
 * The three requests are settled rather than awaited together, the same way
 * the service map's overlays are. A viewer who may read services but not
 * alerts, or an incident store that is down, costs this band one of its three
 * sources and nothing else — the page must not fail to answer "is anything
 * broken" because one of the three ways of knowing is unavailable.
 *
 * When every source is silent the band says so in one line and gets out of the
 * way. An empty panel of scaffolding is a screen that has to be read before it
 * can be dismissed.
 */

/** Slower than the service table's poll: these are minute-scale facts, and a
 *  band that redraws every few seconds is one nobody can read. */
const REFRESH_MS = 30_000

export function NowBand() {
  const { t, tn } = useI18n()
  const { env } = useQueryState()
  const { search } = useLocation()

  const loaded = useResource(
    async (signal) => {
      const [incidents, alerts, slos] = await Promise.allSettled([
        // `unresolved` rather than `open`: an acknowledged incident is still
        // open, and the limit is applied before this component's own filter,
        // so asking for everything would let fifty resolved incidents crowd
        // out the one that is running.
        getIncidents({ status: 'unresolved', limit: 50 }, signal),
        getAlerts(false, signal),
        getSLOs(signal),
      ])
      return {
        incidents: incidents.status === 'fulfilled' ? (incidents.value.incidents ?? []) : ([] as Incident[]),
        alerts: alerts.status === 'fulfilled' ? (alerts.value.alerts ?? []) : ([] as Alert[]),
        slos: slos.status === 'fulfilled' ? (slos.value.slos ?? []) : ([] as SLO[]),
        // Three failures is not the same as three quiet sources, and the
        // difference is the whole value of this band.
        silent: [incidents, alerts, slos].every((result) => result.status === 'rejected'),
      }
    },
    [],
    REFRESH_MS,
  )

  // Nothing is rendered until the first answer: a skeleton at the top of the
  // page would push the table down and then pull it back up.
  if (!loaded.data) return null

  if (loaded.data.silent) {
    return (
      <p className="now-line now-unknown" role="status">
        {t('now.unavailable')}
      </p>
    )
  }

  const { concerns, more } = rankConcerns({
    incidents: loaded.data.incidents,
    alerts: loaded.data.alerts,
    slos: loaded.data.slos,
    ...(env ? { env } : {}),
    search,
  })

  if (concerns.length === 0) {
    return (
      <p className="now-line now-clear" role="status">
        {t('now.clear')}
      </p>
    )
  }

  return (
    <section className="now" aria-label={t('now.title')}>
      <ul className="now-list">
        {concerns.map((concern) => (
          <ConcernRow key={concern.key} concern={concern} />
        ))}
      </ul>
      {more > 0 && (
        <p className="now-more">
          <Link to={`/alerts${search}`}>{tn('now.more', more)}</Link>
        </p>
      )}
    </section>
  )
}

const KIND_KEY = {
  incident: 'now.kind.incident',
  alert: 'now.kind.alert',
  budget: 'now.kind.budget',
} as const

function ConcernRow({ concern }: { concern: Concern }) {
  const { t } = useI18n()
  return (
    <li className={`now-row now-${concern.severity}`}>
      {/* The whole row is the link, so the target is as large as the row is —
          a five-pixel anchor on the service name is a miss at three in the
          morning. */}
      <Link className="now-link" to={concern.href}>
        <span className="now-kind">{t(KIND_KEY[concern.kind])}</span>
        <span className="now-what">
          <span className="now-service">{concern.service || concern.title}</span>
          {/* Three pieces, narrowing: which service, which rule or incident,
              and then the server's own sentence about the numbers. The name is
              dropped when it only repeats the service. */}
          {concern.title && concern.title !== concern.service && (
            <span className="now-name">{concern.title}</span>
          )}
          {concern.detail && <span className="now-detail">{concern.detail}</span>}
        </span>
        {concern.since && <span className="now-since">{formatRelative(concern.since)}</span>}
      </Link>
    </li>
  )
}
