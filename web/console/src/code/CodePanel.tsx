import { useMemo, useState } from 'react'

import { ApiError, getIncidentCode } from '../lib/api'
import type { CodeDiagnosis, CodeHotspot, CodeProof } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { EmptyState, ErrorState, Panel, Pill, Spinner } from '../ui/primitives'
import { Explain } from '../ui/Explain'
import { formatCount, formatDurationNs, formatRelative } from '../lib/format'
import {
  failureRate,
  groupDiagnoses,
  locationLabel,
  measurementText,
  panelState,
  proofFor,
  scoreBars,
  sourceLink,
} from './code'
import type { CodeAnalysis } from '../lib/api'
import './code.css'

/*
 * The code beneath an incident.
 *
 * Everything on this panel was measured over the investigation's own window —
 * not over "now" — and every number has arithmetic behind it that the API
 * already showed its work for. Nothing here scores anything.
 *
 * The three ways this panel can have nothing to show are three different
 * facts, and each one has a different fix: no repository is connected for the
 * service, this instance has no telemetry store, or nothing in the window
 * carried code attributes. Collapsing them into one empty state would send an
 * operator to look at the wrong thing.
 */

export interface CodePanelProps {
  incidentID: number
}

export function CodePanel({ incidentID }: CodePanelProps) {
  const resource = useResource<CodeAnalysis>((signal) => getIncidentCode(incidentID, signal), [
    incidentID,
  ])

  const state = useMemo(() => {
    const failure = resource.error
    const status = failure instanceof ApiError ? failure.status : undefined
    return panelState({
      loading: resource.loading,
      ...(status ? { status } : {}),
      ...(failure && !status ? { message: failure.message } : {}),
      ...(resource.data ? { analysis: resource.data } : {}),
    })
  }, [resource.loading, resource.error, resource.data])

  switch (state.kind) {
    case 'loading':
      return (
        <Panel title="Code">
          <Spinner label="Measuring the code behind this incident" />
        </Panel>
      )
    case 'unmapped':
      return (
        <Panel title="Code">
          <EmptyState
            title="No repository is connected for this service"
            hint="Connect one under Admin → Repositories, and this incident will map to files, lines and commits."
          />
        </Panel>
      )
    case 'unmeasurable':
      return (
        <Panel title="Code">
          <EmptyState
            title="This instance cannot measure code"
            hint="The API has no telemetry store attached, so there are symbols but no numbers beneath them."
          />
        </Panel>
      )
    case 'error':
      return (
        <Panel title="Code">
          <ErrorState error={new Error(state.message)} onRetry={resource.reload} />
        </Panel>
      )
    case 'empty':
      return (
        <Panel title="Code" actions={state.repository ? <Pill>{state.repository.name}</Pill> : null}>
          <EmptyState
            title="Nothing in this window mapped to a line"
            hint="The repository is indexed, but no span carried code.filepath or code.lineno. That is an instrumentation setting, not a defect in this incident."
          />
        </Panel>
      )
    case 'ready':
      return <ReadyPanel analysis={state.analysis} />
  }
}

function ReadyPanel({ analysis }: { analysis: CodeAnalysis }) {
  const groups = useMemo(() => groupDiagnoses(analysis.diagnoses), [analysis.diagnoses])
  const proofs = analysis.proofs ?? []

  return (
    <Panel
      title="Code"
      actions={
        <span className="code-panel__meta">
          <Pill title={`indexed at ${analysis.repository.indexed_commit ?? 'no commit'}`}>
            {analysis.repository.name}
          </Pill>
          <span className="code-panel__window">
            measured {formatRelative(analysis.from)} → {formatRelative(analysis.to)}
          </span>
        </span>
      }
    >
      <div className="code-panel">
        {groups.map((group) => (
          <section key={group.id} className="code-group">
            <h4 className="code-group__title">
              {group.label}
              {group.id === 'measured' || group.id === 'confirmed' ? <Explain term="hotspot" /> : null}
              <span className="code-group__note">{group.note}</span>
            </h4>
            <ul className="code-group__list">
              {group.diagnoses.slice(0, 8).map((diagnosis) => (
                <DiagnosisRow
                  key={`${diagnosis.file}:${diagnosis.line}`}
                  diagnosis={diagnosis}
                  proof={proofFor(proofs, diagnosis)}
                  link={sourceLink(analysis.repository, diagnosis)}
                />
              ))}
            </ul>
          </section>
        ))}
      </div>
    </Panel>
  )
}

