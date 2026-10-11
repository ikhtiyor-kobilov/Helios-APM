import type { BusinessTransaction } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { formatCount, formatDurationNs, formatPercent } from '../lib/format'
import { TX_STATE_VAR, txSegments } from '../map/txHealth'
import type { TxSegment } from '../map/txHealth'
import './transactions.css'

/*
 * A row of calls rather than a percentile.
 *
 * The bar is the window's calls sorted into what happened to them, graded
 * against what this transaction itself normally costs. It sits next to the p95
 * rather than instead of it because the two answer different questions: the
 * percentile says how slow the tail was, the bar says how many people were in
 * it.
 */
export function TxHealthBar({ tx }: { tx: Pick<BusinessTransaction, 'calls' | 'health'> }) {
  const t = useT()
  const segments = txSegments(tx)

  if (segments.length === 0) {
    return <span className="tx-ungraded">{t('map.tx.health.none')}</span>
  }

  const describe = (segment: TxSegment) =>
    t('map.tx.health.segment', {
      state: t(`tx.state.${segment.state}`),
      count: formatCount(segment.count),
      share: formatPercent(segment.share),
    })

  // The baseline is part of the sentence: "slow" is three times what this
  // transaction usually costs, and without that number it is an opinion.
  const baseline = tx.health?.baseline_ns
    ? t('map.tx.health.baseline', { duration: formatDurationNs(tx.health.baseline_ns) })
    : ''
  const estimated = tx.health?.estimated ? t('map.tx.health.estimated') : ''
  const title = [...segments.map(describe), baseline, estimated].filter(Boolean).join(' · ')

  return (
    <span className="tx-health" title={title} aria-label={title} role="img">
      {segments.map((segment) => (
        <i
          key={segment.state}
          className="tx-health-part"
          style={{ background: TX_STATE_VAR[segment.state], flexGrow: segment.share }}
          aria-hidden="true"
        />
      ))}
    </span>
  )
}
