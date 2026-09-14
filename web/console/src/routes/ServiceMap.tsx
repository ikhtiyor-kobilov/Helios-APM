import { useCallback, useEffect, useMemo, useState } from 'react'
import { Link, useLocation, useSearchParams } from 'react-router'

import { getTopology } from '../lib/api'
import type { Topology } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { buildModel } from '../map/scene'
import { ServiceMapCanvas } from '../map/ServiceMapCanvas'
import { EmptyState, ErrorState, HealthBadge, Pill, Spinner } from '../ui/primitives'
import { formatCount, formatDurationNs, formatPercent, formatRate, formatRelative } from '../lib/format'
import { HEALTH_KEY, HEALTH_VAR } from '../lib/health'
import { useT } from '../i18n/I18nProvider'
import type { Health } from '../lib/health'
import './map.css'

/*
 * The service map.
 *
 * The selected node lives in the URL, next to the window and the environment,
 * so "the payment service, last hour, production" is one link rather than a
 * set of instructions.
 */

const LEGEND: Health[] = ['ok', 'warn', 'error', 'critical', 'idle']

export function ServiceMap() {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()
  const [params, setParams] = useSearchParams()
  const { search } = useLocation()
  const [fitToken, setFitToken] = useState(0)

  const topology = useResource<Topology>(
    (signal) => getTopology(resolveWindow(), signal),
    [range.id, env],
    refresh.ms,
  )

  // Rebuilt only when the set of nodes and edges actually changes: a poll that
  // returns the same graph with new numbers must not restart the simulation
  // and throw the layout away.
  const shape = useMemo(() => {
    if (!topology.data) return ''
    const nodes = topology.data.nodes.map((n) => n.name).sort()
    const edges = topology.data.edges.map((e) => `${e.client}>${e.server}`).sort()
    return `${nodes.join(',')}|${edges.join(',')}`
  }, [topology.data])

  const model = useMemo(
    () => (topology.data ? buildModel(topology.data) : null),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [shape],
  )

  // The numbers do change on every poll, so refresh the view models in place.
  useEffect(() => {
    if (!model || !topology.data) return
    const fresh = buildModel(topology.data)
    for (const [name, view] of fresh.nodes) {
      const existing = model.nodes.get(name)
      if (existing) {
        existing.node = view.node
        existing.health = view.health
        existing.color = view.color
        existing.radius = view.radius
      }
    }
    model.edges = topology.data.edges
  }, [model, topology.data])

  const selected = params.get('service')

  const select = useCallback(
    (name: string | null) => {
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (name) next.set('service', name)
          else next.delete('service')
          return next
        },
        { replace: true },
      )
    },
    [setParams],
  )

  useEffect(() => setFitToken((token) => token + 1), [shape])

  const detail = selected ? model?.nodes.get(selected) : undefined
  const inbound = model && selected ? model.edges.filter((e) => e.server === selected) : []
  const outbound = model && selected ? model.edges.filter((e) => e.client === selected) : []

  return (
    <div className="map-page">
      <div className="map-stage">
        {topology.loading ? (
          <Spinner label={t('map.loading')} />
        ) : topology.error ? (
          <ErrorState error={topology.error} onRetry={topology.reload} />
        ) : !model || model.order.length === 0 ? (
          <EmptyState
            title={t('map.empty.title')}
            hint={t('map.empty.hint')}
          />
        ) : (
          <ServiceMapCanvas
            model={model}
            selected={selected}
            onSelect={select}
            fitToken={fitToken}
          />
        )}

        <div className="map-overlay map-legend">
          <span className="map-overlay-title">{t('map.legend.health')}</span>
          {LEGEND.map((health) => (
            <span key={health} className="legend-item">
              <i className="legend-swatch" style={{ background: HEALTH_VAR[health] }} />
              {t(HEALTH_KEY[health])}
            </span>
          ))}
          <span className="legend-note">{t('map.legend.note')}</span>
        </div>

        <div className="map-overlay map-controls">
          {/* `token`, not `t`: `t` is the translate function in this scope now. */}
          <button type="button" className="button" onClick={() => setFitToken((token) => token + 1)}>
            {t('map.fit')}
          </button>
          <span className="map-hint">{t('map.hint')}</span>
        </div>
      </div>

      <aside className="map-detail">
        {!detail ? (
          <div className="map-detail-empty">
            <p className="map-detail-title">{t('map.detail.empty')}</p>
            <p>
              {t('map.detail.hint')}
              {model && (
                <>
                  {' '}
                  {t('map.detail.size', {
                    nodes: model.order.length,
                    edges: model.edges.length,
                  })}
                </>
              )}
            </p>
          </div>
        ) : (
          <>
            <header className="map-detail-head">
              <h2 className="map-detail-name">
                {/* Infrastructure is only known through the calls made to it:
                    there is no service page behind a Postgres node. */}
                {detail.node.kind === 'service' ? (
                  <Link to={{ pathname: `/services/${encodeURIComponent(detail.node.name)}`, search }}>
                    {detail.node.name}
                  </Link>
                ) : (
                  detail.node.name
                )}
              </h2>
              <div className="map-detail-tags">
                <HealthBadge health={detail.health} />
                <Pill>{detail.node.kind}</Pill>
                {(detail.node.environments ?? []).map((name) => (
                  <Pill key={name}>{name}</Pill>
                ))}
              </div>
            </header>

            <dl className="map-detail-grid">
              <Metric label={t('metric.calls')} value={formatCount(detail.node.calls)} />
              <Metric label={t('metric.rate')} value={formatRate(detail.node.calls_per_sec)} />
              <Metric
                label={t('metric.errors')}
                value={formatPercent(detail.node.error_rate)}
                bad={detail.node.errors > 0}
              />
              <Metric label="p50" value={formatDurationNs(detail.node.latency.p50_ns)} />
              <Metric label="p95" value={formatDurationNs(detail.node.latency.p95_ns)} />
              <Metric label="p99" value={formatDurationNs(detail.node.latency.p99_ns)} />
            </dl>

            <p className="map-detail-seen">
              {t('map.detail.lastSpan', { when: formatRelative(detail.node.last_seen) })}
            </p>

            <EdgeList
              title={t('service.callers')}
              edges={inbound}
              peer={(edge) => edge.client}
              onSelect={select}
            />
            <EdgeList
              title={t('service.dependencies')}
              edges={outbound}
              peer={(edge) => edge.server}
              onSelect={select}
            />
          </>
        )}
      </aside>
    </div>
  )
}

function Metric({ label, value, bad }: { label: string; value: string; bad?: boolean }) {
  return (
    <div className="map-metric">
      <dt>{label}</dt>
      <dd className={bad ? 'num cell-bad' : 'num'}>{value}</dd>
    </div>
  )
}

interface EdgeRow {
  client: string
  server: string
  connection_type: string
  calls: number
  errors: number
  error_rate: number
  timeout_rate?: number
  latency: { p99_ns: number }
}

function EdgeList({
  title,
  edges,
  peer,
  onSelect,
}: {
  title: string
  edges: EdgeRow[]
  peer: (edge: EdgeRow) => string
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
                </button>
              </li>
            ))}
        </ul>
      )}
    </section>
  )
}
