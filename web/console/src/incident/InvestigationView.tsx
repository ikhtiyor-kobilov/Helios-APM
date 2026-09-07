import { useMemo, useState } from 'react'
import { Link } from 'react-router'

import { ApiError, getAutopsy, getInvestigation, requestInvestigation } from '../lib/api'
import type {
  Autopsy,
  Evidence,
  Investigation,
  Playbook,
  RootCauseCandidate,
  ScoreTerm,
  SignalEvent,
} from '../lib/api'
import { useAuth } from '../auth/AuthProvider'
import { useResource } from '../hooks/useResource'
import { EmptyState, ErrorState, Panel, Pill, Spinner } from '../ui/primitives'
import { Explain } from '../ui/Explain'
import { formatClock, formatCount, formatDurationNs, formatRelative, shortId } from '../lib/format'
import { chainSteps, cursorAt, focusServices, sectionsFor, splitAtCursor } from './investigation'
import { CodePanel } from '../code/CodePanel'
import { FocusMap } from './FocusMap'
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
  environment?: string
}

export function InvestigationView({ incidentID, startedAt, environment }: InvestigationViewProps) {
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
        error instanceof ApiError ? error.message : 'The investigation could not be requested.',
      )
    }
  }

  const missing = investigation.error instanceof ApiError && investigation.error.status === 404

  if (investigation.loading) return <Spinner label="Reading the investigation" />

  if (missing || !data) {
    return (
      <Panel title="Investigation">
        <EmptyState
          title="Nothing has analysed this incident yet"
          hint="The worker picks incidents up on its own interval. Asking now moves it to the front of that queue."
        />
        {can('incidents:write') && (
          <div className="investigation-actions">
            <button type="button" className="button button-primary" onClick={() => void investigate()}>
              Investigate now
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
    )
  }

  if (investigation.error) {
    return <ErrorState error={investigation.error} onRetry={investigation.reload} />
  }

  return (
    <div className="investigation">
      <Panel
        title="Investigation"
        subtitle={data.explanation?.summary || 'Deterministic analysis of the incident window.'}
        actions={
          <div className="investigation-head">
            <Pill title="Which engine computed this, and from where">{data.engine}</Pill>
            <Pill title={formatClock(data.computed_at)}>
              computed {formatRelative(data.computed_at)}
            </Pill>
            <span className={`severity-badge sev-${data.severity.level}`}>
              {data.severity.level}
            </span>
            {can('incidents:write') && (
              <button type="button" className="button" onClick={() => void investigate()}>
                Re-analyse
              </button>
            )}
          </div>
        }
      >
        {/* The section list is a table of contents and a promise: the page is
            the same shape at every incident, so it can be read the second time
            without being re-learned. */}
        <nav className="investigation-toc" aria-label="Investigation sections">
          {sections.map((section) => (
            <a key={section.id} href={`#section-${section.id}`} className="investigation-toc-item">
              {section.label}
            </a>
          ))}
        </nav>
        {queued && <p className="investigation-queued">A fresh analysis was queued at {formatClock(queued)}.</p>}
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
          {section.id === 'actions' && <ActionSection playbooks={data.playbooks ?? []} />}
          {section.id === 'autopsy' && <AutopsySection incidentID={incidentID} />}
        </section>
      ))}
    </div>
  )
}

/* --- root cause ------------------------------------------------------------ */

