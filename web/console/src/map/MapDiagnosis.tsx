import { Link } from 'react-router'

import { explainService, getServicePlaybook } from '../lib/api'
import type { Explanation, Playbook } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { HEALTH_VAR } from '../lib/health'
import type { Finding } from './diagnose'

/*
 * The problem, and the thing to do about it, side by side.
 *
 * Two columns rather than a paragraph, because they are two different kinds of
 * sentence and people read them at different times. Under pressure the right
 * column is the only one anybody reads; afterwards, writing the incident up,
 * the left column is. A single block of prose serves neither, and a block of
 * prose is what "why is this red" turns into every time it is written as one.
 *
 * The left column is measurement and the right is instruction, and the rule
 * holds in both directions: nothing on the left tells anybody what to do, and
 * nothing on the right claims a number it has not shown.
 *
 * The rows come from two places that answer the same question at different
 * depths. `findings` is arithmetic over what is already on the screen and is
 * always there. The explanation and the playbook come from the investigator,
 * which reads change events and an anomaly history this page cannot see — a
 * better answer when the instance has one, and absent on an instance that does
 * not, on a viewer without the permission, and for the first second after a
 * click. So they are additions to the table, never the table itself.
 */

interface Props {
  service: string
  /** What the map worked out by itself. Never empty by accident: a node with
   *  nothing wrong with it does not render this panel at all. */
  findings: Finding[]
  /** Whether to ask the investigator. Infrastructure has no service page
   *  behind it, so there is nothing to ask about a PostgreSQL node. */
  ask: boolean
  refreshMs: number
  /** The console's window and environment, carried into every link. */
  search: string
}

export function MapDiagnosis({ service, findings, ask, refreshMs, search }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const { env } = useQueryState()

  /* One request each, and each one settled on its own. A 403 on the playbook
     must cost the playbook and nothing else: the arithmetic in the left column
     is the part that has to survive an instance with no investigator on it. */
  const explanation = useResource<Explanation | null>(
    (signal) => (ask ? explainService(service, { ...resolveWindow(), env }, signal) : Promise.resolve(null)),
    [service, ask, resolveWindow, env],
    refreshMs,
  )

  const playbooks = useResource<Playbook[]>(
    async (signal) => {
      if (!ask) return []
      const answer = await getServicePlaybook(service, { ...resolveWindow(), env }, signal)
      return answer.playbooks ?? []
    },
    [service, ask, resolveWindow, env],
    refreshMs,
  )

  // The best-matched rule, not all of them. A list of six playbooks is a
  // second problem to triage.
  const playbook = [...(playbooks.data ?? [])].sort((a, b) => b.confidence - a.confidence)[0]
  const reasons = explanation.data?.reasons ?? []

  if (findings.length === 0 && reasons.length === 0 && !playbook) return null

  return (
    <section className="map-diagnosis" aria-labelledby="map-diagnosis-title">
      <div className="map-diagnosis-head">
        <h3 id="map-diagnosis-title" className="map-section-title">
          {t('map.diagnosis.title')}
        </h3>
        <p className="map-section-hint">{t('map.diagnosis.hint')}</p>
      </div>

      <div className="map-diagnosis-grid">
        <div className="map-diagnosis-column-head">{t('map.diagnosis.problem')}</div>
        <div className="map-diagnosis-column-head">{t('map.diagnosis.solution')}</div>

        {findings.map((finding) => (
          <FindingRow key={finding.id} finding={finding} search={search} />
        ))}
      </div>

      {/* What the investigator added, below what the map worked out: the same
          order the reader's confidence goes in. */}
      {(reasons.length > 0 || playbook) && (
        <div className="map-diagnosis-deep">
          {reasons.length > 0 && (
            <div className="map-diagnosis-deep-col">
              <h4 className="map-subsection-title">{t('map.diagnosis.investigator')}</h4>
              <ul className="map-reasons">
                {reasons.map((reason) => (
                  <li key={reason}>{reason}</li>
                ))}
              </ul>
              {explanation.data?.candidate && (
                <p className="map-diagnosis-candidate">
                  {t('map.diagnosis.candidate', {
                    component: explanation.data.candidate.component,
                    score: Math.round(explanation.data.candidate.score),
                    label: explanation.data.candidate.score_label,
                  })}
                </p>
              )}
            </div>
          )}

          {playbook && (
            <div className="map-diagnosis-deep-col">
              <h4 className="map-subsection-title">
                {t('map.diagnosis.playbook', { title: playbook.title })}
              </h4>
              {/* Remediation before diagnostics: the reader is here because
                  something is on fire, and "what will put it out" beats "how to
                  confirm what it is". The diagnostics are one scroll below. */}
              <ol className="map-steps">
                {playbook.remediation.slice(0, 4).map((step) => (
                  <li key={step.order}>
                    <span className="map-step-action">{step.action}</span>
                    {step.why && <span className="map-step-why">{step.why}</span>}
                  </li>
                ))}
              </ol>
              {playbook.diagnostics.length > 0 && (
                <details className="map-steps-more">
                  <summary>{t('map.diagnosis.diagnostics')}</summary>
                  <ol className="map-steps">
                    {playbook.diagnostics.map((step) => (
                      <li key={step.order}>
                        <span className="map-step-action">{step.action}</span>
                        {step.why && <span className="map-step-why">{step.why}</span>}
                      </li>
                    ))}
                  </ol>
                </details>
              )}
            </div>
          )}
        </div>
      )}
    </section>
  )
}

function FindingRow({ finding, search }: { finding: Finding; search: string }) {
  const t = useT()

  return (
    <>
      <div className="map-finding" style={{ borderLeftColor: HEALTH_VAR[finding.severity] }}>
        <p className="map-finding-problem">{t(finding.problem.key, finding.problem.params)}</p>
        {/* The numbers the sentence was derived from. Small, monospaced and
            never rounded further than the sentence already rounded them. */}
        <ul className="map-evidence">
          {finding.evidence.map((item) => (
            <li key={item} className="num">
              {item}
            </li>
          ))}
        </ul>
      </div>

      <div className="map-finding map-finding-solution">
        <p className="map-finding-action">{t(finding.solution.key, finding.solution.params)}</p>
        {finding.link && (
          <Link
            className="map-finding-link"
            to={{ pathname: finding.link.to, search: withService(search, finding.link.service) }}
          >
            {t(finding.link.labelKey)}
          </Link>
        )}
      </div>
    </>
  )
}

/** The map's query string with a service added, so a followed link lands on
 *  the same window, the same environment and this one service. */
function withService(search: string, name: string | undefined): string {
  const params = new URLSearchParams(search)
  params.delete('service')
  if (name) params.set('service', name)
  return `?${params.toString()}`
}
