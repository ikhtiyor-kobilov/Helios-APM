import { useMemo, useState } from 'react'
import { Link } from 'react-router'

import { analyzeRootCause, ApiError } from '../lib/api'
import type { MetricKind, RCACause, RCAResult, RCAWeights, SeriesPoint } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useI18n, useT } from '../i18n/I18nProvider'
import { useSay } from '../i18n/phrase'
import { useQueryState, useWindowResolver } from '../state/query'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { EmptyState, ErrorState, Panel, Pill, Spinner } from '../ui/primitives'
import { formatClock, formatDecimal } from '../lib/format'
import {
  CONFIDENCE_KEY,
  causeSubject,
  changeLabel,
  confidenceOf,
  evidenceTerms,
  formatMetricValue,
  metricLabel,
} from './evidence'
import './rca.css'
import { WidenRange } from '../ui/WidenRange'

/*
 * The answer to "why", with its working shown.
 *
 * Every other view here reports what happened. This one makes a claim about
 * cause, which is a different kind of statement and needs a different kind of
 * evidence: the ranking is a weighted sum of four terms, and each term is on
 * screen with the number it came from and the points it contributed. An
 * operator who disagrees with a rank can see exactly which term produced it.
 *
 * The analysis runs once per service, window and metric, and never on the
 * refresh interval: it is a dozen ClickHouse queries and a question somebody
 * asked, not a dashboard tile.
 */

const SYMPTOM = 'var(--accent-500)'
const CANDIDATE = 'var(--secondary-500)'

/* Values only; the label is looked up at render, because this is built at
   import time before a locale has been resolved. */
const METRICS: { id: MetricKind; labelKey: string }[] = [
  { id: 'latency_p99', labelKey: 'rca.metric.p99' },
  { id: 'error_rate', labelKey: 'rca.metric.errors' },
  { id: 'rate', labelKey: 'rca.metric.throughput' },
]

export function RootCausePanel({ service, operation }: { service: string; operation?: string }) {
  const t = useT()
  const { range, env } = useQueryState()
  const resolveWindow = useWindowResolver()
  const [metric, setMetric] = useState<MetricKind>('latency_p99')

  const analysis = useResource<RCAResult>(
    (signal) =>
      analyzeRootCause({ ...resolveWindow(), service, ...(operation ? { operation } : {}), metric }, signal),
    [service, operation, metric, range.id, env],
  )

  return (
    <Panel
      title={t('rca.title')}
      subtitle={t('rca.subtitle', { service })}
      actions={
        <div className="rca-controls">
          <div className="rca-metrics" role="group" aria-label={t('rca.metricGroup')}>
            {METRICS.map((choice) => (
              <button
                key={choice.id}
                type="button"
                className="button"
                aria-pressed={choice.id === metric}
                onClick={() => setMetric(choice.id)}
              >
                {t(choice.labelKey)}
              </button>
            ))}
          </div>
          <button type="button" className="button" onClick={analysis.reload} disabled={analysis.loading}>
            {analysis.refreshing ? t('rca.analysing') : t('rca.rerun')}
          </button>
        </div>
      }
    >
      <PanelBody analysis={analysis} metric={metric} service={service} />
    </Panel>
  )
}

function PanelBody({
  analysis,
  metric,
  service,
}: {
  analysis: ReturnType<typeof useResource<RCAResult>>
  metric: MetricKind
  service: string
}) {
  const t = useT()
  if (analysis.loading) {
    return <Spinner label={t('rca.loading', { metric: metricLabel(t, metric), service })} />
  }

  if (analysis.error) {
    // A server without a control plane answers 503 here. That is a deployment
    // fact, not a failure of the request, and it reads better as a state than
    // as an error with a retry button.
    if (analysis.error instanceof ApiError && analysis.error.status === 503) {
      return (
        <EmptyState
          title={t('rca.unavailable')}
          hint={analysis.error.message}
        />
      )
    }
    if (analysis.error instanceof ApiError && analysis.error.status === 404) {
      return (
        <EmptyState
          title={t('rca.tooShort', { service })}
          hint={t('rca.tooShort.hint')} action={<WidenRange />}
        />
      )
    }
    return <ErrorState error={analysis.error} onRetry={analysis.reload} />
  }

  const result = analysis.data
  if (result?.status === 'insufficient') {
    return <EmptyState title={t('rca.tooShort', { service })} hint={t('rca.tooShort.hint')} action={<WidenRange />} />
  }
  // Not just "did a body arrive": a 200 is not a promise that the body is an
  // analysis. A proxy answering the POST with an SSO page, a cached
  // index.html, or an older API that never had this endpoint all parse into
  // something without a symptom, and reading through it threw inside render —
  // which, with no boundary above, blanked the whole service page rather than
  // this panel. A body that cannot be read is the same state as no body.
  if (!result?.symptom) return <EmptyState title={t('rca.nothing')} />

  return <Result result={result} />
}

