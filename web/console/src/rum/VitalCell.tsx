import { useT } from '../i18n/I18nProvider'
import { HEALTH_VAR } from '../lib/health'
import { formatVital, rate, RATING_HEALTH, type Vital } from './vitals'

/** A p75 vital, coloured and named by Google's rating; a dash when not measured. */
export function VitalCell({ vital, value }: { vital: Vital; value: number | null | undefined }) {
  const t = useT()
  const rating = rate(vital, value)
  if (!rating) return <span className="num rum-unmeasured">—</span>
  return (
    <span className="num rum-vital" title={t(`rum.rating.${rating}`)} style={{ color: HEALTH_VAR[RATING_HEALTH[rating]] }}>
      {formatVital(vital, value)}
    </span>
  )
}
