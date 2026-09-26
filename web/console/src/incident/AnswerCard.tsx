import { getBusiness } from '../lib/api'
import type { Investigation } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { ImpactSentence } from '../analysis/BusinessImpact'

/*
 * The four questions, answered before anything else on the page.
 *
 * What happened, why, who it touched, and what to do. Every line is a sentence
 * the engine already wrote somewhere further down — the explanation, the
 * leading candidate, the blast radius, the playbook — gathered where the
 * person who was just paged will read first. Nothing here is computed: a line
 * with no answer says so, because "we do not know why yet" is an answer too.
 */

interface Props {
  investigation: Investigation
  service?: string
  from: string
  to: string
  environment?: string
}

export function AnswerCard({ investigation: inv, service, from, to, environment }: Props) {
  const t = useT()

  const business = useResource(
    (signal) =>
      service
        ? getBusiness(service, { from, to, ...(environment ? { env: environment } : {}) }, signal)
        : Promise.resolve(null),
    [service, from, to, environment],
  )
  const total = business.data?.report.total
  const hasBusiness = Boolean(total && (total.users > 0 || total.value_ok !== 0 || total.value_failed !== 0))

  const what = inv.explanation?.summary || inv.blast_radius?.summary || t('answer.what.none')
  const why = inv.root_cause?.summary || t('answer.why.none')

  const books = [...(inv.playbooks ?? [])].sort((a, b) => b.confidence - a.confidence)
  const book = books[0]
  const step = book ? ([...book.remediation].sort((a, b) => a.order - b.order)[0] ?? book.diagnostics[0]) : undefined

  return (
    <section className="answer-card" aria-label={t('answer.label')}>
      <dl>
        <div className="answer-row">
          <dt>{t('answer.what')}</dt>
          <dd>{what}</dd>
        </div>
        <div className="answer-row">
          <dt>{t('answer.why')}</dt>
          <dd>
            {why}
            {inv.root_cause && (
              <span className="answer-faint"> {t('answer.why.score', { score: inv.root_cause.score.toFixed(0) })}</span>
            )}
          </dd>
        </div>
        <div className="answer-row">
          <dt>{t('answer.impact')}</dt>
          <dd>
            {inv.blast_radius?.summary || t('answer.impact.none')}
            {hasBusiness && total && (
              <span className="answer-business">
                {' '}
                <ImpactSentence impact={total} />
              </span>
            )}
          </dd>
        </div>
        <div className="answer-row">
          <dt>{t('answer.do')}</dt>
          <dd>
            {step ? (
              <>
                {step.action}
                {book && <span className="answer-faint"> — {book.title}</span>}{' '}
                <a href="#section-actions">{t('answer.do.all')}</a>
              </>
            ) : (
              t('answer.do.none')
            )}
          </dd>
        </div>
      </dl>
    </section>
  )
}
