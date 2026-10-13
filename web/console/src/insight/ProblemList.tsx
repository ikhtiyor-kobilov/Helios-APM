import { Link, useLocation } from 'react-router'

import { useInsight } from './RequestInsight'
import { GRADE_VAR } from './grades'
import { useT } from '../i18n/I18nProvider'
import { EmptyState } from '../ui/primitives'
import { formatCount, formatRelative } from '../lib/format'

/*
 * What went wrong, grouped: one line per operation × status × message, most
 * frequent first. Forty failed requests are one bug or forty, and this is
 * where that is decided — then the line's trace shows one of them.
 */

export function ProblemList({ limit = 8, compact = false }: { limit?: number; compact?: boolean }) {
  const t = useT()
  const { search } = useLocation()
  const { summary, open } = useInsight()
  const problems = (summary.data?.problems ?? []).slice(0, limit)

  if (!summary.data?.problems) return null
  if (problems.length === 0) return <EmptyState title={t('insight.problems.none')} />

  return (
    <ul className={compact ? 'problem-list problem-list-compact' : 'problem-list'}>
      {problems.map((problem) => (
        <li key={`${problem.category}|${problem.service}|${problem.operation}|${problem.http_status}|${problem.message}`} className="problem">
          <button
            type="button"
            className="problem-main"
            onClick={() => open({ category: problem.category === 'suspicious' ? 'suspicious' : problem.category })}
          >
            <span className="problem-kind" style={{ color: GRADE_VAR[problem.category] }}>
              {problem.http_status ? problem.http_status : t(`insight.category.${problem.category}`)}
            </span>
            <span className="problem-what">
              <span className="problem-op">{problem.operation}</span>
              <span className="problem-service">{problem.service}</span>
            </span>
            <span className="problem-message" title={problem.message}>
              {problem.message || t('insight.problems.noMessage')}
            </span>
            <span className="problem-count num">{formatCount(problem.count)}</span>
            <span className="problem-seen cell-sub">{formatRelative(problem.last_seen)}</span>
          </button>
          <Link className="problem-trace" to={{ pathname: `/traces/${problem.sample_trace_id}`, search }} title={t('insight.problems.trace')}>
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <path d="M2 4h8M4 8h8M6 12h8" />
            </svg>
            <span className="visually-hidden">{t('insight.problems.trace')}</span>
          </Link>
        </li>
      ))}
    </ul>
  )
}
