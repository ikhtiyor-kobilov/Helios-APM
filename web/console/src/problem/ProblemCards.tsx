import { Link, useLocation } from 'react-router'

import { FailureMessage } from '../analysis/ErrorLocation'
import { adviceText, failureHeadline } from '../analysis/failureText'
import { useT } from '../i18n/I18nProvider'
import { formatCount, formatRelative } from '../lib/format'
import { EmptyState } from '../ui/primitives'
import { problemHref } from './problemLink'
import type { RankedProblem } from './rank'
import './problem.css'
import { WidenRange } from '../ui/WidenRange'

/*
 * What is wrong with this application, one card a problem, the most harmful
 * first. A card says what broke, where, how much and the first thing to do; the
 * whole of it is one click away, in a window over the page.
 */

function ProblemCard({ problem, lead }: { problem: RankedProblem; lead: boolean }) {
  const t = useT()
  const { search } = useLocation()
  const { row, live, symptoms, operations, occurrences } = problem

  return (
    <li className={lead ? 'problem-card problem-card-lead' : 'problem-card'}>
      <Link className="problem-card-title" to={problemHref(row, search)}>
        {failureHeadline(t, row)}
      </Link>
      <span className={live ? 'problem-card-state problem-live' : 'problem-card-state problem-quiet'}>
        {live ? t('problem.state.live') : t('problem.state.quiet', { ago: formatRelative(row.last_seen) })}
      </span>
      {/* What the service recorded, word for word, under its type. */}
      <FailureMessage failure={row} className="problem-card-message" besides={failureHeadline(t, row)} />
      <p className="problem-card-where">
        <strong>{row.service}</strong> · {operations.slice(0, 3).join(', ')}
        {operations.length > 3 && ` +${operations.length - 3}`}
        {row.location && !row.in_library && (
          <>
            {' · '}
            <code>{row.location}</code>
          </>
        )}
      </p>
      <p className="problem-card-numbers">
        {t('problems.card.count', { count: formatCount(occurrences) })}
        {symptoms > 0 && ` · ${t('problems.card.symptoms', { count: formatCount(symptoms) })}`}
        {' · '}
        {t('problems.card.since', { when: formatRelative(row.first_seen) })}
      </p>
      <p className="problem-card-fix">
        <span>{t('problems.card.first')}</span> {adviceText(t, row, 'fix1')}
      </p>
    </li>
  )
}

export function ProblemCards({ problems, limit }: { problems: readonly RankedProblem[]; limit?: number }) {
  const t = useT()
  if (problems.length === 0) return <EmptyState title={t('problems.none')} hint={t('problems.none.hint')} action={<WidenRange />} />
  const shown = limit ? problems.slice(0, limit) : problems
  return (
    <ol className="problem-cards">
      {shown.map((problem, index) => (
        <ProblemCard
          key={`${problem.row.service}|${problem.row.operation}|${problem.row.type ?? ''}|${problem.row.message ?? ''}`}
          problem={problem}
          lead={index === 0}
        />
      ))}
    </ol>
  )
}

/** The one line an application's dashboard opens on when something is wrong. */
export function WorstProblem({ problems }: { problems: readonly RankedProblem[] }) {
  const t = useT()
  const { search } = useLocation()
  const live = problems.filter((problem) => problem.live)
  const worst = live[0]
  if (!worst) return null
  return (
    <p className="problem-worst" role="status">
      <strong>{t('problems.worst.count', { count: live.length })}</strong>
      <span>{t('problems.worst.first')}</span>
      <Link to={problemHref(worst.row, search)}>{failureHeadline(t, worst.row)}</Link>
      <span className="cell-sub">
        {worst.row.service} · {formatCount(worst.harm)}
      </span>
    </p>
  )
}
