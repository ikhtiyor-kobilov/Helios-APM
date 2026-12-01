import type { CSSProperties } from 'react'
import { Link, useLocation } from 'react-router'

import { useInsight } from './RequestInsight'
import { GRADE_VAR } from './grades'
import { useT } from '../i18n/I18nProvider'
import { useSay } from '../i18n/phrase'
import { EmptyState } from '../ui/primitives'
import { formatCount, formatRelative } from '../lib/format'
import type { RequestProblem } from '../lib/api'

/*
 * What went wrong, grouped: one line per operation × status × message, most
 * frequent first. Forty failed requests are one bug or forty, and this is
 * where that is decided — then the line's trace shows one of them.
 */

export function ProblemList({ limit = 8, compact = false }: { limit?: number; compact?: boolean }) {
  const t = useT()
  const say = useSay()
  const { search } = useLocation()
  const { summary, open } = useInsight()
  const problems = (summary.data?.problems ?? []).slice(0, limit)

  if (!summary.data?.problems) return null
  if (problems.length === 0) return <EmptyState title={t('insight.problems.none')} />

  const keyOf = (problem: RequestProblem) =>
    `${problem.category}|${problem.service}|${problem.operation}|${problem.http_status}|${problem.message}`
  const openOf = (problem: RequestProblem) => () =>
    open({ category: problem.category === 'suspicious' ? 'suspicious' : problem.category })
  const traceLink = (problem: RequestProblem) => (
    <Link className="problem-trace" to={{ pathname: `/traces/${problem.sample_trace_id}`, search }} title={t('insight.problems.trace')}>
      <svg viewBox="0 0 16 16" aria-hidden="true">
        <path d="M2 4h8M4 8h8M6 12h8" />
      </svg>
      <span className="visually-hidden">{t('insight.problems.trace')}</span>
    </Link>
  )

  if (compact) {
    return (
      <ul className="problem-list problem-list-compact">
        {problems.map((problem) => (
          <li key={keyOf(problem)} className="problem">
            <button type="button" className="problem-main" onClick={openOf(problem)}>
              <span className="problem-kind" style={{ color: GRADE_VAR[problem.category] }}>
                {problem.http_status ? problem.http_status : t(`insight.category.${problem.category}`)}
              </span>
              <span className="problem-what">
                <span className="problem-op">{problem.operation}</span>
                <span className="problem-service">{problem.service}</span>
              </span>
              <span className="request-problem-message" title={problem.message}>
                {problem.plain ? say(problem.plain) : problem.message || t('insight.problems.noMessage')}
              </span>
              <span className="problem-count num">{formatCount(problem.count)}</span>
              <span className="problem-seen cell-sub">{formatRelative(problem.last_seen)}</span>
            </button>
            {traceLink(problem)}
          </li>
        ))}
      </ul>
    )
  }

  // The full list is a table: status, where, what it said, how often, how
  // recently — five things compared down the column, which a run of lines
  // without headings left the reader to work out from the shapes.
  const most = Math.max(...problems.map((problem) => problem.count), 1)
  return (
    <div className="table-scroll">
      <table className="problem-table">
        <thead>
          <tr>
            <th scope="col">{t('insight.problems.col.status')}</th>
            <th scope="col">{t('insight.problems.col.where')}</th>
            <th scope="col" className="align-right">
              {t('insight.problems.col.count')}
            </th>
            <th scope="col" className="align-right">
              {t('insight.problems.col.seen')}
            </th>
            <th scope="col">
              <span className="visually-hidden">{t('insight.problems.trace')}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {problems.map((problem) => {
            const tone = GRADE_VAR[problem.category]
            return (
              <tr key={keyOf(problem)}>
                <td>
                  <span className="problem-chip" style={{ '--tone': tone } as CSSProperties}>
                    {problem.http_status ? problem.http_status : t(`insight.category.${problem.category}`)}
                  </span>
                </td>
                <td>
                  {/* What failed and what it said, one under the other: in a
                      half-width panel a column of its own left the message
                      four letters wide. */}
                  <button type="button" className="problem-open" onClick={openOf(problem)}>
                    <span className="problem-head">
                      <span className="problem-op">{problem.operation}</span>
                      <span className="problem-service">{problem.service}</span>
                    </span>
                    <span className="request-problem-message" title={problem.message}>
                      {problem.plain ? say(problem.plain) : problem.message || t('insight.problems.noMessage')}
                    </span>
                  </button>
                </td>
                <td className="num align-right">
                  <span className="problem-count-cell">
                    <span className="problem-count-track" aria-hidden="true">
                      <span style={{ width: `${(problem.count / most) * 100}%`, background: tone }} />
                    </span>
                    {formatCount(problem.count)}
                  </span>
                </td>
                <td className="align-right cell-sub problem-seen">{formatRelative(problem.last_seen)}</td>
                <td className="problem-trace-cell">{traceLink(problem)}</td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}
