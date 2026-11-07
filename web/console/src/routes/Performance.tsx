import { useMemo } from 'react'

import { getAnomalies, getChanges, getPredictions } from '../lib/api'
import type { ChartMarker } from '../charts/TimeSeriesChart'
import { useResource } from '../hooks/useResource'
import { useAppMembers } from '../hooks/useAppMembers'
import { useAppWindowResolver, useQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { EmptyState, PageHeader, Panel, Pill, Spinner } from '../ui/primitives'
import { RequestInsight } from '../insight/RequestInsight'
import { RequestScorecard } from '../insight/RequestScorecard'
import { RequestCharts } from '../insight/RequestCharts'
import { AnomalyRow, PredictionRow } from '../incident/IncidentCenter'
import '../transactions/transactions.css'
import { Sections } from '../ui/Sections'
import '../incident/center.css'
import './routes.css'

/*
 * Performance: the selected application's requests against their baseline,
 * and every detector's opinion of them, one tab each.
 *
 * The charts are the request grading's (each call against its own normal)
 * with the comparison window dashed beneath; deploys are marked on them,
 * because the first question about a step in a chart is what shipped there.
 * On their own tabs: what the Holt-Winters and change-point detectors flagged,
 * and what is trending into a ceiling. Each
 * says plainly when it has nothing to say — "no deviation" is a finding,
 * a baseline too young to judge is a different one.
 */

const SYSTEM = { entry: true }

// The kinds a chart marks: what was shipped or switched, not every note.
const MARKED = new Set(['deploy', 'rollback', 'config', 'feature_flag'])

export function Performance() {
  const t = useT()
  const resolveAppWindow = useAppWindowResolver()
  const { range, env, app, refresh } = useQueryState()
  const { members } = useAppMembers()
  const scope = useMemo(() => (members ? { services: members, entry: true } : SYSTEM), [members])

  const changes = useResource((signal) => getChanges({ ...resolveAppWindow(), limit: 200 }, signal).catch(() => null), [range.id, env, app], refresh.ms)
  // The API analyses the application's own services when one is selected.
  const anomalies = useResource((signal) => getAnomalies(resolveAppWindow(), signal), [range.id, env, app], refresh.ms)
  const predictions = useResource((signal) => getPredictions(resolveAppWindow(), signal).catch(() => null), [range.id, env, app], refresh.ms)

  const markers = useMemo<ChartMarker[]>(
    () =>
      (changes.data?.changes ?? [])
        .filter((change) => MARKED.has(change.kind))
        .map((change) => ({
          id: `change:${change.id}`,
          at: change.occurred_at,
          label: [change.service, change.kind, change.version].filter(Boolean).join(' '),
        })),
    [changes.data],
  )

  const flagged = anomalies.data?.anomalies ?? []
  const trending = predictions.data?.predictions ?? []

  return (
    <>
      <PageHeader
        title={t('perf.title')}
        meta={
          <>
            <span>{range.label.toLowerCase()}</span>
            {env && <Pill>{env}</Pill>}
          </>
        }
      />

      {app && !members ? (
        <Panel>
          <Spinner label={t('perf.loading')} />
        </Panel>
      ) : (
        <RequestInsight scope={scope} title={app || t('overview.allServices')}>
          <Sections
            label={t('perf.title')}
            sections={[
              {
                id: 'dashboard',
                label: t('map.tab.dashboard'),
                content: (
                  <Panel title={t('perf.score')} subtitle={t('perf.score.hint')}>
                    <RequestScorecard />
                  </Panel>
                ),
              },
              { id: 'trends', label: t('section.trends'), content: <RequestCharts markers={markers} /> },
              {
                id: 'anomalies',
                label: t('center.anomalies'),
                count: flagged.length,
                content: (
                  <div className="app-lower">
                    <Panel title={t('center.anomalies')} subtitle={t('perf.anomalies.hint')}>
                      {anomalies.loading && !anomalies.data ? (
                        <Spinner label={t('perf.loading')} />
                      ) : anomalies.error ? (
                        <EmptyState title={t('perf.anomalies.unavailable')} />
                      ) : flagged.length === 0 ? (
                        <EmptyState title={t('perf.anomalies.none')} hint={t('perf.anomalies.none.hint')} />
                      ) : (
                        <ul className="center-list">
                          {flagged.map((anomaly) => (
                            <AnomalyRow key={`${anomaly.subject}-${anomaly.metric}-${anomaly.timestamp}`} anomaly={anomaly} />
                          ))}
                        </ul>
                      )}
                    </Panel>

                    <Panel title={t('center.projections')} subtitle={t('perf.predictions.hint')}>
                      {predictions.loading && !predictions.data ? (
                        <Spinner label={t('perf.loading')} />
                      ) : trending.length === 0 ? (
                        <EmptyState title={t('center.projections.empty')} />
                      ) : (
                        <ul className="center-list">
                          {trending.map((prediction) => (
                            <PredictionRow key={`${prediction.subject}-${prediction.metric}`} prediction={prediction} />
                          ))}
                        </ul>
                      )}
                    </Panel>
                  </div>
                ),
              },
            ]}
          />
        </RequestInsight>
      )}
    </>
  )
}
