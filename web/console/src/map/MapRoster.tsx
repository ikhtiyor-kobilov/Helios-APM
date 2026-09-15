import type { MapModel } from './scene'
import type { ServiceOverlay } from './overlays'
import { StatusDot } from '../ui/primitives'
import { Delta } from '../ui/Delta'
import { HEALTH_RANK } from '../lib/health'
import { formatCount, formatPercent } from '../lib/format'
import { useT } from '../i18n/I18nProvider'
import { TechBadge } from './TechBadge'

/*
 * The map, as a list, worst first.
 *
 * Past about fifty nodes, finding the broken one by looking stops working —
 * the colour is there, but it is eight pixels of it somewhere in a field of
 * other circles. This is the same graph sorted by the thing the reader came
 * for, and it fills the panel whenever nothing is selected, which is exactly
 * when "which of these should I be looking at" is the open question.
 */

/** Ten. The panel is a way in, not an inventory; the service list is the
 *  inventory. */
const SHOWN = 10

interface Props {
  model: MapModel
  overlays: Map<string, ServiceOverlay>
  onSelect: (name: string) => void
}

export function MapRoster({ model, overlays, onSelect }: Props) {
  const t = useT()

  const rows = [...model.nodes.values()]
    .sort(
      (a, b) =>
        // An alert outranks the rollup that has not caught up with it yet.
        Number(Boolean(overlays.get(b.node.name)?.severity)) -
          Number(Boolean(overlays.get(a.node.name)?.severity)) ||
        HEALTH_RANK[b.health] - HEALTH_RANK[a.health] ||
        b.node.calls - a.node.calls,
    )
    .slice(0, SHOWN)

  if (rows.length === 0) return null

  return (
    <section className="map-edges">
      <h3 className="map-edges-title">
        {t('map.roster.title')} <span className="map-edges-count">{model.order.length}</span>
      </h3>
      <ul className="map-edges-list">
        {rows.map(({ node, health, tech }) => {
          const overlay = overlays.get(node.name)
          return (
            <li key={node.name}>
              <button type="button" className="map-edge" onClick={() => onSelect(node.name)}>
                <span className="map-edge-name">
                  <StatusDot health={health} />
                  {/* The same silhouette the card on the map carries. A list
                      and a drawing of the same thing must not describe it two
                      different ways. */}
                  <TechBadge tech={tech} size={13} />
                  {node.name}
                  {overlay?.severity && (
                    <span className={`map-overlay-mark sev-${overlay.severity}`} aria-hidden="true" />
                  )}
                  {overlay?.deploys ? <span aria-hidden="true"> ▲</span> : null}
                </span>
                <span className="map-edge-meta num">
                  {formatCount(node.calls)}
                  <span className={node.errors > 0 ? 'cell-bad' : 'cell-sub'}>
                    {' '}
                    {formatPercent(node.error_rate)}
                  </span>
                </span>
                <Delta
                  now={node.error_rate}
                  before={node.previous?.error_rate}
                  unit="points"
                  polarity="up-is-bad"
                  metric={node.name}
                />
              </button>
            </li>
          )
        })}
      </ul>
      <p className="map-edges-empty">{t('map.roster.hint')}</p>
    </section>
  )
}
