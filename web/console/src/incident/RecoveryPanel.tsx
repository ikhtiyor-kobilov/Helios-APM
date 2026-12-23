import { getIncidentRecovery } from '../lib/api'
import type { IncidentRecovery } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useT } from '../i18n/I18nProvider'
import { formatClock, formatDurationNs, formatPercent } from '../lib/format'
import { Panel } from '../ui/primitives'

/*
 * Whether the fix worked, measured rather than declared.
 *
 * Shown once somebody (or the alert) has called the incident over. Nothing is
 * shown for one that names no service: there is nothing to measure, and a
 * panel saying so would be one more thing to read.
 */
export function RecoveryPanel({ incidentID, fixedAt }: { incidentID: number; fixedAt: string }) {
  const t = useT()
  const recovery = useResource<IncidentRecovery>(
    (signal) => getIncidentRecovery(incidentID, signal),
    [incidentID, fixedAt],
    60_000,
  )
  const data = recovery.data
  if (!data || data.state === 'open' || data.state === 'unscoped') return null

  const span = (window?: { from: string; to: string }) =>
    window ? `${formatClock(window.from)} – ${formatClock(window.to)}` : ''
  const worse = data.state === 'not_recovered' ? (data.operations ?? []).filter((op) => op.verdict === 'regressed') : []

  return (
    <Panel title={t('incident.recovery')}>
      <p className={`recovery recovery-${data.state}`} role="status">
        {t(`incident.recovery.${data.state}`, { at: data.ready_at ? formatClock(data.ready_at) : '' })}
      </p>
      {worse.length > 0 && (
        <table className="recovery-table">
          <thead>
            <tr>
              <th scope="col">{t('incident.recovery.request')}</th>
              <th scope="col">{t('incident.recovery.errors')}</th>
              <th scope="col">{t('incident.recovery.p95')}</th>
            </tr>
          </thead>
          <tbody>
            {worse.map((op) => (
              <tr key={op.name}>
                <th scope="row">{op.name}</th>
                <td className="num">
                  {formatPercent(op.base?.error_rate ?? 0)} → {formatPercent(op.target?.error_rate ?? 0)}
                </td>
                <td className="num">
                  {formatDurationNs(op.base?.latency.p95_ns ?? 0)} → {formatDurationNs(op.target?.latency.p95_ns ?? 0)}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      )}
      {data.before && data.after && (
        <p className="incident-note">
          {t('incident.recovery.windows', { before: span(data.before), after: span(data.after) })}
        </p>
      )}
    </Panel>
  )
}