function RootCauseSection({ investigation }: { investigation: Investigation }) {
  const root = investigation.root_cause
  const others = (investigation.candidates ?? []).filter(
    (candidate) => candidate.component !== root?.component,
  )

  return (
    <Panel
      title="Root cause"
      subtitle="The component the evidence points at, with the arithmetic that put it there."
    >
      {root ? <CandidateCard candidate={root} primary /> : (
        <EmptyState
          title="No candidate cleared the bar"
          hint="Every candidate is below the score the engine will call a cause. The ranking is still below."
        />
      )}

      {others.length > 0 && (
        <div className="candidate-others">
          <h4>Also considered</h4>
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
          Nearest change: {candidate.change.title || candidate.change.kind} on{' '}
          {candidate.change.service} — {formatRelative(candidate.change.occurred_at)}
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
  if (terms.length === 0) return null

  return (
    <table className="score-terms">
      <caption className="sr-only">How the score was earned</caption>
      <tbody>
        {terms.map((term) => (
          <tr key={term.name} className={term.evaluable ? undefined : 'score-term-unjudged'}>
            <th scope="row">{term.name.replace(/_/g, ' ')}</th>
            <td className="num">
              {term.evaluable ? `${term.earned.toFixed(1)} / ${term.weight.toFixed(0)}` : 'not judged'}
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
  const explanation = investigation.explanation

  return (
    <Panel title="Why" subtitle="The reasoning, in the order the engine applied it.">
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
  const first = investigation.first_bad_event
  if (!first) return null

  return (
    <Panel
      title="First bad event"
      subtitle="The earliest event with nothing upstream of it that could have caused it."
    >
      <EventLine event={first.event} />
      <p className="first-bad-reason">{first.reason}</p>
      {(first.rejected ?? []).length > 0 && (
        <details className="first-bad-rejected">
          {/* "Why is the gateway not the cause" is asked at every review, so
              the rejections are carried rather than silently dropped. */}
          <summary>Why the others were rejected</summary>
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
  return (
    <Panel title="Evidence" subtitle="What was observed, and what each observation is evidence of.">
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
            {item.timestamp && (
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
  const steps = chainSteps(investigation.causal_graph)
  const edges = investigation.causal_graph?.edges ?? []

  return (
    <Panel
      title="Causal chain"
      subtitle="How it travelled. Only a caused or propagated edge asserts causation; the rest is context."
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
                    after {step.edge.time_delta_seconds.toFixed(0)}s
                  </span>
                </span>
              )}
              <span className="chain-label">{step.label}</span>
              {step.edge?.explanation && <span className="chain-why">{step.edge.explanation}</span>}
            </li>
          ))}
        </ol>
      ) : (
        <p className="investigation-note">
          The graph has edges but no single path through it: the symptom has more than one
          contributing cause, and they are listed as candidates rather than joined into a line.
        </p>
      )}

      <details className="chain-edges">
        <summary>Every edge ({edges.length})</summary>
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
  const [showMap, setShowMap] = useState(false)
  const blast = investigation.blast_radius
  const severity = investigation.severity

  return (
    <Panel
      title="Blast radius"
      subtitle={blast.summary}
      actions={
        <button type="button" className="button" onClick={() => setShowMap((open) => !open)}>
          {showMap ? 'Hide focus mode' : 'Focus mode'}
        </button>
      }
    >
      <div className="blast-counts">
        <BlastCount label="Services" value={blast.service_count} />
        <BlastCount label="Endpoints" value={blast.endpoint_count} />
        <BlastCount label="Traces" value={blast.trace_count} />
        <BlastCount label="Errors" value={blast.error_count} />
        <BlastCount label="Timeouts" value={blast.timeout_count} />
        {blast.affected_users ? <BlastCount label="Users" value={blast.affected_users} /> : null}
      </div>

      {blast.latency_impact_ns ? (
        <p className="investigation-note">
          The affected endpoints became {formatDurationNs(blast.latency_impact_ns)} slower at p95,
          summed over the services above.
        </p>
      ) : null}

      <div className="blast-lists">
        <NameList title="Services" names={blast.services ?? []} link />
        <NameList title="Endpoints" names={blast.endpoints ?? []} />
        <NameList title="Dependencies" names={blast.dependencies ?? []} />
      </div>

      <div className="severity-breakdown">
        <h4>
          Severity <span className={`severity-badge sev-${severity.level}`}>{severity.level}</span>{' '}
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
  const { before, after } = useMemo(
    () => splitAtCursor(investigation.timeline, cursor),
    [investigation.timeline, cursor],
  )

  return (
    <Panel
      title="Timeline"
      subtitle="Every signal in the window, in one vocabulary, oldest first."
      actions={<TimeMachine start={startedAt} offset={offset} onOffset={onOffset} />}
    >
      <ol className="signal-timeline">
        {before.map((event) => (
          <li key={event.id} className="signal-row">
            <EventLine event={event} />
          </li>
        ))}
        {after.length > 0 && (
          <li className="signal-cursor" aria-label="The time machine cursor">
            <span>{formatClock(cursor)} — everything below had not happened yet</span>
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
  return (
    <span className={event.first_bad ? 'signal signal-first-bad' : 'signal'}>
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
      {event.first_bad && <span className="signal-badge">first bad</span>}
    </span>
  )
}

function DeploymentSection({ investigation }: { investigation: Investigation }) {
  const deployments = investigation.deployments ?? []
  const root = investigation.root_cause

  return (
    <Panel
      title="Deployment correlation"
      subtitle="What changed in the window, and how close it sits to the first bad event."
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
              {related && <span className="deploy-badge">nearest the candidate</span>}
            </li>
          )
        })}
      </ul>
    </Panel>
  )
}

function TraceSection({ investigation }: { investigation: Investigation }) {
  const traces = investigation.trace_samples ?? []

  return (
    <Panel
      title="Trace samples"
      subtitle="Failing traces that contain the chain above, so the claim can be checked span by span."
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

function ActionSection({ playbooks }: { playbooks: Playbook[] }) {
  return (
    <Panel
      title="Recommended actions"
      subtitle="Rules that matched what was observed. Commands are generated to be read, not run."
    >
      {playbooks.map((book) => (
        <article key={book.id} className="playbook">
          <header className="playbook-head">
            <h4>{book.title}</h4>
            <span className="playbook-confidence num" title="How much of the rule's condition matched">
              {(book.confidence * 100).toFixed(0)}% matched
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

          <StepList title="Diagnose" steps={book.diagnostics} />
          <StepList title="Remediate" steps={book.remediation} />

          {(book.commands ?? []).length > 0 && (
            <div className="playbook-commands">
              <h5>Commands</h5>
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
                        list is reviewable. There is deliberately no run button
                        anywhere on this page. */}
                    <span className={`command-safety safety-${command.safety}`}>
                      {command.safety}
                    </span>
                  </div>
                  <pre className="command-line">{command.command}</pre>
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

function StepList({ title, steps }: { title: string; steps: Playbook['diagnostics'] }) {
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
            </li>
          ))}
      </ol>
    </div>
  )
}

function AutopsySection({ incidentID }: { incidentID: number }) {
  const [open, setOpen] = useState(false)

  // Generated on demand: it is a document read after the outage, and fetching
  // it during one would be a request nobody made.
  const autopsy = useResource<Autopsy | null>(
    (signal) => (open ? getAutopsy(incidentID, signal) : Promise.resolve(null)),
    [incidentID, open],
  )

  return (
    <Panel
      title="Autopsy"
      subtitle="The write-up, generated from the analysis above: what happened, what was missing, what to change."
      actions={
        <button type="button" className="button" onClick={() => setOpen((shown) => !shown)}>
          {open ? 'Hide' : 'Generate autopsy'}
        </button>
      }
    >
      {!open ? (
        <p className="investigation-note">
          Nothing is generated until it is asked for — during an outage this document is not the
          thing anybody needs.
        </p>
      ) : autopsy.loading ? (
        <Spinner label="Writing it up" />
      ) : autopsy.error ? (
        <ErrorState error={autopsy.error} onRetry={autopsy.reload} />
      ) : autopsy.data ? (
        <div className="autopsy">
          <dl className="autopsy-facts">
            <dt>What happened</dt>
            <dd>{autopsy.data.what_happened}</dd>
            <dt>Root cause</dt>
            <dd>{autopsy.data.root_cause}</dd>
            <dt>First bad event</dt>
            <dd>{autopsy.data.first_bad_event}</dd>
            {autopsy.data.detection_seconds ? (
              <>
                <dt>Time to detect</dt>
                <dd className="num">{Math.round(autopsy.data.detection_seconds)}s</dd>
              </>
            ) : null}
            {autopsy.data.recovery_seconds ? (
              <>
                <dt>Time to recover</dt>
                <dd className="num">{Math.round(autopsy.data.recovery_seconds)}s</dd>
              </>
            ) : null}
          </dl>

          <NameList title="Recommended prevention" names={autopsy.data.recommended_prevention ?? []} />
          <NameList title="Services with no alert" names={autopsy.data.missing_alerts ?? []} />
          <NameList title="Services with no objective" names={autopsy.data.missing_slos ?? []} />
          <NameList title="Missing resilience" names={autopsy.data.missing_resilience ?? []} />

          {/* The markdown is the artefact that leaves the console — it is what
              gets pasted into the review — so it is offered raw rather than
              rendered into something that cannot be copied back out. */}
          <details className="autopsy-markdown">
            <summary>Markdown</summary>
            <pre>{autopsy.data.markdown}</pre>
          </details>
        </div>
      ) : null}
    </Panel>
  )
}
