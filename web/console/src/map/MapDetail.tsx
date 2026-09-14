import { Link } from 'react-router'

import type { TopologyEdge } from '../lib/api'
import type { MapNode } from './scene'
import type { ServiceOverlay } from './overlays'
import { Delta } from '../ui/Delta'
import { HealthBadge, Pill } from '../ui/primitives'
import { MapOperations } from './MapOperations'
import { MapOverlayPanel } from './MapOverlayPanel'
import { MapTrend } from './MapTrend'
import { formatCount, formatDurationNs, formatPercent, formatRate, formatRelative } from '../lib/format'
import { useT } from '../i18n/I18nProvider'

/*
 * Everything known about one node, in the order it gets asked about.
 *
 * How is it → what changed → what it looks like over the window → which of its
 * endpoints is the problem → who it talks to. The panel used to stop at the
 * first of those, which meant the rest was a trip to the service page and
 * back, taken during an incident, one node at a time.
 */

interface Props {
  detail: MapNode | undefined
  inbound: TopologyEdge[]
  outbound: TopologyEdge[]
  onSelect: (name: string) => void
  /** The console's window and environment, carried into every link so a
   *  followed link asks about the same minutes the map is showing. */
  search: string
  refreshMs: number
  nodes: number
  edges: number
  /** What is firing, nearly spent or freshly deployed on this node. Undefined
   *  when none of the three applies, or when the requests behind them failed —
   *  the map is drawn either way. */
  overlay: ServiceOverlay | undefined
}

export function MapDetail({ detail, inbound, outbound, onSelect, search, refreshMs, nodes, edges, overlay }: Props) {
  const t = useT()

  if (!detail) {
    return (
      <div className="map-detail-empty">
        <p className="map-detail-title">{t('map.detail.empty')}</p>
        <p>
          {t('map.detail.hint')} {t('map.detail.size', { nodes, edges })}
        </p>
      </div>
    )
  }

  const node = detail.node
  const was = node.previous
  const isService = node.kind === 'service'

  return (
    <>
      <header className="map-detail-head">
        <h2 className="map-detail-name">
          {/* Infrastructure is only known through the calls made to it: there
              is no service page behind a Postgres node. */}
          {isService ? (
            <Link to={{ pathname: `/services/${encodeURIComponent(node.name)}`, search }}>{node.name}</Link>
          ) : (
            node.name
          )}
        </h2>
        <div className="map-detail-tags">
          <HealthBadge health={detail.health} />
          <Pill>{node.kind}</Pill>
          {(node.environments ?? []).map((name) => (
            <Pill key={name}>{name}</Pill>
          ))}
        </div>
        {/* Versions, apart from the environments: two of them at once is a
            rollout in progress, and that is the first thing to know about a
            service that just started failing. */}
        {(node.versions ?? []).length > 0 && (
          <div className="map-detail-tags" aria-label={t('map.detail.versions')}>
            {(node.versions ?? []).map((version) => (
              <Pill key={version} title={t('map.detail.versions')}>
                {version}
              </Pill>
            ))}
          </div>
        )}
      </header>

      <dl className="map-detail-grid">
        <Metric label={t('metric.calls')} value={formatCount(node.calls)}>
          <Delta now={node.calls} before={was?.calls} unit="ratio" polarity="neutral" metric={t('metric.calls')} />
        </Metric>
        <Metric label={t('metric.rate')} value={formatRate(node.calls_per_sec)}>
          <Delta
            now={node.calls_per_sec}
            before={was?.calls_per_sec}
            unit="ratio"
            polarity="neutral"
            metric={t('metric.rate')}
          />
        </Metric>
        <Metric label={t('metric.errors')} value={formatPercent(node.error_rate)} bad={node.errors > 0}>
          {/* Points, not a ratio: 1% to 4% is three points, and calling it
              "+300%" is a number nobody can act on. */}
          <Delta
            now={node.error_rate}
            before={was?.error_rate}
            unit="points"
            polarity="up-is-bad"
            metric={t('metric.errors')}
          />
        </Metric>
        {(['p50', 'p95', 'p99'] as const).map((level) => (
          <Metric key={level} label={level} value={formatDurationNs(node.latency[`${level}_ns`])}>
            <Delta
              now={node.latency[`${level}_ns`]}
              before={was?.latency[`${level}_ns`]}
              unit="ratio"
              polarity="up-is-bad"
              metric={level}
            />
          </Metric>
        ))}
      </dl>

      {/* Above the trend: what somebody already knows about this node beats
          what the window shows about it. */}
      <MapOverlayPanel overlay={overlay} search={search} />

      {isService ? (
        <MapTrend service={node.name} refreshMs={refreshMs} />
      ) : (
        <p className="map-detail-seen">{t('map.detail.infra')}</p>
      )}

      <p className="map-detail-seen">{t('map.detail.lastSpan', { when: formatRelative(node.last_seen) })}</p>

      {isService && (
        <>
          <nav className="map-detail-links">
            <Link to={{ pathname: '/traces', search: withService(search, node.name) }}>{t('nav.traces')}</Link>
            <Link to={{ pathname: '/logs', search: withService(search, node.name) }}>{t('nav.logs')}</Link>
            <Link to={{ pathname: '/changes', search: withService(search, node.name) }}>{t('nav.changes')}</Link>
          </nav>
          <MapOperations service={node.name} search={search} refreshMs={refreshMs} />
        </>
      )}

      <EdgeList title={t('service.callers')} edges={inbound} peer={(edge) => edge.client} onSelect={onSelect} />
      <EdgeList title={t('service.dependencies')} edges={outbound} peer={(edge) => edge.server} onSelect={onSelect} />
    </>
  )
}

