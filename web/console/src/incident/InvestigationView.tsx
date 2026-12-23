import { useMemo, useState } from 'react'
import { Link } from 'react-router'

import {
  ApiError,
  getAutopsy,
  getInvestigation,
  getMetricNames,
  requestInvestigation,
} from '../lib/api'
import type {
  Autopsy,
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
import { severityLabel } from '../lib/severity'
import { usePlaybookText, useSay, useTerm, type Phrase } from '../i18n/phrase'
import { EmptyState, ErrorState, Panel, Pill, Spinner } from '../ui/primitives'
import { Explain } from '../ui/Explain'
import { formatClock, formatCount, formatDurationNs, formatRelative, isSetTime, shortId, formatDecimal, formatSpan } from '../lib/format'
import { chainSteps, cursorAt, focusServices, sectionsFor, splitAtCursor } from './investigation'
import { FocusMap } from './FocusMap'
import { AnswerCard } from './AnswerCard'
import { ImpactLine } from '../analysis/BusinessImpact'
import { TimeMachine } from './TimeMachine'
import './incident.css'
import { CodeBlock, Highlighted } from '../ui/CodeBlock'
import { CopyButton } from '../ui/CopyButton'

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
  /** What opened the incident, from its timeline. */
  trigger?: string
}

export function InvestigationView({ incidentID, startedAt, endedAt, service, environment, trigger }: InvestigationViewProps) {
  const t = useT()
  const say = useSay()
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
            {queued && <span className="investigation-queued">{t('inv.queued', { time: formatClock(queued) })}</span>}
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
        trigger={trigger}
      />
      <Panel
        title={t('inv.title')}
        subtitle={
          // Written around the leading candidate, which is no cause when the
          // evidence is too thin: the card above says so instead.
          (data.certainty?.level !== 'insufficient' && say(data.explanation?.summary_phrase, data.explanation?.summary)) ||
          t('inv.defaultSummary')
        }
        actions={
          <div className="investigation-head">
            {/* The engine's build ("phase19.2") is for whoever debugs it, so it
                is in the tooltip, not on the page beside the verdict. */}
            <Pill title={`${formatClock(data.computed_at)} · ${t('inv.engine.hint')}: ${data.engine}`}>
              {t('inv.computed', { when: formatRelative(data.computed_at) })}
            </Pill>
            <span className={`severity-badge sev-${data.severity.level}`}>
              {t(`say.severity.${data.severity.level}`)}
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
            {(data.notes ?? []).map((note, index) => (
              <li key={note}>{say(data.note_phrases?.[index], note)}</li>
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
          {section.id === 'traces' && <TraceSection investigation={data} />}
          {section.id === 'actions' && (
            <ActionSection playbooks={data.playbooks ?? []} service={data.root_cause?.service ?? data.root_cause?.component} />
          )}
          {section.id === 'autopsy' && <AutopsySection incidentID={incidentID} />}
        </section>
      ))}
    </div>
  )
}

/* --- root cause ------------------------------------------------------------ */