function Result({ result }: { result: RCAResult }) {
  const t = useT()
  const say = useSay()
  const shift = result.change_point
  const metric = result.symptom.metric
  // Go marshals a nil slice as null, so an absent list arrives as null rather
  // than as []. Every other list here is already read through ?? for that
  // reason; this one carried the assumption that the server always sends [].
  const causes = result.causes ?? []

  return (
    <div className="rca">
      {/* With no shift the empty state below says so in the reader's own
          language; the server's English sentence beside it only repeated it,
          and in a translated console it was the one line left in English. */}
      {shift && <p className="rca-narrative">{say(result.narrative_phrase, result.narrative)}</p>}

      {shift && (
        <dl className="rca-shift" role="group" aria-label={t('rca.shift.group')}>
          <div>
            <dt>{t('rca.shift.changedAt')}</dt>
            <dd className="num">{formatClock(shift.timestamp)}</dd>
          </div>
          <div>
            <dt>{t('rca.shift.before')}</dt>
            <dd className="num">{formatMetricValue(metric, shift.before)}</dd>
          </div>
          <div>
            <dt>{t('rca.shift.after')}</dt>
            <dd className="num">{formatMetricValue(metric, shift.after)}</dd>
          </div>
          <div>
            <dt>{t('rca.shift.amount')}</dt>
            <dd className="num">{formatDecimal(shift.magnitude, 1)}σ</dd>
          </div>
        </dl>
      )}

      {causes.length === 0 ? (
        <EmptyState
          title={shift ? t('rca.noCandidate') : t('rca.noShift')}
          hint={
            shift ? t('rca.noCandidate.hint') : t('rca.noShift.hint')
          }
        />
      ) : (
        <ol className="rca-list">
          {causes.map((cause, index) => (
            <Cause
              key={`${cause.kind}:${causeSubject(cause)}`}
              cause={cause}
              rank={index + 1}
              weights={result.weights}
              symptomSeries={result.symptom_series ?? []}
              symptomLabel={result.symptom.service}
              expanded={index === 0}
            />
          ))}
        </ol>
      )}

      {(result.notes ?? []).length > 0 && (
        <ul className="rca-notes">
          {(result.notes ?? []).map((note, index) => (
            <li key={note}>{say(result.note_phrases?.[index], note)}</li>
          ))}
        </ul>
      )}
    </div>
  )
}

