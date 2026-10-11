import { useState } from 'react'

import type { TransactionPoint } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { formatClock, formatCount, formatPercent } from '../lib/format'
import { TX_STATE_VAR } from '../map/txHealth'
import type { TxState } from '../map/txHealth'
import './transactions.css'

/*
 * The scorecard over time.
 *
 * Every bucket's calls stacked by what happened to them, graded against one
 * baseline for the whole window, so a stripe of orange that starts at 14:20
 * is a change at 14:20 and not a re-grading. Bars rather than areas: each
 * bucket is a count of calls, and a filled curve between two counts draws
 * calls that were never made.
 *
 * Height is the calls in the bucket, not a percentage: a bucket with ten calls
 * and half of them slow is a different story from one with ten thousand, and a
 * normalised chart would draw them the same.
 */

const STATES: TxState[] = ['normal', 'slow', 'very_slow', 'stalled', 'failed']
const WIDTH = 720
const HEIGHT = 150
const PAD = { top: 8, right: 8, bottom: 20, left: 8 }

function countOf(point: TransactionPoint, state: TxState): number {
  switch (state) {
    case 'normal':
      return point.normal
    case 'slow':
      return point.slow
    case 'very_slow':
      return point.very_slow
    case 'stalled':
      return point.stalled
    case 'failed':
      return point.failed
  }
}

export function ScorecardChart({ points }: { points: TransactionPoint[] }) {
  const t = useT()
  const [hover, setHover] = useState<number | null>(null)

  const top = Math.max(1, ...points.map((point) => point.calls))
  const plotW = WIDTH - PAD.left - PAD.right
  const plotH = HEIGHT - PAD.top - PAD.bottom
  const slot = plotW / Math.max(points.length, 1)
  const bar = Math.max(1, slot * 0.78)

  const totals = STATES.map((state) => ({
    state,
    count: points.reduce((sum, point) => sum + countOf(point, state), 0),
  }))
  const all = totals.reduce((sum, entry) => sum + entry.count, 0)
  const hovered = hover !== null ? points[hover] : undefined

  return (
    <div className="tx-score">
      <ul className="tx-score-legend">
        {totals.map(({ state, count }) => (
          <li key={state}>
            <i style={{ background: TX_STATE_VAR[state] }} aria-hidden="true" />
            <span>{t(`tx.state.${state}`)}</span>
            <span className="num">{all > 0 ? formatPercent(count / all) : '—'}</span>
          </li>
        ))}
      </ul>

      <div className="tx-score-plot">
        <svg
          viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
          className="tx-score-svg"
          role="img"
          aria-label={t('txs.score.label', {
            normal: all > 0 ? formatPercent(totals[0]!.count / all) : '—',
          })}
          onPointerLeave={() => setHover(null)}
        >
          <line x1={PAD.left} x2={WIDTH - PAD.right} y1={HEIGHT - PAD.bottom} y2={HEIGHT - PAD.bottom} className="chart-grid" />
          {points.map((point, index) => {
            const x = PAD.left + index * slot + (slot - bar) / 2
            let y = HEIGHT - PAD.bottom
            return (
              <g
                key={point.timestamp}
                onPointerEnter={() => setHover(index)}
                className={hover === index ? 'tx-score-col is-hover' : 'tx-score-col'}
              >
                {/* An invisible full-height target, so a bucket with three calls
                    can still be hovered. */}
                <rect x={PAD.left + index * slot} y={PAD.top} width={slot} height={plotH} fill="transparent" />
                {STATES.map((state) => {
                  const count = countOf(point, state)
                  if (count === 0) return null
                  const h = (count / top) * plotH
                  y -= h
                  return <rect key={state} x={x} y={y} width={bar} height={Math.max(h, 0.5)} fill={TX_STATE_VAR[state]} />
                })}
              </g>
            )
          })}
          {points.length > 0 && (
            <>
              <text x={PAD.left} y={HEIGHT - 4} className="chart-axis-label">
                {formatClock(points[0]!.timestamp)}
              </text>
              <text x={WIDTH - PAD.right} y={HEIGHT - 4} className="chart-axis-label" textAnchor="end">
                {formatClock(points[points.length - 1]!.timestamp)}
              </text>
            </>
          )}
        </svg>

        {hovered && (
          <div className="tx-score-tip" role="status">
            <strong>{formatClock(hovered.timestamp)}</strong>
            <span>{t('txs.score.calls', { count: formatCount(hovered.calls) })}</span>
            {STATES.filter((state) => countOf(hovered, state) > 0).map((state) => (
              <span key={state}>
                <i style={{ background: TX_STATE_VAR[state] }} aria-hidden="true" />
                {t(`tx.state.${state}`)} {formatCount(countOf(hovered, state))}
              </span>
            ))}
          </div>
        )}
      </div>
    </div>
  )
}
