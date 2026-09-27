import { useMemo, useState } from 'react'
import type { ReactNode } from 'react'
import { Link } from 'react-router'

import {
  ApiError,
  getAutopsy,
  getIncidentPlaybook,
  getInvestigation,
  requestInvestigation,
  sendIncidentAction,
} from '../lib/api'
import type {
  Autopsy,
  IncidentActionRequest,
  Evidence,
  Investigation,
  Playbook,
  RootCauseCandidate,
  ScoreTerm,
  SignalEvent,
  StatementFinding,
} from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { EmptyState, ErrorState, Panel, Pill, Spinner } from '../ui/primitives'
import { Explain } from '../ui/Explain'
import { useConfirm } from '../ui/Confirm'
import { useToast } from '../ui/Toast'
import { formatClock, formatCount, formatDurationNs, formatRelative, isSetTime, shortId } from '../lib/format'
import { chainSteps, cursorAt, focusServices, sectionsFor, splitAtCursor } from './investigation'
import { CodePanel } from '../code/CodePanel'
import { FocusMap } from './FocusMap'
import { AnswerCard } from './AnswerCard'
import { ImpactLine } from '../analysis/BusinessImpact'
import { TimeMachine } from './TimeMachine'
import './incident.css'

/*
 * The investigation, in the order an outage is actually reasoned about:
 * root cause, why we say so, when it started, what backs it, how it spread,
 * how wide it is, what happened when, what changed, which traces show it,
 * what to do, and only then the write-up.
 *
 * Every number on this page is arithmetic the engine has already shown its
 * work for. Nothing here computes a score, and nothing rounds one into a
 * percentage: a score is evidence, not a probability, and the API says so in
 * the field beside it.
 *
 * An incident nothing has analysed yet answers 404, which is not an empty
 * investigation. "Nobody has looked at this" is a state with a button; "the
 * analysis found nothing" is a conclusion. Rendering the first as the second
 * would hide the one action that helps.
 */

export interface InvestigationViewProps {
  incidentID: number
  /** The incident's own start, which the time machine measures from. */
  startedAt: string
  /** Where the incident's window ends: its resolution, or now. */
  endedAt?: string
  service?: string
  environment?: string
}