function DiagnosisRow({
  diagnosis,
  proof,
  link,
}: {
  diagnosis: CodeDiagnosis
  proof?: CodeProof
  link: string | null
}) {
  const [open, setOpen] = useState(false)
  const label = locationLabel(diagnosis)

  return (
    <li className="code-row">
      <button
        type="button"
        className="code-row__head"
        aria-expanded={open}
        onClick={() => setOpen((was) => !was)}
      >
        <span className={`code-row__confidence code-row__confidence--${diagnosis.confidence}`}>
          {diagnosis.confidence}
        </span>
        <span className="code-row__location">{label}</span>
        {diagnosis.function ? <span className="code-row__function">{diagnosis.function}</span> : null}
        {diagnosis.changed_in_deployment ? (
          <span className="code-row__changed" title="this line is inside the deployment's diff">
            changed
          </span>
        ) : null}
        <span className="code-row__score" title="an evidence score out of 100, never a probability">
          {Math.round(diagnosis.score)}
        </span>
      </button>

      <p className="code-row__summary">{diagnosis.summary}</p>

      {open ? (
        <div className="code-row__detail">
          {diagnosis.runtime ? <HotspotDetail hotspot={diagnosis.runtime} /> : null}

          {(diagnosis.static ?? []).map((finding) => (
            <div key={finding.id} className="code-finding">
              <span className={`code-finding__severity code-finding__severity--${finding.severity}`}>
                {finding.severity}
              </span>
              <span className="code-finding__rule">
                {finding.rule_id} · {finding.rule}
              </span>
              {finding.evidence ? <code className="code-finding__evidence">{finding.evidence}</code> : null}
              <p className="code-finding__recommendation">{finding.recommendation}</p>
            </div>
          ))}

          {proof ? <ProofBlock proof={proof} /> : null}

          {(diagnosis.evidence ?? []).length > 0 ? (
            <ul className="code-row__evidence">
              {(diagnosis.evidence ?? []).map((line) => (
                <li key={line}>{line}</li>
              ))}
            </ul>
          ) : null}

          {link ? (
            <a className="code-row__link" href={link} target="_blank" rel="noreferrer">
              Open at the indexed commit
            </a>
          ) : null}
        </div>
      ) : null}
    </li>
  )
}

function HotspotDetail({ hotspot }: { hotspot: CodeHotspot }) {
  const rate = failureRate(hotspot)
  return (
    <div className="code-hotspot">
      <div className="code-hotspot__numbers">
        <span>{formatCount(hotspot.executions)} executions</span>
        <span>{formatCount(hotspot.errors)} errors</span>
        <span>{rate === null ? 'no executions' : `${rate.toFixed(1)}% failed`}</span>
        <span>{formatDurationNs(hotspot.latency_ns)} total</span>
      </div>
      <ul className="code-hotspot__bars">
        {scoreBars(hotspot).map((bar) => (
          <li key={bar.label} className="code-bar">
            <span className="code-bar__label">{bar.label}</span>
            <span className="code-bar__track">
              <span
                className="code-bar__fill"
                style={{ width: `${Math.min(100, (bar.earned / bar.weight) * 100)}%` }}
              />
            </span>
            <span className="code-bar__value">
              {bar.earned.toFixed(1)} / {bar.weight}
            </span>
          </li>
        ))}
      </ul>
      <p className="code-hotspot__explanation">{hotspot.explanation}</p>
    </div>
  )
}

/* The proof is deliberately rendered even when it fails to prove anything: an
 * investigation tool that only ever shows the arguments that worked is one
 * nobody can check. */
function ProofBlock({ proof }: { proof: CodeProof }) {
  return (
    <div className={`code-proof code-proof--${proof.proven ? 'proven' : 'unproven'}`}>
      <h5 className="code-proof__title">{proof.proven ? 'Proven' : 'Not proven'}</h5>
      <ul className="code-proof__measurements">
        {(proof.measurements ?? []).map((measurement) => (
          <li key={measurement.label}>
            <span className="code-proof__label">{measurement.label}</span>
            <span className="code-proof__value">{measurementText(measurement)}</span>
          </li>
        ))}
      </ul>
      <p className="code-proof__conclusion">{proof.conclusion}</p>
    </div>
  )
}
