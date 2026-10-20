import { useOptionalQueryState } from '../state/query'
import { useT } from '../i18n/I18nProvider'

/*
 * Said beside a number read from raw spans while the collector samples.
 *
 * The rollups count every span (dropped ones reach them through
 * spans_unsampled), so service rates, transactions and SLOs are whole. What
 * is a sample is anything counted from the stored spans themselves: the
 * traces list, and the request grades, which are judged span by span. With
 * errors and slow traces always kept, those counts lean towards failure, and
 * the reader has to be told rather than left to trust them as totals.
 */
export function SamplingNote() {
  const t = useT()
  const sampling = useOptionalQueryState()?.health.data?.sampling
  if (!sampling?.enabled) return null
  return (
    <p className="section-hint" role="note">
      {t('sampling.note', { share: `${Math.round((sampling.probability ?? 0) * 100)}%` })}
    </p>
  )
}