function Cause({
  cause,
  rank,
  weights,
  symptomSeries,
  symptomLabel,
  expanded: initiallyExpanded,
}: {
  cause: RCACause
  rank: number
  weights: RCAWeights
  symptomSeries: SeriesPoint[]
  symptomLabel: string
  expanded: boolean
}) {
  const { t, tn } = useI18n()
  const say = useSay()
  const [open, setOpen] = useState(initiallyExpanded)
  const subject = causeSubject(cause)
  const confidence = confidenceOf(cause.score)
  const terms = useMemo(() => evidenceTerms(t, cause, weights), [t, cause, weights])
  const chart = useMemo(
    () => alignSeries(symptomSeries, cause.series ?? []),
    [symptomSeries, cause.series],
  )

  return (
    <li className={`rca-cause rca-${confidence}`}>
      <button
        type="button"
        className="rca-head"
        aria-expanded={open}
        onClick={() => setOpen((was) => !was)}
      >
        <span className="rca-rank num">{rank}</span>
        <span className="rca-subject">
          <span className="rca-name">{subject}</span>
          <span className="rca-sub">
            {t(cause.kind === 'call' ? 'rca.kind.call' : 'rca.kind.service')} · {tn('rca.hops', cause.hops)}
          </span>
        </span>
        <span className="rca-score">
          <span className="rca-bar" aria-hidden="true">
            <span className="rca-bar-fill" style={{ width: `${Math.round(cause.score * 100)}%` }} />
          </span>
          <span className="rca-score-value num">{formatDecimal(cause.score, 2)}</span>
          <span className="rca-confidence">{t(CONFIDENCE_KEY[confidence])}</span>
        </span>
      </button>

      {open && (
        <div className="rca-body">
          <p className="rca-summary">{say(cause.summary_phrase, cause.summary)}</p>

          <table className="rca-terms">
            <caption className="sr-only">{t('rca.table.caption', { subject })}</caption>
            <thead>
              <tr>
                <th scope="col">{t('rca.table.term')}</th>
                <th scope="col">{t('rca.table.evidence')}</th>
                <th scope="col" className="num">
                  {t('rca.table.weight')}
                </th>
                <th scope="col" className="num">
                  {t('rca.table.points')}
                </th>
              </tr>
            </thead>
            <tbody>
              {terms.map((term) => (
                <tr key={term.id}>
                  <th scope="row">{term.label}</th>
                  <td>
                    <span className="rca-term-detail">{term.detail}</span>
                    <span className="rca-term-bar" aria-hidden="true">
                      <span className="rca-term-fill" style={{ width: `${Math.round(term.share * 100)}%` }} />
                    </span>
                  </td>
                  <td className="num">{formatDecimal(term.weight, 2)}</td>
                  <td className="num">{formatDecimal(term.points, 3)}</td>
                </tr>
              ))}
              <tr className="rca-total">
                <th scope="row">{t('rca.table.score')}</th>
                <td>{t('rca.table.sum')}</td>
                <td className="num">1.00</td>
                <td className="num">{formatDecimal(cause.score, 3)}</td>
              </tr>
            </tbody>
          </table>

          {chart.timestamps.length > 0 && (
            <div className="rca-chart">
              <TimeSeriesChart
                label={t('rca.chart.label', { metric: metricLabel(t, cause.metric), subject, symptom: symptomLabel })}
                height={150}
                timestamps={chart.timestamps}
                format={(value) => formatMetricValue(cause.metric, value)}
                series={[
                  { id: 'candidate', label: subject, values: chart.candidate, color: CANDIDATE },
                  { id: 'symptom', label: symptomLabel, values: chart.symptom, color: SYMPTOM, weight: 'soft' },
                ]}
              />
            </div>
          )}

          {cause.change && (
            <div className="rca-change">
              <div className="rca-change-head">
                <Pill>{cause.change.kind}</Pill>
                <span className="rca-change-label">{changeLabel(cause.change)}</span>
                <span className="rca-change-time num">{formatClock(cause.change.occurred_at)}</span>
              </div>
              <p className="rca-change-detail">
                {[
                  cause.change.title,
                  cause.change.author && `by ${cause.change.author}`,
                  cause.change.previous_version && `from ${cause.change.previous_version}`,
                  cause.change.commit_sha && cause.change.commit_sha.slice(0, 10),
                ]
                  .filter(Boolean)
                  .join(' · ')}
              </p>
            </div>
          )}

          {cause.kind === 'service' && cause.service && (
            <Link className="button" to={`/services/${encodeURIComponent(cause.service)}`}>
              {t('focusMap.open', { service: cause.service })}
            </Link>
          )}
        </div>
      )}
    </li>
  )
}

/** Puts both series on one x axis by timestamp.
 *
 *  A bucket either series is missing becomes a gap rather than a zero: the two
 *  are read against each other, and inventing a value in one of them is
 *  exactly the kind of thing this panel exists to avoid. */
export function alignSeries(
  symptom: SeriesPoint[],
  candidate: SeriesPoint[],
): { timestamps: string[]; symptom: (number | null)[]; candidate: (number | null)[] } {
  // Keyed by instant rather than by the string: the two series come from the
  // same API and agree today, but pairing on text would fail silently the day
  // one of them is rendered with milliseconds and the other without.
  const index = (points: SeriesPoint[]) =>
    new Map(points.map((point) => [new Date(point.timestamp).getTime(), point.value]))

  const bySymptom = index(symptom)
  const byCandidate = index(candidate)

  const instants = [...new Set([...bySymptom.keys(), ...byCandidate.keys()])].sort((a, b) => a - b)
  return {
    timestamps: instants.map((at) => new Date(at).toISOString()),
    symptom: instants.map((at) => bySymptom.get(at) ?? null),
    candidate: instants.map((at) => byCandidate.get(at) ?? null),
  }
}
