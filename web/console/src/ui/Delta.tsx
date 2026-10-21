import { changeOf, formatChange, worseness } from '../lib/delta'
import type { ChangeUnit, Polarity } from '../lib/delta'
import { useT } from '../i18n/I18nProvider'
import './Delta.css'

/*
 * One metric's change since the window before.
 *
 * It renders nothing when there is no baseline, which is the point: a panel
 * that shows "+0%" for every service that has just started reporting teaches
 * the reader to ignore the column.
 */

interface Props {
  now: number
  before: number | undefined
  unit: ChangeUnit
  polarity: Polarity
  /** The metric's own label, used only to name the change out loud. */
  metric: string
}

export function Delta({ now, before, unit, polarity, metric }: Props) {
  const t = useT()
  const change = changeOf(now, before)
  const rendered = formatChange(change, unit)
  if (rendered.kind === 'none') return null

  const verdict = worseness(change, polarity)
  const text = rendered.kind === 'value' ? rendered.text : rendered.kind === 'new' ? t('delta.new') : '—'

  return (
    <span
      className="delta"
      data-verdict={verdict}
      title={rendered.kind === 'flat' ? t('delta.flat') : t('delta.since')}
      aria-label={t('delta.label', {
        metric,
        change: text,
        verdict: verdict === 'bad' ? t('delta.worse') : verdict === 'good' ? t('delta.better') : t('delta.since'),
      })}
    >
      {text}
    </span>
  )
}