function RootCauseSection({ investigation }: { investigation: Investigation }) {
  const t = useT()
  const say = useSay()
  const root = investigation.root_cause
  const others = (investigation.candidates ?? []).filter(
    (candidate) => candidate.component !== root?.component,
  )

  return (
    <Panel
      title={t('inv.section.rootCause')}
      subtitle={t('inv.rootCause.subtitle')}
    >
      {investigation.certainty && investigation.certainty.level !== 'conclusive' && (
        <p className={`certainty certainty-${investigation.certainty.level}`} role="note">
          <strong>{t(`inv.certainty.${investigation.certainty.level}`)}</strong> {say(investigation.certainty.reason_phrase, investigation.certainty.reason)}
        </p>
      )}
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
  const say = useSay()
  const term = useTerm()
  return (
    <article className={primary ? 'candidate candidate-primary' : 'candidate'}>
      <header className="candidate-head">
        <span className="candidate-name">{candidate.component}</span>
        <span className="candidate-kind">{term('say.kind', candidate.kind)}</span>
        {/* The label is the API's word for the score. A percent sign here
            would turn an evidence score into a probability nobody computed. */}
        <span className="candidate-score num" title={t('glossary.rootCauseScore.term')}>
          {formatDecimal(candidate.score, 1)}
        </span>
        <span className="candidate-label">{t('glossary.rootCauseScore.term')}</span>
        <Explain term="rootCauseScore" />
      </header>
      <p className="candidate-summary">{say(candidate.summary_phrase, candidate.summary)}</p>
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

const TERM_SIDES = ['for', 'against', 'unjudged'] as const

/** Which side of the argument a term is on. The competing term is a penalty:
 *  points on it are points taken away. */
function sideOf(term: ScoreTerm): (typeof TERM_SIDES)[number] {
  if (!term.evaluable) return 'unjudged'
  const penalty = term.name === 'competing_evidence'
  return term.earned > 0 === penalty ? 'against' : 'for'
}

/** The score, term by term: what supports this cause, what does not, and what
 *  nobody measured. A ranking that shows only its support cannot be doubted.
 *
 *  A term that could not be judged is shown as unjudged rather than as zero.
 *  An instance with no change log must not read as an instance whose deploys
 *  were checked and found innocent. */
function ScoreTerms({ terms }: { terms: ScoreTerm[] }) {
  const t = useT()
  const say = useSay()
  const termName = useTerm()
  if (terms.length === 0) return null

  return (
    <table className="score-terms">
      <caption className="sr-only">{t('inv.scoreTerms.caption')}</caption>
      {TERM_SIDES.map((side) => ({ side, own: terms.filter((term) => sideOf(term) === side) }))
        .filter(({ own }) => own.length > 0)
        .map(({ side, own }) => (
          <tbody key={side}>
            <tr>
              <th scope="rowgroup" colSpan={3} className="score-term-side">
                {t(`inv.scoreTerms.${side}`)}
              </th>
            </tr>
            {own.map((term) => (
              <tr key={term.name} className={term.evaluable ? undefined : 'score-term-unjudged'}>
                <th scope="row">{termName('say.termName', term.name)}</th>
                <td className="num">
                  {term.evaluable
                    ? `${formatDecimal(term.earned, 1)} / ${term.weight.toFixed(0)}`
                    : t('inv.notJudged')}
                </td>
                <td className="score-term-why">{say(term.why_phrase, term.why)}</td>
              </tr>
            ))}
          </tbody>
        ))}
    </table>
  )
}

/* --- why, first bad event, evidence ---------------------------------------- */

function WhySection({ investigation }: { investigation: Investigation }) {
  const t = useT()
  const say = useSay()
  const explanation = investigation.explanation

  return (
    <Panel title={t('inv.section.why')} subtitle={t('inv.why.subtitle')}>
      <p className="why-summary">{say(explanation.summary_phrase, explanation.summary)}</p>
      <ol className="why-reasons">
        {(explanation.reasons ?? []).map((reason, index) => (
          <li key={`${index}-${reason}`}>{say(explanation.reason_phrases?.[index], reason)}</li>
        ))}
      </ol>
    </Panel>
  )
}

function FirstBadSection({ investigation }: { investigation: Investigation }) {
  const t = useT()
  const say = useSay()
  const first = investigation.first_bad_event
  if (!first) return null

  return (
    <Panel
      title={t('inv.section.firstBad')}
      subtitle={t('inv.firstBad.subtitle')}
    >
      <EventLine event={first.event} />
      <p className="first-bad-reason">{say(first.reason_phrase, first.reason)}</p>
      {(first.rejected ?? []).length > 0 && (
        <details className="first-bad-rejected">
          {/* "Why is the gateway not the cause" is asked at every review, so
              the rejections are carried rather than silently dropped. */}
          <summary>{t('inv.firstBad.rejected')}</summary>
          <ul>
            {(first.rejected ?? []).map((reason, index) => (
              <li key={reason}>{say(first.rejected_phrases?.[index], reason)}</li>
            ))}
          </ul>
        </details>
      )}
    </Panel>
  )
}

function EvidenceSection({ evidence }: { evidence: Evidence[] }) {
  const t = useT()
  const say = useSay()
  const term = useTerm()
  return (
    <Panel title={t('inv.section.evidence')} subtitle={t('inv.evidence.subtitle')}>
      <ul className="evidence-list">
        {evidence.map((item, index) => (
          <li key={`${item.kind}-${item.source}-${index}`} className="evidence-item">
            <span className={`evidence-kind evidence-${item.relation}`}>
              {term('say.evidenceKind', item.kind)}
            </span>
            <span className="evidence-source">{item.source}</span>
            <span className="evidence-summary">{say(item.summary_phrase, item.summary)}</span>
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
                    <span className="db-statement-text">
                      <code className="statement-text" title={s.statement}>
                        <Highlighted text={s.statement} lang="sql" />
                      </code>
                      <CopyButton text={s.statement} className="db-statement-copy" />
                    </span>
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
                  <td className="num">{`${formatDecimal(s.error_rate * 100, 1)}%`}</td>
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
  return traces > 0 ? formatDecimal(calls / traces, 1) : '—'
}

function formatRatio(ratio: number): string {
  return ratio >= 10 ? ratio.toFixed(0) : formatDecimal(ratio, 1)
}

/** Renders a measurement in the unit the engine named. An unknown unit is
 *  printed beside the number rather than converted by a guess. */
function formatMeasure(value: number | undefined, unit: string | undefined): string {
  if (value === undefined || !Number.isFinite(value)) return '—'
  if (unit === 'ns' || unit === 'nanoseconds') return formatDurationNs(value)
  if (unit === 'ratio' || unit === '%') return `${formatDecimal(value * 100, 1)}%`
  return unit ? `${formatCount(value)} ${unit}` : formatCount(value)
}

/* --- causal chain and blast radius ------------------------------------------ */

function ChainSection({ investigation }: { investigation: Investigation }) {
  const t = useT()
  const term = useTerm()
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
                  {term('inv.rel', step.edge.relationship_type)}
                  <span className="chain-delta num">
                    {' '}
                    {t('inv.chain.after', { gap: formatSpan(step.edge.time_delta_seconds) })}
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
                {term('inv.rel', edge.relationship_type)}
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
  const say = useSay()
  const term = useTerm()
  const [showMap, setShowMap] = useState(false)
  const blast = investigation.blast_radius
  const severity = investigation.severity

  return (
    <Panel
      title={t('inv.section.blast')}
      subtitle={say(blast.summary_phrase, blast.summary)}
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
          <span className={`severity-badge sev-${severity.level}`}>{t(`say.severity.${severity.level}`)}</span>{' '}
          <span className="num">{severity.score.toFixed(0)}</span>
        </h4>
        <p className="investigation-note">{say(severity.summary_phrase, severity.summary)}</p>
        <ul className="severity-factors">
          {severity.factors.map((factor) => (
            <li key={factor.factor}>
              <span>{term('say.factorName', factor.factor)}</span>
              <span className="num">
                {formatDecimal(factor.earned, 1)} / {factor.weight.toFixed(0)}
              </span>
              {factor.why && <span className="severity-why">{say(factor.why_phrase, factor.why)}</span>}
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
  const say = useSay()
  const term = useTerm()
  return (
    <span className={`signal${event.first_bad ? ' signal-first-bad' : ''}${event.chronic ? ' signal-chronic' : ''}`}>
      <span className="signal-time" title={formatClock(event.timestamp)}>
        {formatClock(event.timestamp)}
      </span>
      <span className={`signal-type type-${event.type}`}>{term('inv.signal.type', event.type)}</span>
      {event.service && <span className="signal-service">{event.service}</span>}
      <span className="signal-message">
        {say(event.message_phrase, event.message) || event.endpoint || event.dependency || event.detector || ''}
      </span>
      {event.severity && <span className={`sev-dot sev-${event.severity}`} title={severityLabel(t, event.severity)} />}
      {event.trace_id && (
        <Link className="signal-trace" to={`/traces/${event.trace_id}`}>
          {shortId(event.trace_id)}
        </Link>
      )}
      {event.first_bad && <span className="signal-badge">{t('inv.firstBadBadge')}</span>}
      {event.attributes?.new === 'true' && event.attributes.pattern && (
        // A log shape the service had not written in the day before: the
        // lines themselves are one click away.
        <Link
          className="signal-badge"
          title={t('inv.newLogHint')}
          to={`/logs?${new URLSearchParams({ pattern: event.attributes.pattern, ...(event.service ? { service: event.service } : {}) })}`}
        >
          {t('inv.newLogBadge')}
        </Link>
      )}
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

function ActionSection({ playbooks, service }: { playbooks: Playbook[]; service?: string }) {
  const t = useT()
  const pb = usePlaybookText()
  // Which of the playbooks' metrics this service actually sends. A link to a
  // metric it never sent opens an empty chart, so those are named as not sent.
  const wanted = playbooks.some((book) => (book.related_metrics?.length ?? 0) > 0)
  const sent = useResource(
    (signal) => (wanted && service ? getMetricNames({ service, limit: 1000 }, signal) : Promise.resolve({ names: [] })),
    [wanted, service],
    0,
  )
  const names = new Set(sent.data?.names ?? [])

  return (
    <Panel
      title={t('inv.section.actions')}
      subtitle={t('inv.actions.subtitle')}
    >
      {playbooks.map((book) => (
        <article key={book.id} className="playbook">
          <header className="playbook-head">
            <h4>{pb(book.id, book.title)}</h4>
            <span className="playbook-confidence num" title={t('inv.playbook.confidence.hint')}>
              {t('inv.playbook.matched', { met: book.matched.length, checked: book.checked ?? book.matched.length })}
            </span>
          </header>
          <p className="playbook-condition">{pb(book.id, book.condition)}</p>
          {book.matched.length > 0 && (
            <ul className="playbook-matched">
              {book.matched.map((reason) => (
                <li key={reason}>{pb(book.id, reason)}</li>
              ))}
            </ul>
          )}

          <StepList id={book.id} title={t('inv.playbook.diagnose')} steps={book.diagnostics} />
          <StepList id={book.id} title={t('inv.playbook.remediate')} steps={book.remediation} />
          {book.verify && (
            <div className="playbook-steps">
              <h5>{t('inv.playbook.verify')}</h5>
              <p className="playbook-verify">{pb(book.id, book.verify)}</p>
            </div>
          )}
          {service && (book.related_metrics?.length ?? 0) > 0 && sent.data && (
            <div className="playbook-steps">
              <h5>{t('inv.playbook.metrics')}</h5>
              <ul className="playbook-metrics">
                {book.related_metrics!.map((metric) => (
                  <li key={metric}>
                    {names.has(metric) ? (
                      <code>{metric}</code>
                    ) : (
                      <>
                        <code>{metric}</code> <span className="playbook-why">{t('inv.playbook.metric.notSent', { service })}</span>
                      </>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </article>
      ))}
    </Panel>
  )
}

function StepList({ id, title, steps }: { id: string; title: string; steps: Playbook['diagnostics'] }) {
  const t = useT()
  const pb = usePlaybookText()
  if (steps.length === 0) return null
  return (
    <div className="playbook-steps">
      <h5>{title}</h5>
      <ol>
        {[...steps]
          .sort((a, b) => a.order - b.order)
          .map((step) => (
            <li key={`${step.order}-${step.action}`}>
              {pb(id, step.action)}
              {step.risk && <span className={`playbook-risk risk-${step.risk}`}>{t(`inv.playbook.risk.${step.risk}`)}</span>}
              {step.why && <span className="playbook-why">{pb(id, step.why)}</span>}
              {step.caution && (
                <span className="playbook-why">
                  <strong>{t('inv.playbook.caution')}:</strong> {pb(id, step.caution)}
                </span>
              )}
              {step.undo && (
                <span className="playbook-why">
                  <strong>{t('inv.playbook.undo')}:</strong> {pb(id, step.undo)}
                </span>
              )}
            </li>
          ))}
      </ol>
    </div>
  )
}

/** The autopsy's sentences in the reader's language. What a person wrote has
 *  no phrase and stays as written; a prevention step is the playbook's own. */
interface AutopsyText {
  whatHappened: string
  rootCause: string
  firstBad: string
  prevention: string[]
  missingAlerts: string[]
  missingSlos: string[]
  missingResilience: string[]
}

function useAutopsyText(): (autopsy: Autopsy) => AutopsyText {
  const say = useSay()
  const pb = usePlaybookText()
  const list = (texts: string[] | null, phrases: (Phrase | null)[] | null | undefined) =>
    (texts ?? []).map((text, i) => say(phrases?.[i], text))
  return (a) => ({
    whatHappened: a.what_happened_phrases?.length
      ? a.what_happened_phrases.map((phrase) => say(phrase)).join(' ')
      : a.what_happened,
    rootCause: say(a.root_cause_phrase, a.root_cause),
    firstBad: say(a.first_bad_event_phrase, a.first_bad_event),
    prevention: (a.recommended_prevention ?? []).map((text, i) => {
      const phrase = a.prevention_phrases?.[i]
      if (phrase) return say(phrase, text)
      return a.prevention_playbook ? pb(a.prevention_playbook, text) : text
    }),
    missingAlerts: list(a.missing_alerts, a.missing_alerts_phrases),
    missingSlos: list(a.missing_slos, a.missing_slos_phrases),
    missingResilience: list(a.missing_resilience, a.missing_resilience_phrases),
  })
}

function AutopsySection({ incidentID }: { incidentID: number }) {
  const t = useT()
  const text = useAutopsyText()
  const [open, setOpen] = useState(false)

  // Generated on demand: it is a document read after the outage, and fetching
  // it during one would be a request nobody made.
  const autopsy = useResource<Autopsy | null>(
    (signal) => (open ? getAutopsy(incidentID, signal) : Promise.resolve(null)),
    [incidentID, open],
  )
  const said = autopsy.data ? text(autopsy.data) : null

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
      ) : autopsy.data && said ? (
        <div className="autopsy">
          <dl className="autopsy-facts">
            <dt>{t('inv.autopsy.whatHappened')}</dt>
            <dd>{said.whatHappened}</dd>
            <dt>{t('inv.section.rootCause')}</dt>
            <dd>{said.rootCause}</dd>
            <dt>{t('inv.section.firstBad')}</dt>
            <dd>{said.firstBad}</dd>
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

          <NameList title={t('inv.autopsy.prevention')} names={said.prevention} />
          <NameList title={t('inv.autopsy.noAlert')} names={said.missingAlerts} />
          <NameList title={t('inv.autopsy.noSlo')} names={said.missingSlos} />
          <NameList title={t('inv.autopsy.noResilience')} names={said.missingResilience} />

          {/* The markdown is the artefact that leaves the console — it is what
              gets pasted into the review — so it is offered raw rather than
              rendered into something that cannot be copied back out. */}
          <details className="autopsy-markdown">
            <summary>{t('inv.autopsy.markdown')}</summary>
            <CodeBlock text={autopsy.data.markdown} lang="markdown" />
          </details>
        </div>
      ) : null}
    </Panel>
  )
}
