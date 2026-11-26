import type { HealthCondition, HealthCriteria, HealthMetric, HealthScope } from '../../lib/api'
import { formatDecimal } from '../../lib/format'
import { useT } from '../../i18n/I18nProvider'
import { Select } from '../../ui/Select'

/*
 * One level of a health rule: a list of conditions joined by all or any.
 *
 * Thresholds are stored in the units the evaluator compares in — nanoseconds,
 * fractions — and typed in the units a person thinks in. A relative condition
 * is typed as a multiple, "3×", because that is what it is.
 */

const SERVICE_METRICS: HealthMetric[] = ['error_rate', 'latency_p95', 'latency_p99', 'latency_p50', 'rate']
// The two shares are graded against a transaction's own baseline, so only a
// transaction has them.
const TRANSACTION_METRICS: HealthMetric[] = [...SERVICE_METRICS, 'slow_share', 'stalled_share']

const MAX_CONDITIONS = 8

interface Unit {
  label: string
  toStored: (shown: number) => number
  toShown: (stored: number) => number
}

const MS: Unit = { label: 'ms', toStored: (shown) => shown * 1e6, toShown: (stored) => stored / 1e6 }
const PERCENT: Unit = { label: '%', toStored: (shown) => shown / 100, toShown: (stored) => stored * 100 }
const RATE: Unit = { label: '/s', toStored: (shown) => shown, toShown: (stored) => stored }
const TIMES: Unit = { label: '×', toStored: (shown) => shown, toShown: (stored) => stored }

export function unitOf(condition: Pick<HealthCondition, 'metric' | 'relative'>): Unit {
  if (condition.relative) return TIMES
  switch (condition.metric) {
    case 'error_rate':
    case 'slow_share':
    case 'stalled_share':
      return PERCENT
    case 'rate':
      return RATE
    default:
      return MS
  }
}

/** Whether a metric can be relative. The shares already are — to the
 *  transaction's baseline — and a ratio of ratios means nothing. */
export function canBeRelative(metric: HealthMetric): boolean {
  return metric !== 'slow_share' && metric !== 'stalled_share'
}

interface Props {
  level: 'critical' | 'warning'
  scope: HealthScope
  value: HealthCriteria | undefined
  onChange: (value: HealthCriteria | undefined) => void
}

export function HealthCriteriaEditor({ level, scope, value, onChange }: Props) {
  const t = useT()
  const metrics = scope === 'transaction' ? TRANSACTION_METRICS : SERVICE_METRICS

  if (!value) {
    return (
      <fieldset className="admin-fieldset health-criteria">
        <legend>{t(`rules.health.${level}`)}</legend>
        <button
          type="button"
          className="button"
          onClick={() =>
            onChange({ match: 'any', conditions: [{ metric: 'error_rate', comparator: '>', threshold: level === 'critical' ? 0.1 : 0.02 }] })
          }
        >
          {t('rules.health.addLevel')}
        </button>
      </fieldset>
    )
  }

  const setCondition = (index: number, patch: Partial<HealthCondition>) =>
    onChange({
      ...value,
      conditions: value.conditions.map((condition, i) => (i === index ? { ...condition, ...patch } : condition)),
    })

  return (
    <fieldset className={`admin-fieldset health-criteria health-criteria-${level}`}>
      <legend>{t(`rules.health.${level}`)}</legend>
      <div className="health-match">
        <Select
          label={t('rules.health.match')}
          value={value.match}
          onChange={(match) => onChange({ ...value, match: match as 'all' | 'any' })}
          options={[
            { value: 'any', label: t('rules.health.match.any') },
            { value: 'all', label: t('rules.health.match.all') },
          ]}
        />
        <button type="button" className="button" onClick={() => onChange(undefined)}>
          {t('rules.health.removeLevel')}
        </button>
      </div>

      {value.conditions.map((condition, index) => {
        const unit = unitOf(condition)
        return (
          <div key={index} className="health-condition">
            <Select
              label={t('rules.metric')}
              value={condition.metric}
              onChange={(metric) =>
                setCondition(index, {
                  metric: metric as HealthMetric,
                  ...(canBeRelative(metric as HealthMetric) ? {} : { relative: false }),
                })
              }
              options={metrics.map((metric) => ({ value: metric, label: t(`rules.health.metric.${metric}`) }))}
            />
            <Select
              label={t('rules.comparator')}
              value={condition.comparator}
              onChange={(comparator) => setCondition(index, { comparator: comparator as '>' | '<' })}
              options={[
                { value: '>', label: t('rules.comparator.above') },
                { value: '<', label: t('rules.comparator.below') },
              ]}
            />
            <label className="health-threshold">
              <input
                type="number"
                step="any"
                min="0"
                aria-label={t('rules.health.threshold', { unit: unit.label })}
                value={Number(unit.toShown(condition.threshold).toPrecision(6))}
                onChange={(event) => setCondition(index, { threshold: unit.toStored(Number(event.target.value)) })}
              />
              <span className="admin-faint">{unit.label}</span>
            </label>
            {canBeRelative(condition.metric) && (
              <label className="admin-check">
                <input
                  type="checkbox"
                  checked={condition.relative === true}
                  onChange={(event) =>
                    // Switching how the number is read resets it to a sensible
                    // value in the new unit rather than reinterpreting 500ms as
                    // 500 times.
                    setCondition(index, event.target.checked ? { relative: true, threshold: 3 } : { relative: false, threshold: 0 })
                  }
                />
                {t('rules.health.relative')}
              </label>
            )}
            <button
              type="button"
              className="button"
              aria-label={t('rules.health.removeCondition')}
              disabled={value.conditions.length === 1}
              onClick={() => onChange({ ...value, conditions: value.conditions.filter((_, i) => i !== index) })}
            >
              ×
            </button>
          </div>
        )
      })}

      {value.conditions.length < MAX_CONDITIONS && (
        <button
          type="button"
          className="button"
          onClick={() =>
            onChange({ ...value, conditions: [...value.conditions, { metric: 'latency_p95', comparator: '>', threshold: 3, relative: true }] })
          }
        >
          {t('rules.health.addCondition')}
        </button>
      )}
    </fieldset>
  )
}

/** One level in words, for the rule table. */
/** A threshold as the form shows it: four significant digits, the reader's
 *  decimal mark (`0,5%` in uz/ru, not `0.5%`). */
export function formatAmount(shown: number): string {
  const amount = Number(shown.toPrecision(4))
  const digits = Math.min((String(amount).split('.')[1] ?? '').length, 4)
  return formatDecimal(amount, digits)
}

export function describeCriteria(
  t: (key: string, params?: Record<string, string | number>) => string,
  criteria: HealthCriteria,
): string {
  const parts = criteria.conditions.map((condition) => {
    const unit = unitOf(condition)
    return `${t(`rules.health.metric.${condition.metric}`)} ${condition.comparator} ${formatAmount(unit.toShown(condition.threshold))}${unit.label}`
  })
  return parts.join(criteria.match === 'all' ? ` ${t('rules.health.and')} ` : ` ${t('rules.health.or')} `)
}
