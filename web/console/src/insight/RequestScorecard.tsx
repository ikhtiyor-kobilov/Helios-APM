import { useInsight } from './RequestInsight'
import { GRADE_VAR } from './grades'
import { countOf } from '../lib/api'
import type { RequestBreakdown, RequestCategory } from '../lib/api'
import { SamplingNote } from '../ui/SamplingNote'
import { useT } from '../i18n/I18nProvider'
import { ErrorState, Spinner } from '../ui/primitives'
import { formatCount, formatDurationNs, formatPercent, formatPerMinute } from '../lib/format'
import { changeOf, formatChange, worseness } from '../lib/delta'
import type { ChangeUnit, Polarity } from '../lib/delta'

/*
 * The scorecard: how much, how fast, how often it failed — and then every
 * kind of bad request as its own line, each a button that opens the requests
 * behind it.
 *
 * Every number carries its change against the comparison the charts draw (or,
 * with that off, against the window before), because "9 errors" is only
 * information next to "and there were 2".
 */

const ROWS: readonly RequestCategory[] = ['slow', 'very_slow', 'stalled', 'error', '5xx', '4xx', 'suspicious']

/* Which way is bad, per row: every one of these is worse when it goes up. */
const WORSE_UP = true

export function RequestScorecard({ compact = false }: { compact?: boolean }) {
  const t = useT()
  const { summary, open } = useInsight()

  if (summary.loading && !summary.data) return <Spinner label={t('insight.loading')} />
  if (summary.error && !summary.data) return <ErrorState error={summary.error} onRetry={summary.reload} />
  const data = summary.data
  // An answer without totals is not a summary (a proxy's error page, an
  // older API): drawing nothing beats throwing the whole page away.
  if (!data?.totals) return null

  const totals = data.totals
  const before: RequestBreakdown | undefined = data.previous
  const seconds = Math.max(1, (Date.parse(data.range.to) - Date.parse(data.range.from)) / 1000)
  const beforeSeconds = seconds

  const perMin = (totals.calls / seconds) * 60
  const perMinBefore = before ? (before.calls / beforeSeconds) * 60 : undefined
  const mean = totals.calls > 0 ? totals.duration_sum_ns / totals.calls : 0
  const meanBefore = before && before.calls > 0 ? before.duration_sum_ns / before.calls : undefined
  const errorRate = totals.calls > 0 ? totals.errors / totals.calls : 0
  const errorRateBefore = before && before.calls > 0 ? before.errors / before.calls : undefined
  // No request is no measurement: "0" for a response time read as instant,
  // and a change against the window before read as a 100% improvement.
  const none = totals.calls === 0

  return (
    <div className={compact ? 'scorecard scorecard-compact' : 'scorecard'}>
      <div className="scorecard-kpis">
        <Kpi
          label={t('insight.kpi.load')}
          value={formatPerMinute(perMin)}
          unit={t('insight.unit.perMin')}
          now={perMin}
          before={perMinBefore}
          unitKind="ratio"
          polarity="neutral"
          onClick={() => open({ category: '' })}
        />
        <Kpi
          label={t('insight.kpi.response')}
          value={none ? '—' : formatDurationNs(mean)}
          hint={none ? t('insight.kpi.none') : `p95 ${formatDurationNs(totals.p95_ns)}`}
          now={mean}
          before={none ? undefined : meanBefore}
          unitKind="ratio"
          polarity="up-is-bad"
          onClick={() => open({ category: 'slow' })}
        />
        <Kpi
          label={t('insight.kpi.errors')}
          value={none ? '—' : formatPercent(errorRate)}
          hint={none ? t('insight.kpi.none') : t('insight.kpi.errors.count', { count: formatCount(totals.errors) })}
          now={errorRate}
          before={none ? undefined : errorRateBefore}
          unitKind="points"
          polarity="up-is-bad"
          tone={totals.errors > 0 ? 'bad' : undefined}
          onClick={() => open({ category: 'error' })}
        />
      </div>

      <GradeBar totals={totals} onPick={(category) => open({ category })} />

      {/* A table, not a grid of lines: seven kinds of request compared on
          the same three numbers is what a table is for, and its headings say
          which number is which instead of leaving a reader to guess that the
          small one is a share. */}
      <div className="table-scroll">
        <table className="scorecard-table">
          <thead>
            <tr>
              <th scope="col">{t('insight.table.kind')}</th>
              <th scope="col" className="align-right">{t('insight.table.count')}</th>
              <th scope="col" className="align-right">{t('insight.table.share')}</th>
              {/* A side panel has room for three columns; the change is in the
                  tiles above it there. */}
              {!compact && <th scope="col" className="align-right">{t('insight.table.change')}</th>}
            </tr>
          </thead>
          <tbody>
            {ROWS.map((category) => {
              const count = countOf(totals, category)
              const share = totals.calls > 0 ? count / totals.calls : 0
              const was = before ? countOf(before, category) : undefined
              const change = formatChange(changeOf(count, was), 'ratio')
              const direction = was === undefined ? 'flat' : count > was ? 'up' : count < was ? 'down' : 'flat'
              const label = t(`insight.category.${category}`)
              return (
                <tr key={category} className={count > 0 ? 'has-count' : undefined}>
                  <th scope="row">
                    <button
                      type="button"
                      className="scorecard-row"
                      onClick={() => open({ category })}
                      disabled={count === 0}
                      aria-label={`${label} ${formatCount(count)}`}
                    >
                      <i className="grade-dot" style={{ background: GRADE_VAR[category] }} />
                      <span className="scorecard-row-label">{label}</span>
                    </button>
                  </th>
                  <td className="num align-right scorecard-row-count">{formatCount(count)}</td>
                  <td className="num align-right">
                    <span className="scorecard-share">
                      <span className="scorecard-share-track" aria-hidden="true">
                        <span style={{ width: `${Math.min(100, share * 100 * 4)}%`, background: GRADE_VAR[category] }} />
                      </span>
                      <span className="scorecard-row-share">{formatPercent(share)}</span>
                    </span>
                  </td>
                  {!compact && (
                    <td
                      className={`num align-right scorecard-row-delta delta-${direction === 'flat' ? 'flat' : (direction === 'up') === WORSE_UP ? 'bad' : 'good'}`}
                      title={was !== undefined ? t('insight.before', { value: formatCount(was) }) : undefined}
                    >
                      {change.kind === 'value' ? change.text : change.kind === 'new' ? t('insight.new') : '—'}
                    </td>
                  )}
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <SamplingNote />
    </div>
  )
}

function Kpi({
  label,
  value,
  unit,
  hint,
  now,
  before,
  unitKind,
  polarity,
  tone,
  onClick,
}: {
  label: string
  value: string
  unit?: string
  hint?: string
  now: number
  before: number | undefined
  unitKind: ChangeUnit
  /* More or less traffic is not by itself better or worse: the load moves
     in grey, and only a row whose rise hurts is drawn red. */
  polarity: Polarity
  tone?: 'bad'
  onClick: () => void
}) {
  const t = useT()
  const change = changeOf(now, before)
  const rendered = formatChange(change, unitKind)
  const verdict = worseness(change, polarity)
  return (
    <button type="button" className={tone ? `kpi kpi-${tone}` : 'kpi'} onClick={onClick}>
      <span className="kpi-label">{label}</span>
      <span className="kpi-value num">
        {value}
        {unit && <span className="kpi-unit">{unit}</span>}
      </span>
      <span className="kpi-foot">
        {rendered.kind === 'value' && (
          <span className={`kpi-delta delta-${verdict === 'neutral' ? 'flat' : verdict}`}>
            {change!.direction === 'up' ? '▲' : '▼'} {rendered.text.replace(/^[+−-]/, '')}
          </span>
        )}
        {rendered.kind === 'flat' && <span className="kpi-delta delta-flat">{t('insight.steady')}</span>}
        {hint && <span className="kpi-hint">{hint}</span>}
      </span>
    </button>
  )
}

/** The five grades as one bar, each segment as wide as its share — and a
 *  button, like the rows under it. */
function GradeBar({ totals, onPick }: { totals: RequestBreakdown; onPick: (category: RequestCategory) => void }) {
  const t = useT()
  if (totals.calls === 0) return <div className="grade-bar grade-bar-empty" />
  const grades: RequestCategory[] = ['normal', 'slow', 'very_slow', 'stalled', 'error']
  return (
    <div className="grade-bar" role="list" aria-label={t('insight.grades')}>
      {grades.map((grade) => {
        const count = countOf(totals, grade)
        if (count === 0) return null
        const share = count / totals.calls
        return (
          <button
            key={grade}
            type="button"
            role="listitem"
            className="grade-bar-segment"
            style={{ flexGrow: share, background: GRADE_VAR[grade] }}
            title={`${t(`insight.category.${grade}`)}: ${formatCount(count)} (${formatPercent(share)})`}
            aria-label={`${t(`insight.category.${grade}`)}: ${formatCount(count)}`}
            onClick={() => onPick(grade)}
          />
        )
      })}
    </div>
  )
}
