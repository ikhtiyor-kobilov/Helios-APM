import { useMemo } from 'react'

import type { BusinessTransaction, TierNodes } from '../lib/api'
import { useT } from '../i18n/I18nProvider'
import { HEALTH_VAR } from '../lib/health'
import type { Health } from '../lib/health'
import { levelOf } from '../transactions/status'

/*
 * The top of a classic APM's application dashboard, beside the flow map: how
 * many business transactions are critical, warning or normal, and how many
 * nodes are. Two counts an operator reads before anything else — "is it one
 * thing or everything" — and both a click away from the lists behind them.
 */

export function AppHealth({
  services,
  tiers,
  transactions,
  onTransactions,
}: {
  /** The services in view; null is the whole estate. */
  services: readonly string[] | null
  tiers: Map<string, TierNodes>
  transactions: readonly BusinessTransaction[]
  onTransactions?: () => void
}) {
  const t = useT()

  const bt = useMemo(() => {
    const scope = services ? new Set(services) : null
    const out = { critical: 0, warning: 0, normal: 0 }
    for (const tx of transactions) {
      if (scope && !scope.has(tx.service)) continue
      const level = levelOf(tx)
      if (level === 'critical') out.critical++
      else if (level === 'warning') out.warning++
      else if (level === 'normal') out.normal++
    }
    return out
  }, [transactions, services])

  const nodes = useMemo(() => {
    const out = { critical: 0, warning: 0, normal: 0 }
    for (const [service, tier] of tiers) {
      if (services && !services.includes(service)) continue
      out.critical += tier.critical + tier.error
      out.warning += tier.warn
      out.normal += tier.ok
    }
    return out
  }, [tiers, services])

  return (
    <div className="app-health">
      <HealthRow title={t('map.dash.bt')} counts={bt} onClick={onTransactions} />
      {/* Only when some instance said who it is: without service.instance.id
          there are no nodes to count, and three zeros would read as "none
          are healthy". */}
      {nodes.critical + nodes.warning + nodes.normal > 0 && <HealthRow title={t('map.dash.nodes')} counts={nodes} />}
    </div>
  )
}

function HealthRow({
  title,
  counts,
  onClick,
}: {
  title: string
  counts: { critical: number; warning: number; normal: number }
  onClick?: () => void
}) {
  const t = useT()
  const total = counts.critical + counts.warning + counts.normal
  const cells: [keyof typeof counts, Health][] = [
    ['critical', 'critical'],
    ['warning', 'warn'],
    ['normal', 'ok'],
  ]
  const body = (
    <>
      <span className="app-health-title">{title}</span>
      <span className="app-health-bar" aria-hidden="true">
        {total === 0 ? (
          <i style={{ flexGrow: 1, background: 'var(--line)' }} />
        ) : (
          cells.map(([key, health]) => (counts[key] > 0 ? <i key={key} style={{ flexGrow: counts[key], background: HEALTH_VAR[health] }} /> : null))
        )}
      </span>
      <span className="app-health-counts">
        {cells.map(([key, health]) => (
          <span key={key}>
            <b className="num" style={{ color: counts[key] > 0 ? HEALTH_VAR[health] : undefined }}>
              {counts[key]}
            </b>
            {t(`map.dash.${key}`)}
          </span>
        ))}
      </span>
    </>
  )
  return onClick ? (
    <button type="button" className="app-health-row" onClick={onClick}>
      {body}
    </button>
  ) : (
    <div className="app-health-row">{body}</div>
  )
}