export function InvestigationView({ incidentID, startedAt, endedAt, service, environment }: InvestigationViewProps) {
  const t = useT()
  const { can } = useAuth()
  const [offset, setOffset] = useState(0)
  const [queued, setQueued] = useState<string | null>(null)
  const [failure, setFailure] = useState<string | null>(null)

  const investigation = useResource<Investigation>(
    (signal) => getInvestigation(incidentID, signal),
    [incidentID],
  )

  const data = investigation.data
  const sections = useMemo(() => sectionsFor(data ?? null), [data])
  const focus = useMemo(() => focusServices(data ?? null), [data])
  const cursor = cursorAt(startedAt, offset)

  async function investigate() {
    setFailure(null)
    try {
      const response = await requestInvestigation(incidentID)
      setQueued(response.queued_at)
      // The 202 carries the *previous* analysis, so this reloads rather than
      // rendering what came back: showing a stale investigation as the answer
      // to a fresh request is the one lie this page could tell.
      window.setTimeout(() => investigation.reload(), 1500)
    } catch (error) {
      setFailure(
        error instanceof ApiError ? error.message : t('inv.requestFailed'),
      )
    }
  }

  const missing = investigation.error instanceof ApiError && investigation.error.status === 404

  if (investigation.loading) return <Spinner label={t('inv.loading')} />

  if (missing || !data) {
    return (
      <>
      {service && endedAt && (
        <ImpactLine service={service} from={startedAt} to={endedAt} env={environment || undefined} />
      )}
      <Panel title={t('inv.title')}>
        <EmptyState
          title={t('inv.empty.title')}
          hint={t('inv.empty.hint')}
        />
        {can('incidents:write') && (
          <div className="investigation-actions">
            <button type="button" className="button button-primary" onClick={() => void investigate()}>
              {t('inv.investigateNow')}
            </button>
            {queued && <span className="investigation-queued">queued at {formatClock(queued)}</span>}
            {failure && (
              <span className="investigation-failed" role="alert">
                {failure}
              </span>
            )}
          </div>
        )}
      </Panel>
      </>
    )
  }

  if (investigation.error) {
    return <ErrorState error={investigation.error} onRetry={investigation.reload} />
  }

  return (
    <div className="investigation">
      <AnswerCard
        investigation={data}
        service={service}
        from={startedAt}
        to={endedAt ?? new Date(Math.ceil(Date.now() / 60000) * 60000).toISOString()}
        environment={environment}
      />
      <Panel
        title={t('inv.title')}
        subtitle={data.explanation?.summary || t('inv.defaultSummary')}
        actions={
          <div className="investigation-head">
            <Pill title={t('inv.engine.hint')}>{data.engine}</Pill>
            <Pill title={formatClock(data.computed_at)}>
              {t('inv.computed', { when: formatRelative(data.computed_at) })}
            </Pill>
            <span className={`severity-badge sev-${data.severity.level}`}>
              {data.severity.level}
            </span>
            {can('incidents:write') && (
              <button type="button" className="button" onClick={() => void investigate()}>
                {t('inv.reanalyse')}
              </button>
            )}
          </div>
        }
      >
        {/* The section list is a table of contents and a promise: the page is
            the same shape at every incident, so it can be read the second time
            without being re-learned. */}
        <nav className="investigation-toc" aria-label={t('inv.toc')}>
          {sections.map((section) => (
            <a key={section.id} href={`#section-${section.id}`} className="investigation-toc-item">
              {t(section.labelKey)}
            </a>
          ))}
        </nav>
        {queued && (
          <p className="investigation-queued">
            {t('inv.queued', { time: formatClock(queued) })}
          </p>
        )}
        {failure && (
          <p className="investigation-failed" role="alert">
            {failure}
          </p>
        )}
        {(data.notes ?? []).length > 0 && (
          <ul className="investigation-notes">
            {(data.notes ?? []).map((note) => (
              <li key={note}>{note}</li>
            ))}
          </ul>
        )}
      </Panel>

      {sections.map((section) => (
        <section key={section.id} id={`section-${section.id}`} className="investigation-section">
          {section.id === 'root-cause' && <RootCauseSection investigation={data} />}
          {section.id === 'why' && <WhySection investigation={data} />}
          {section.id === 'first-bad-event' && <FirstBadSection investigation={data} />}
          {section.id === 'evidence' && <EvidenceSection evidence={data.root_cause?.evidence ?? []} />}
          {section.id === 'statements' && <StatementsSection statements={data.statements ?? []} />}
          {section.id === 'causal-chain' && <ChainSection investigation={data} />}
          {section.id === 'blast-radius' && (
            <BlastSection investigation={data} focus={focus} environment={environment} />
          )}
          {section.id === 'timeline' && (
            <TimelineSection
              investigation={data}
              startedAt={startedAt}
              offset={offset}
              onOffset={setOffset}
              cursor={cursor}
            />
          )}
          {section.id === 'deployments' && <DeploymentSection investigation={data} />}
          {section.id === 'code' && <CodePanel incidentID={incidentID} />}
          {section.id === 'traces' && <TraceSection investigation={data} />}
          {section.id === 'actions' && <ActionSection incidentID={incidentID} playbooks={data.playbooks ?? []} />}
          {section.id === 'autopsy' && <AutopsySection incidentID={incidentID} />}
        </section>
      ))}
    </div>
  )
}

/* --- root cause ------------------------------------------------------------ */

function RootCauseSection({ investigation }: { investigation: Investigation }) {
  const t = useT()
  const root = investigation.root_cause
  const others = (investigation.candidates ?? []).filter(
    (candidate) => candidate.component !== root?.component,
  )

  return (
    <Panel
      title={t('inv.section.rootCause')}
      subtitle={t('inv.rootCause.subtitle')}
    >
      {root ? <CandidateCard candidate={root} primary /> : (
        <EmptyState
          title={t('inv.rootCause.empty.title')}
          hint={t('inv.rootCause.empty.hint')}
        />
      )}

      {others.length > 0 && (
        <div className="candidate-others">
          <h4>{t('inv.alsoConsidered')}</h4>
          {others.map((candidate) => (
            <CandidateCard key={candidate.component} candidate={candidate} />
          ))}
        </div>
      )}
    </Panel>
  )
}

