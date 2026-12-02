import { useT } from '../i18n/I18nProvider'
import { useOptionalQueryState } from '../state/query'
import { ABSOLUTE_RANGE_ID } from '../lib/timeRange'

const DAY = 24 * 60 * 60

/** The window one press widens to: a day, then the week the data is kept,
 *  and nothing past that or from a fixed window someone chose on purpose. */
export function widerRange(id: string, seconds: number): '24h' | '7d' | null {
  if (id === ABSOLUTE_RANGE_ID) return null
  if (seconds < DAY) return '24h'
  if (seconds < 7 * DAY) return '7d'
  return null
}

/*
 * An empty block that says "widen the window" used to leave the reader to find
 * the picker in the header and guess how far to go. This is the same advice as
 * a button: one press, and the block asks again over the wider window.
 */
export function WidenRange() {
  const t = useT()
  const query = useOptionalQueryState()
  if (!query) return null
  const target = widerRange(query.range.id, query.range.seconds)
  if (!target) return null
  return (
    <button type="button" className="button" onClick={() => query.setRangeId(target)}>
      {t(`range.widen.${target}`)}
    </button>
  )
}
