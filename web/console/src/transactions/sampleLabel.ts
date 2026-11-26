import type { TransactionDetail } from '../lib/api'
import { formatCount, formatRelative } from '../lib/format'

type Translate = (key: string, params?: Record<string, string | number>) => string

/**
 * Which traces a transaction's breakdown read: the newest ones, and when they
 * started. The page header gives day-long figures (p50, p95); a flow measured
 * over the last ten minutes beside them reads as a contradiction until it
 * says which minutes it is about.
 */
export function sampleLabel(
  t: Translate,
  detail: Pick<TransactionDetail, 'sampled' | 'sample_from' | 'sample_to'>,
  now: Date = new Date(),
): string {
  const count = formatCount(detail.sampled)
  if (!detail.sample_from || !detail.sample_to) return t('map.txdetail.sampled', { count })
  return t('map.txdetail.sampled.newest', {
    count,
    from: formatRelative(detail.sample_from, now),
    to: formatRelative(detail.sample_to, now),
  })
}
