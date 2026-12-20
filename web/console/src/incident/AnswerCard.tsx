import { getBusiness } from '../lib/api'
import type { Investigation, PlaybookStep } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { issueWithoutMessage } from './issueText'
import { ImpactSentence } from '../analysis/BusinessImpact'
import { ErrorLocation } from '../analysis/ErrorLocation'
import { usePlaybookText, useSay } from '../i18n/phrase'
import { formatClock, formatRelative, isSetTime } from '../lib/format'

/*
 * The questions, answered before anything else on the page.
 *
 * What happened, when it started, why, where exactly — the line of code, the
 * node, the request, the SQL statement, the new log line — who it touched,
 * and what to do. Every line is a sentence
 * the engine already wrote somewhere further down — the explanation, the
 * leading candidate, the hotspots, the blast radius, the playbook — gathered
 * where the person who was just paged will read first. Nothing here is
 * computed. The four core lines say so when they have no answer, because "we
 * do not know why yet" is an answer too; the "where exactly" lines are left
 * out when there is nothing to point at, since an empty "which node" is noise.
 */

interface Props {
  investigation: Investigation
  service?: string
  from: string
  to: string
  environment?: string
  /** What opened the incident, as its timeline says it: the measured fact. */
  trigger?: string
}

export function AnswerCard({ investigation: inv, service, from, to, environment, trigger }: Props) {
  const t = useT()
  const say = useSay()
  const pb = usePlaybookText()

  const business = useResource(
    (signal) =>
      service
        ? getBusiness(service, { from, to, ...(environment ? { env: environment } : {}) }, signal)
        : Promise.resolve(null),
    [service, from, to, environment],
  )
  const total = business.data?.report.total
  const hasBusiness = Boolean(total && (total.users > 0 || total.value_ok !== 0 || total.value_failed !== 0))

  // "0 services across 0 endpoints" read as "nothing was hit" — on a silent
  // service's incident, where no event can name the service that is down.
  const radius = inv.blast_radius
  const blast = radius && (radius.service_count > 0 || radius.endpoint_count > 0) ? say(radius.summary_phrase, radius.summary) : ''
  // Below the engine's threshold the leading candidate is not a cause, and the
  // explanation is written around it. The card then says what was measured,
  // that no cause is named, and how to find one, as the root-cause section
  // below it does.
  const certainty = inv.certainty
  const unproven = certainty?.level === 'insufficient'
  const what = (unproven ? trigger || blast : say(inv.explanation?.summary_phrase, inv.explanation?.summary) || blast) || t('answer.what.none')
  const why = unproven
    ? `${t('inv.certainty.insufficient')} ${say(certainty.reason_phrase, certainty.reason)}`
    : inv.root_cause
      ? say(inv.root_cause.summary_phrase, inv.root_cause.summary)
      : t('answer.why.none')

  const first = inv.first_bad_event
  const startedAt = first && isSetTime(first.event.timestamp) ? first.event.timestamp : undefined

  // The dominant error, preferring the one on the root cause's own service:
  // that is where the fix goes.
  const rootService = inv.root_cause?.service || inv.root_cause?.component
  const issues = inv.issues ?? []
  const issue = inv.explanation?.issue ?? issues.find((i) => i.service === rootService) ?? issues[0]

  const hotspots = inv.explanation?.hotspots ?? []
  const node = hotspots.find((h) => h.kind === 'instance')
  const request = hotspots.find((h) => h.kind === 'transaction')
  const statement = (inv.statements ?? [])[0]
  const newLog = (inv.root_cause?.evidence ?? []).find((e) => e.kind === 'new_log_pattern')

  const books = [...(inv.playbooks ?? [])].sort((a, b) => b.confidence - a.confidence)
  const book = books[0]
  const firstStep = (steps: PlaybookStep[]) => [...steps].sort((a, b) => a.order - b.order)[0]
  // With no cause named there is nothing to fix yet: the step is the
  // playbook's first way to find it.
  const step = book ? (unproven ? (firstStep(book.diagnostics) ?? firstStep(book.remediation)) : (firstStep(book.remediation) ?? firstStep(book.diagnostics))) : undefined

  return (
    <section className="answer-card" aria-label={t('answer.label')}>
      <dl>
        <div className="answer-row">
          <dt>{t('answer.what')}</dt>
          <dd>{what}</dd>
        </div>
        {startedAt && first && (
          <div className="answer-row">
            <dt>{t('answer.when')}</dt>
            <dd>
              {t('answer.when.at', { clock: formatClock(startedAt), ago: formatRelative(startedAt) })}{' '}
              <span className="answer-faint">{say(first.reason_phrase, first.reason)}</span>
            </dd>
          </div>
        )}
        <div className="answer-row">
          <dt>{t('answer.why')}</dt>
          <dd>{why}</dd>
        </div>
        {issue && (
          <div className="answer-row">
            <dt>{t('answer.code')}</dt>
            <dd>
              {issue.location ? <ErrorLocation failure={{ location: issue.location, in_library: issue.in_library }} /> : null}{' '}
              {t('answer.code.error', {
                error: issue.exception || issue.sample_message || issue.message || issueWithoutMessage(t, issue),
                service: issue.service,
                count: issue.occurrence_count,
              })}
              {!issue.location && <span className="answer-faint"> {t('answer.code.noStack')}</span>}
            </dd>
          </div>
        )}
        {node && (
          <div className="answer-row">
            <dt>{t('answer.node')}</dt>
            <dd>{say(node.summary_phrase, node.summary)}</dd>
          </div>
        )}
        {request && (
          <div className="answer-row">
            <dt>{t('answer.request')}</dt>
            <dd>{say(request.summary_phrase, request.summary)}</dd>
          </div>
        )}
        {statement && (
          <div className="answer-row">
            <dt>{t('answer.sql')}</dt>
            <dd>
              {say(statement.summary_phrase, statement.summary)}{' '}
              <a href="#section-statements">{t('answer.more')}</a>
            </dd>
          </div>
        )}
        {newLog && (
          <div className="answer-row">
            <dt>{t('answer.logs')}</dt>
            <dd>{say(newLog.summary_phrase, newLog.summary)}</dd>
          </div>
        )}
        <div className="answer-row">
          <dt>{t('answer.impact')}</dt>
          <dd>
            {blast || (service ? t('answer.impact.self', { service }) : t('answer.impact.none'))}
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
                {unproven && `${t('answer.do.find')} `}
                {book ? pb(book.id, step.action) : step.action}
                {book && <span className="answer-faint"> — {pb(book.id, book.title)}</span>}{' '}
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
