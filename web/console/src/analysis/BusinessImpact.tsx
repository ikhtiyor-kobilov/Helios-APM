import { getBusiness } from '../lib/api'
import type { BusinessImpact as Impact } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { useI18n, useT } from '../i18n/I18nProvider'
import { Panel } from '../ui/primitives'
import { formatCount, formatPercent } from '../lib/format'
import './analysis.css'

/*
 * The same requests, counted in customers and money.
 *
 * An error rate is an engineer's number. "212 customers could not pay, and the
 * orders they tried to place were worth $18,400" is the one the rest of the
 * company acts on, and it is already in the telemetry whenever the application
 * puts who and how much on its spans. Nothing is inferred: without those
 * attributes this renders nothing at all rather than a row of zeros.
 */

/** Money in the console's language, not the host's. */
function money(value: number, currency: string | undefined, locale: string): string {
  if (currency) {
    try {
      return new Intl.NumberFormat(locale, { style: 'currency', currency, maximumFractionDigits: 0 }).format(value)
    } catch {
      /* an unknown currency code falls through to a plain number */
    }
  }
  return new Intl.NumberFormat(locale, { maximumFractionDigits: 0 }).format(value)
}

function hasData(b: Impact | undefined): b is Impact {
  return Boolean(b && (b.users > 0 || b.value_ok !== 0 || b.value_failed !== 0))
}

/** The service page's panel: the window's customers and money, and the
 *  operations that carried them. */
export function BusinessPanel({ service, refreshMs }: { service: string; refreshMs: number }) {
  const t = useT()
  const { locale } = useI18n()
  const resolveWindow = useWindowResolver()
  const loaded = useResource(
    (signal) => getBusiness(service, { ...resolveWindow() }, signal),
    [resolveWindow, service],
    refreshMs,
  )
  const report = loaded.data?.report
  if (!report || !hasData(report.total)) return null
  const total = report.total

  return (
    <Panel title={t('business.title')} subtitle={t('business.hint')}>
      <p className="business-summary">
        <ImpactSentence impact={total} />
      </p>
      {report.operations.length > 0 && (
        <div className="table-scroll">
          <table className="releases-table business-table">
            <caption className="sr-only">{t('business.title')}</caption>
            <thead>
              <tr>
                <th scope="col">{t('business.column.operation')}</th>
                <th scope="col">{t('business.column.customers')}</th>
                <th scope="col">{t('business.column.failedFor')}</th>
                <th scope="col">{t('business.column.value')}</th>
                <th scope="col">{t('business.column.lost')}</th>
              </tr>
            </thead>
            <tbody>
              {report.operations.map((op) => (
                <tr key={op.name}>
                  <th scope="row">{op.name}</th>
                  <td>{formatCount(op.users)}</td>
                  <td className={op.users_failed > 0 ? 'cell-bad' : undefined}>{formatCount(op.users_failed)}</td>
                  <td>{money(op.value_ok, op.currency, locale)}</td>
                  <td className={op.value_failed > 0 ? 'cell-bad' : undefined}>
                    {money(op.value_failed, op.currency, locale)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </Panel>
  )
}

/** One line for an incident: who it touched and what it cost, over the
 *  incident's own window. */
export function ImpactLine({ service, from, to, env }: { service: string; from: string; to: string; env?: string }) {
  const t = useT()
  const loaded = useResource(
    (signal) => getBusiness(service, { from, to, ...(env ? { env } : {}) }, signal),
    [service, from, to, env],
  )
  const total = loaded.data?.report.total
  if (!hasData(total)) return null
  return (
    <Panel title={t('business.incident.title')}>
      <p className="business-summary">
        <ImpactSentence impact={total} />
      </p>
    </Panel>
  )
}

/** The impact as one or two sentences, for a card that has its own layout. */
export function ImpactSentence({ impact }: { impact: Impact }) {
  const t = useT()
  const { locale } = useI18n()
  const parts: string[] = []
  if (impact.users > 0) {
    parts.push(
      t('business.customers', {
        failed: formatCount(impact.users_failed),
        total: formatCount(impact.users),
        share: formatPercent(impact.users ? impact.users_failed / impact.users : 0),
      }),
    )
  }
  if (impact.value_ok !== 0 || impact.value_failed !== 0) {
    parts.push(
      t('business.money', {
        lost: money(impact.value_failed, impact.currency, locale),
        ok: money(impact.value_ok, impact.currency, locale),
      }),
    )
  }
  return <>{parts.join(' ')}</>
}
