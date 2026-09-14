import { Link } from 'react-router'

import type { ServiceOverlay } from './overlays'
import { formatPercent, formatRelative } from '../lib/format'
import { useI18n } from '../i18n/I18nProvider'

/*
 * The three things about a node that telemetry cannot say: somebody is already
 * being paged about it, its promise is nearly spent, and it was deployed
 * during the window being looked at.
 *
 * The third is the one that closes an investigation. A service that started
 * failing four minutes after a deploy has told you what to do next, and the
 * map is where that coincidence is noticed.
 */

export function MapOverlayPanel({ overlay, search }: { overlay: ServiceOverlay | undefined; search: string }) {
  const { t, tn } = useI18n()

  if (!overlay || (overlay.alerts.length === 0 && !overlay.slo && overlay.deploys === 0)) return null

  const budget = overlay.slo?.budget
  const remaining = budget?.remaining_fraction ?? 0

  return (
    <section className="map-overlay-panel">
      {overlay.alerts.length > 0 && (
        <div className="map-overlay-row">
          <Link className="map-overlay-link" to={{ pathname: '/alerts', search }}>
            <span className={`map-overlay-mark sev-${overlay.severity}`} aria-hidden="true" />
            {t('map.overlay.alerts')}
            <span className="map-edges-count">{overlay.alerts.length}</span>
          </Link>
          <p className="map-overlay-note">{overlay.alerts[0]?.summary}</p>
        </div>
      )}

      {overlay.slo && budget && (
        <div className="map-overlay-row">
          <Link className="map-overlay-link" to={{ pathname: '/slos', search }}>
            {t('map.overlay.budget')}
          </Link>
          <p className={remaining <= 0 ? 'map-overlay-note cell-bad' : 'map-overlay-note'}>
            {remaining >= 0
              ? t('map.overlay.budget.left', {
                  percent: formatPercent(remaining),
                  name: overlay.slo.name,
                })
              : t('map.overlay.budget.spent', {
                  percent: formatPercent(-remaining),
                  name: overlay.slo.name,
                })}
            {/* Only when it is actually burning faster than the objective can
                afford. "1×" on every healthy service is a column of noise. */}
            {budget.current_burn_rate > 1 && (
              <> · {t('map.overlay.burn', { rate: budget.current_burn_rate.toFixed(1) })}</>
            )}
          </p>
        </div>
      )}

      {overlay.deploys > 0 && (
        <div className="map-overlay-row">
          <Link className="map-overlay-link" to={{ pathname: '/changes', search }}>
            ▲ {tn('map.overlay.deploys', overlay.deploys, { count: overlay.deploys })}
          </Link>
          {overlay.lastDeploy && (
            <p className="map-overlay-note">
              {t('map.overlay.deploy.last', {
                when: formatRelative(overlay.lastDeploy.occurred_at),
                version: overlay.lastDeploy.version
                  ? t('map.overlay.deploy.version', { version: overlay.lastDeploy.version })
                  : '',
              })}
            </p>
          )}
        </div>
      )}
    </section>
  )
}