function CandidateCard({
  candidate,
  primary = false,
}: {
  candidate: RootCauseCandidate
  primary?: boolean
}) {
  const t = useT()
  return (
    <article className={primary ? 'candidate candidate-primary' : 'candidate'}>
      <header className="candidate-head">
        <span className="candidate-name">{candidate.component}</span>
        <span className="candidate-kind">{candidate.kind}</span>
        {/* The label is the API's word for the score. A percent sign here
            would turn an evidence score into a probability nobody computed. */}
        <span className="candidate-score num" title={candidate.score_label}>
          {candidate.score.toFixed(1)}
        </span>
        <span className="candidate-label">{candidate.score_label}</span>
        <Explain term="rootCauseScore" />
      </header>
      <p className="candidate-summary">{candidate.summary}</p>
      {candidate.change && (
        <p className="candidate-change">
          {t('inv.nearestChange', {
            title: candidate.change.title || candidate.change.kind,
            service: candidate.change.service,
            when: formatRelative(candidate.change.occurred_at),
          })}
        </p>
      )}
      <ScoreTerms terms={candidate.terms} />
    </article>
  )
}

/** The score, term by term.
 *
 *  A term that could not be judged is shown as unjudged rather than as zero.
 *  An instance with no change log must not read as an instance whose deploys
 *  were checked and found innocent. */