/** The map's query string with the node's name added, so a followed link lands
 *  on the same window, the same environment and this one service. */
function withService(search: string, name: string): string {
  const params = new URLSearchParams(search)
  params.delete('service')
  params.set('service', name)
  return `?${params.toString()}`
}

function Metric({
  label,
  value,
  bad,
  children,
}: {
  label: string
  value: string
  bad?: boolean
  children?: React.ReactNode
}) {
  return (
    <div className="map-metric">
      <dt>{label}</dt>
      <dd className={bad ? 'num cell-bad' : 'num'}>
        {value}
        {children}
      </dd>
    </div>
  )
}

function EdgeList({
  title,
  edges,
  peer,
  onSelect,
}: {
  title: string
  edges: TopologyEdge[]
  peer: (edge: TopologyEdge) => string
  onSelect: (name: string) => void
}) {
  const t = useT()
  return (
    <section className="map-edges">
      <h3 className="map-edges-title">
        {title} <span className="map-edges-count">{edges.length}</span>
      </h3>
      {edges.length === 0 ? (
        <p className="map-edges-empty">{t('map.edges.none')}</p>
      ) : (
        <ul className="map-edges-list">
          {[...edges]
            .sort((a, b) => b.calls - a.calls)
            .map((edge) => (
              <li key={`${edge.client}->${edge.server}:${edge.connection_type}`}>
                <button type="button" className="map-edge" onClick={() => onSelect(peer(edge))}>
                  <span className="map-edge-name">{peer(edge)}</span>
                  <span className="map-edge-meta num">
                    {formatCount(edge.calls)}
                    <span className={edge.errors > 0 ? 'cell-bad' : 'cell-sub'}>
                      {' '}
                      {formatPercent(edge.error_rate)}
                    </span>
                    {edge.timeout_rate ? (
                      // Shown only when there are any. A "0% timeouts" column
                      // on every edge is noise on the one screen that has to
                      // stay readable during an incident.
                      <span className="cell-bad" title={t('map.timeouts')}>
                        {' '}
                        ⏱ {formatPercent(edge.timeout_rate)}
                      </span>
                    ) : null}
                    <span className="cell-sub"> {formatDurationNs(edge.latency.p99_ns)}</span>
                  </span>
                  <Delta
                    now={edge.error_rate}
                    before={edge.previous?.error_rate}
                    unit="points"
                    polarity="up-is-bad"
                    metric={t('metric.errors')}
                  />
                </button>
              </li>
            ))}
        </ul>
      )}
    </section>
  )
}