function ScoreTerms({ terms }: { terms: ScoreTerm[] }) {
  const t = useT()
  if (terms.length === 0) return null

  return (
    <table className="score-terms">
      <caption className="sr-only">{t('inv.scoreTerms.caption')}</caption>
      <tbody>
        {terms.map((term) => (
          <tr key={term.name} className={term.evaluable ? undefined : 'score-term-unjudged'}>
            <th scope="row">{term.name.replace(/_/g, ' ')}</th>
            <td className="num">
              {term.evaluable
                ? `${term.earned.toFixed(1)} / ${term.weight.toFixed(0)}`
                : t('inv.notJudged')}
            </td>
            <td className="score-term-why">{term.why}</td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

/* --- why, first bad event, evidence ---------------------------------------- */

function WhySection({ investigation }: { investigation: Investigation }) {
  const t = useT()
  const explanation = investigation.explanation

  return (
    <Panel title={t('inv.section.why')} subtitle={t('inv.why.subtitle')}>
      <p className="why-summary">{explanation.summary}</p>
      <ol className="why-reasons">
        {(explanation.reasons ?? []).map((reason, index) => (
          <li key={`${index}-${reason}`}>{reason}</li>
        ))}
      </ol>
    </Panel>
  )
}

function FirstBadSection({ investigation }: { investigation: Investigation }) {
  const t = useT()
  const first = investigation.first_bad_event
  if (!first) return null

  return (
    <Panel
      title={t('inv.section.firstBad')}
      subtitle={t('inv.firstBad.subtitle')}
    >
      <EventLine event={first.event} />
      <p className="first-bad-reason">{first.reason}</p>
      {(first.rejected ?? []).length > 0 && (
        <details className="first-bad-rejected">
          {/* "Why is the gateway not the cause" is asked at every review, so
              the rejections are carried rather than silently dropped. */}
          <summary>{t('inv.firstBad.rejected')}</summary>
          <ul>
            {(first.rejected ?? []).map((reason) => (
              <li key={reason}>{reason}</li>
            ))}
          </ul>
        </details>
      )}
    </Panel>
  )
}

function EvidenceSection({ evidence }: { evidence: Evidence[] }) {
  const t = useT()
  return (
    <Panel title={t('inv.section.evidence')} subtitle={t('inv.evidence.subtitle')}>
      <ul className="evidence-list">
        {evidence.map((item, index) => (
          <li key={`${item.kind}-${item.source}-${index}`} className="evidence-item">
            <span className={`evidence-kind evidence-${item.relation}`}>
              {item.kind.replace(/_/g, ' ')}
            </span>
            <span className="evidence-source">{item.source}</span>
            <span className="evidence-summary">{item.summary}</span>
            {item.metric && (
              <span className="evidence-measure num">
                {item.metric}: {formatMeasure(item.expected_value, item.unit)} →{' '}
                {formatMeasure(item.actual_value, item.unit)}
              </span>
            )}
            {isSetTime(item.timestamp) && item.timestamp && (
              <span className="evidence-time" title={formatClock(item.timestamp)}>
                {formatRelative(item.timestamp)}
              </span>
            )}
          </li>
        ))}
      </ul>
    </Panel>
  )
}

/* --- database statements ---------------------------------------------------- */

/*
 * The statements that moved, each beside what it cost before. "The database
 * is slow" is where to look; the statement is what to look at, and the
 * before-and-after is why the engine thinks so. The shape carries a ? for
 * every literal, which is also what the backends page lists, so a row here
 * can be found there.
 */
function StatementsSection({ statements }: { statements: StatementFinding[] }) {
  const t = useT()
  const title = t('inv.section.statements')
  return (
    <div role="region" aria-label={title}>
      <Panel title={title} subtitle={t('inv.statements.subtitle')} flush>
        <div className="table-scroll">
          <table className="statement-table">
            <thead>
              <tr>
                <th scope="col">{t('inv.statements.col.statement')}</th>
                <th scope="col">{t('inv.statements.col.from')}</th>
                <th scope="col">{t('inv.statements.col.verdict')}</th>
                <th scope="col" className="num">{t('inv.statements.col.p95')}</th>
                <th scope="col" className="num">{t('inv.statements.col.perRequest')}</th>
                <th scope="col" className="num">{t('inv.statements.col.errors')}</th>
                <th scope="col">{t('inv.statements.col.trace')}</th>
              </tr>
            </thead>
            <tbody>
              {statements.map((s) => (
                <tr key={`${s.service}|${s.dependency}|${s.statement}`}>
                  <td>
                    <code className="statement-text" title={s.statement}>
                      {s.statement}
                    </code>
                  </td>
                  <td>
                    {s.service} → {s.dependency}
                  </td>
                  <td>
                    {s.verdicts.map((v) => (
                      <span key={v} className={`statement-verdict statement-verdict-${v}`}>
                        {t(`inv.statements.verdict.${v}`)}
                      </span>
                    ))}
                  </td>
                  <td className="num">
                    {s.baseline_p95_ns > 0 ? `${formatDurationNs(s.baseline_p95_ns)} → ` : ''}
                    {formatDurationNs(s.p95_ns)}
                    {s.latency_ratio ? ` (${formatRatio(s.latency_ratio)}×)` : ''}
                  </td>
                  <td className="num">
                    {s.baseline_traces > 0 ? `${perRequest(s.baseline_calls, s.baseline_traces)} → ` : ''}
                    {perRequest(s.calls, s.traces)}
                  </td>
                  <td className="num">{`${(s.error_rate * 100).toFixed(1)}%`}</td>
                  <td>{s.sample_trace ? <Link to={`/traces/${s.sample_trace}`}>{shortId(s.sample_trace, 12)}</Link> : '—'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </Panel>
    </div>
  )
}

function perRequest(calls: number, traces: number): string {
  return traces > 0 ? (calls / traces).toFixed(1) : '—'
}

function formatRatio(ratio: number): string {
  return ratio >= 10 ? ratio.toFixed(0) : ratio.toFixed(1)
}

/** Renders a measurement in the unit the engine named. An unknown unit is
 *  printed beside the number rather than converted by a guess. */
function formatMeasure(value: number | undefined, unit: string | undefined): string {
  if (value === undefined || !Number.isFinite(value)) return '—'
  if (unit === 'ns' || unit === 'nanoseconds') return formatDurationNs(value)
  if (unit === 'ratio' || unit === '%') return `${(value * 100).toFixed(1)}%`
  return unit ? `${formatCount(value)} ${unit}` : formatCount(value)
}

/* --- causal chain and blast radius ------------------------------------------ */

function ChainSection({ investigation }: { investigation: Investigation }) {
  const t = useT()
  const steps = chainSteps(investigation.causal_graph)
  const edges = investigation.causal_graph?.edges ?? []

  return (
    <Panel
      title={t('inv.section.chain')}
      subtitle={t('inv.chain.subtitle')}
    >
      {steps.length > 0 ? (
        <ol className="chain">
          {steps.map((step) => (
            <li key={step.eventID} className="chain-step">
              {step.edge && (
                <span className={`chain-edge rel-${step.edge.relationship_type}`}>
                  {step.edge.relationship_type.replace(/_/g, ' ')}
                  <span className="chain-delta num">
                    {' '}
                    {t('inv.chain.after', { seconds: step.edge.time_delta_seconds.toFixed(0) })}
                  </span>
                </span>
              )}
              <span className="chain-label">{step.label}</span>
              {step.edge?.explanation && <span className="chain-why">{step.edge.explanation}</span>}
            </li>
          ))}
        </ol>
      ) : (
        <p className="investigation-note">{t('inv.chain.noPath')}</p>
      )}

      <details className="chain-edges">
        <summary>{t('inv.chain.everyEdge', { count: edges.length })}</summary>
        <ul>
          {edges.map((edge, index) => (
            <li key={`${edge.source_event}-${edge.target_event}-${index}`}>
              <span className={`rel-${edge.relationship_type}`}>
                {edge.relationship_type.replace(/_/g, ' ')}
              </span>{' '}
              {edge.source_component || edge.source_event} → {edge.target_component || edge.target_event}
              <span className="chain-why">{edge.explanation}</span>
            </li>
          ))}
        </ul>
      </details>
    </Panel>
  )
}

function BlastSection({
  investigation,
  focus,
  environment,
}: {
  investigation: Investigation
  focus: string[]
  environment?: string
}) {
  const t = useT()
  const [showMap, setShowMap] = useState(false)
  const blast = investigation.blast_radius
  const severity = investigation.severity

  return (
    <Panel
      title={t('inv.section.blast')}
      subtitle={blast.summary}
      actions={
        <button type="button" className="button" onClick={() => setShowMap((open) => !open)}>
          {showMap ? t('inv.blast.focusOff') : t('inv.blast.focusOn')}
        </button>
      }
    >
      <div className="blast-counts">
        <BlastCount label={t('inv.blast.services')} value={blast.service_count} />
        <BlastCount label={t('inv.blast.endpoints')} value={blast.endpoint_count} />
        <BlastCount label={t('inv.blast.traces')} value={blast.trace_count} />
        <BlastCount label={t('inv.blast.errors')} value={blast.error_count} />
        <BlastCount label={t('inv.blast.timeouts')} value={blast.timeout_count} />
        {blast.affected_users ? (
          <BlastCount label={t('inv.blast.users')} value={blast.affected_users} />
        ) : null}
      </div>

      {blast.latency_impact_ns ? (
        <p className="investigation-note">
          {t('inv.blast.latency', { amount: formatDurationNs(blast.latency_impact_ns) })}
        </p>
      ) : null}

      <div className="blast-lists">
        <NameList title={t('inv.blast.services')} names={blast.services ?? []} link />
        <NameList title={t('inv.blast.endpoints')} names={blast.endpoints ?? []} />
        <NameList title={t('inv.blast.dependencies')} names={blast.dependencies ?? []} />
      </div>

      <div className="severity-breakdown">
        <h4>
          {t('inv.severity')}{' '}
          <span className={`severity-badge sev-${severity.level}`}>{severity.level}</span>{' '}
          <span className="num">{severity.score.toFixed(0)}</span>
        </h4>
        <p className="investigation-note">{severity.summary}</p>
        <ul className="severity-factors">
          {severity.factors.map((factor) => (
            <li key={factor.factor}>
              <span>{factor.factor.replace(/_/g, ' ')}</span>
              <span className="num">
                {factor.earned.toFixed(1)} / {factor.weight.toFixed(0)}
              </span>
              {factor.why && <span className="severity-why">{factor.why}</span>}
            </li>
          ))}
        </ul>
      </div>

      {showMap && (
        <FocusMap
          range={investigation.range}
          env={environment ?? investigation.environment}
          focus={focus}
          cause={investigation.root_cause?.service || investigation.root_cause?.component}
        />
      )}
    </Panel>
  )
}

function BlastCount({ label, value }: { label: string; value: number }) {
  return (
    <div className="blast-count">
      <span className="blast-count-value num">{formatCount(value)}</span>
      <span className="blast-count-label">{label}</span>
    </div>
  )
}

function NameList({ title, names, link = false }: { title: string; names: string[]; link?: boolean }) {
  if (names.length === 0) return null
  return (
    <div className="name-list">
      <h4>{title}</h4>
      <ul>
        {names.map((name) => (
          <li key={name}>
            {link ? <Link to={`/services/${encodeURIComponent(name)}`}>{name}</Link> : name}
          </li>
        ))}
      </ul>
    </div>
  )
}

/* --- timeline, deployments, traces ------------------------------------------ */

function TimelineSection({
  investigation,
  startedAt,
  offset,
  onOffset,
  cursor,
}: {
  investigation: Investigation
  startedAt: string
  offset: number
  onOffset: (minutes: number) => void
  cursor: string
}) {
  const t = useT()
  const { before, after } = useMemo(
    () => splitAtCursor(investigation.timeline, cursor),
    [investigation.timeline, cursor],
  )

  return (
    <Panel
      title={t('inv.section.timeline')}
      subtitle={t('inv.timeline.subtitle')}
      actions={<TimeMachine start={startedAt} offset={offset} onOffset={onOffset} />}
    >
      <ol className="signal-timeline">
        {before.map((event) => (
          <li key={event.id} className="signal-row">
            <EventLine event={event} />
          </li>
        ))}
        {after.length > 0 && (
          <li className="signal-cursor" aria-label={t('inv.timeline.cursor')}>
            <span>{t('inv.timeline.notYet', { time: formatClock(cursor) })}</span>
          </li>
        )}
        {after.map((event) => (
          <li key={event.id} className="signal-row signal-row-future">
            <EventLine event={event} />
          </li>
        ))}
      </ol>
    </Panel>
  )
}

function EventLine({ event }: { event: SignalEvent }) {
  const t = useT()
  return (
    <span className={`signal${event.first_bad ? ' signal-first-bad' : ''}${event.chronic ? ' signal-chronic' : ''}`}>
      <span className="signal-time" title={formatClock(event.timestamp)}>
        {formatClock(event.timestamp)}
      </span>
      <span className={`signal-type type-${event.type}`}>{event.type.replace(/_/g, ' ')}</span>
      {event.service && <span className="signal-service">{event.service}</span>}
      <span className="signal-message">
        {event.message || event.endpoint || event.dependency || event.detector || ''}
      </span>
      {event.severity && <span className={`sev-dot sev-${event.severity}`} title={event.severity} />}
      {event.trace_id && (
        <Link className="signal-trace" to={`/traces/${event.trace_id}`}>
          {shortId(event.trace_id)}
        </Link>
      )}
      {event.first_bad && <span className="signal-badge">{t('inv.firstBadBadge')}</span>}
      {event.chronic && (
        <span className="signal-badge signal-badge-chronic" title={t('inv.chronicHint')}>
          {t('inv.chronicBadge')}
        </span>
      )}
    </span>
  )
}

function DeploymentSection({ investigation }: { investigation: Investigation }) {
  const t = useT()
  const deployments = investigation.deployments ?? []
  const root = investigation.root_cause

  return (
    <Panel
      title={t('inv.section.deployments')}
      subtitle={t('inv.deployments.subtitle')}
    >
      <ul className="deploy-list">
        {deployments.map((change) => {
          // Nearness is stated as a fact about time and never as a cause: the
          // engine's deployment term already decided whether it earned any of
          // the score, and repeating that judgement here could disagree with it.
          const related = root?.change?.id === change.id
          return (
            <li key={change.id} className={related ? 'deploy deploy-related' : 'deploy'}>
              <span className="deploy-kind">{change.kind}</span>
              <span className="deploy-service">{change.service}</span>
              <span className="deploy-title">{change.title || change.version || ''}</span>
              <span className="deploy-time" title={formatClock(change.occurred_at)}>
                {formatRelative(change.occurred_at)}
              </span>
              {related && <span className="deploy-badge">{t('inv.deployments.nearest')}</span>}
            </li>
          )
        })}
      </ul>
    </Panel>
  )
}

function TraceSection({ investigation }: { investigation: Investigation }) {
  const t = useT()
  const traces = investigation.trace_samples ?? []

  return (
    <Panel
      title={t('inv.section.traces')}
      subtitle={t('inv.traces.subtitle')}
    >
      <ul className="trace-samples">
        {traces.map((id) => (
          <li key={id}>
            <Link to={`/traces/${id}`}>{shortId(id, 12)}</Link>
          </li>
        ))}
      </ul>
    </Panel>
  )
}

/* --- recommended actions and the autopsy ------------------------------------- */

/*
 * A step can be sent, not run. When the instance has a runbook endpoint and
 * the reader may act on incidents, each remediation step and each safe command
 * gets a button that hands it — after a confirmation that names it — to the
 * operator's own automation. The server looks the step up itself; what this
 * page sends is only which one.
 */
function ActionSection({ incidentID, playbooks }: { incidentID: number; playbooks: Playbook[] }) {
  const t = useT()
  const { can } = useAuth()
  const confirm = useConfirm()
  const toast = useToast()
  const [sending, setSending] = useState<string | null>(null)

  const capability = useResource((signal) => getIncidentPlaybook(incidentID, signal), [incidentID])
  const enabled = Boolean(capability.data?.actions_enabled) && can('incidents:write')

  async function send(key: string, what: string, request: IncidentActionRequest) {
    const yes = await confirm({
      title: t('inv.action.confirm.title'),
      body: t('inv.action.confirm.body', { what }),
      confirmLabel: t('inv.action.send'),
    })
    if (!yes) return
    setSending(key)
    try {
      const response = await sendIncidentAction(incidentID, request)
      if (response.accepted) {
        toast.ok(t('inv.action.accepted', { what }))
      } else {
        toast.error(t('inv.action.refused', { status: String(response.result.status) }))
      }
    } catch (error) {
      toast.error(error instanceof ApiError ? error.message : t('inv.action.failed'))
    } finally {
      setSending(null)
    }
  }

  const sendButton = (key: string, what: string, request: IncidentActionRequest) =>
    enabled ? (
      <button
        type="button"
        className="button playbook-send"
        disabled={sending !== null}
        aria-label={t('inv.action.sendNamed', { what })}
        onClick={() => void send(key, what, request)}
      >
        {sending === key ? t('inv.action.sending') : t('inv.action.send')}
      </button>
    ) : null

  return (
    <Panel
      title={t('inv.section.actions')}
      subtitle={t('inv.actions.subtitle')}
    >
      {playbooks.map((book) => (
        <article key={book.id} className="playbook">
          <header className="playbook-head">
            <h4>{book.title}</h4>
            <span className="playbook-confidence num" title={t('inv.playbook.confidence.hint')}>
              {t('inv.playbook.matched', { percent: (book.confidence * 100).toFixed(0) })}
            </span>
          </header>
          <p className="playbook-condition">{book.condition}</p>
          {book.matched.length > 0 && (
            <ul className="playbook-matched">
              {book.matched.map((reason) => (
                <li key={reason}>{reason}</li>
              ))}
            </ul>
          )}

          <StepList title={t('inv.playbook.diagnose')} steps={book.diagnostics} />
          <StepList
            title={t('inv.playbook.remediate')}
            steps={book.remediation}
            action={(step) =>
              sendButton(`${book.id}-step-${step.order}`, step.action, { playbook_id: book.id, step: step.order })
            }
          />

          {(book.commands ?? []).length > 0 && (
            <div className="playbook-commands">
              <h5>{t('inv.playbook.commands')}</h5>
              {(book.commands ?? []).map((command) => (
                <div
                  key={`${command.platform}-${command.command}`}
                  className={
                    command.safety === 'safe' ? 'command' : 'command command-destructive'
                  }
                >
                  <div className="command-head">
                    <span className="command-label">{command.label}</span>
                    <span className="command-platform">{command.platform}</span>
                    {/* A destructive command is written down and graded so the
                        list is reviewable. Nothing on this page runs anything: a
                        safe command can be handed to the runbook endpoint, a
                        destructive one never. */}
                    <span className={`command-safety safety-${command.safety}`}>
                      {command.safety}
                    </span>
                  </div>
                  <pre className="command-line">{command.command}</pre>
                  {command.safety === 'safe' &&
                    sendButton(`${book.id}-cmd-${command.label}`, command.label, {
                      playbook_id: book.id,
                      command: command.label,
                    })}
                  {command.explanation && <p className="command-why">{command.explanation}</p>}
                </div>
              ))}
            </div>
          )}
        </article>
      ))}
    </Panel>
  )
}

function StepList({
  title,
  steps,
  action,
}: {
  title: string
  steps: Playbook['diagnostics']
  action?: (step: Playbook['diagnostics'][number]) => ReactNode
}) {
  if (steps.length === 0) return null
  return (
    <div className="playbook-steps">
      <h5>{title}</h5>
      <ol>
        {[...steps]
          .sort((a, b) => a.order - b.order)
          .map((step) => (
            <li key={`${step.order}-${step.action}`}>
              {step.action}
              {step.why && <span className="playbook-why">{step.why}</span>}
              {action?.(step)}
            </li>
          ))}
      </ol>
    </div>
  )
}

function AutopsySection({ incidentID }: { incidentID: number }) {
  const t = useT()
  const [open, setOpen] = useState(false)

  // Generated on demand: it is a document read after the outage, and fetching
  // it during one would be a request nobody made.
  const autopsy = useResource<Autopsy | null>(
    (signal) => (open ? getAutopsy(incidentID, signal) : Promise.resolve(null)),
    [incidentID, open],
  )

  return (
    <Panel
      title={t('inv.section.autopsy')}
      subtitle={t('inv.autopsy.subtitle')}
      actions={
        <button type="button" className="button" onClick={() => setOpen((shown) => !shown)}>
          {open ? t('inv.autopsy.hide') : t('inv.autopsy.generate')}
        </button>
      }
    >
      {!open ? (
        <p className="investigation-note">{t('inv.autopsy.note')}</p>
      ) : autopsy.loading ? (
        <Spinner label={t('inv.autopsy.loading')} />
      ) : autopsy.error ? (
        <ErrorState error={autopsy.error} onRetry={autopsy.reload} />
      ) : autopsy.data ? (
        <div className="autopsy">
          <dl className="autopsy-facts">
            <dt>{t('inv.autopsy.whatHappened')}</dt>
            <dd>{autopsy.data.what_happened}</dd>
            <dt>{t('inv.section.rootCause')}</dt>
            <dd>{autopsy.data.root_cause}</dd>
            <dt>{t('inv.section.firstBad')}</dt>
            <dd>{autopsy.data.first_bad_event}</dd>
            {autopsy.data.detection_seconds ? (
              <>
                <dt>{t('inv.autopsy.detect')}</dt>
                <dd className="num">{Math.round(autopsy.data.detection_seconds)}s</dd>
              </>
            ) : null}
            {autopsy.data.recovery_seconds ? (
              <>
                <dt>{t('inv.autopsy.recover')}</dt>
                <dd className="num">{Math.round(autopsy.data.recovery_seconds)}s</dd>
              </>
            ) : null}
          </dl>

          <NameList
            title={t('inv.autopsy.prevention')}
            names={autopsy.data.recommended_prevention ?? []}
          />
          <NameList title={t('inv.autopsy.noAlert')} names={autopsy.data.missing_alerts ?? []} />
          <NameList title={t('inv.autopsy.noSlo')} names={autopsy.data.missing_slos ?? []} />
          <NameList
            title={t('inv.autopsy.noResilience')}
            names={autopsy.data.missing_resilience ?? []}
          />

          {/* The markdown is the artefact that leaves the console — it is what
              gets pasted into the review — so it is offered raw rather than
              rendered into something that cannot be copied back out. */}
          <details className="autopsy-markdown">
            <summary>{t('inv.autopsy.markdown')}</summary>
            <pre>{autopsy.data.markdown}</pre>
          </details>
        </div>
      ) : null}
    </Panel>
  )
}
