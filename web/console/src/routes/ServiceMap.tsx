import { useCallback, useEffect, useMemo, useState } from 'react'
import { useLocation, useSearchParams } from 'react-router'

import { getTopology } from '../lib/api'
import type { Topology } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { buildModel } from '../map/scene'
import { ServiceMapCanvas } from '../map/ServiceMapCanvas'
import type { NodeMark } from '../map/ServiceMapCanvas'
import { MapDetail } from '../map/MapDetail'
import { useOverlays } from '../map/useOverlays'
import { EmptyState, ErrorState, Spinner } from '../ui/primitives'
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

  const overlays = useOverlays(refresh.ms)

  // The canvas is handed marks, not overlays: it draws a ring and a triangle,
  // and giving it the alert list would make it a second place that has to
  // agree with the console about what an alert is.
  const marks = useMemo(() => {
    const out = new Map<string, NodeMark>()
    for (const [service, overlay] of overlays) {
      if (!overlay.severity && overlay.deploys === 0) continue
      out.set(service, { severity: overlay.severity, deployed: overlay.deploys > 0 })
    }
    return out
  }, [overlays])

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
            marks={marks}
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
          <span className="legend-note">{t('map.legend.marks')}</span>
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
        <MapDetail
          detail={detail}
          inbound={inbound}
          outbound={outbound}
          onSelect={select}
          search={search}
          refreshMs={refresh.ms}
          overlay={selected ? overlays.get(selected) : undefined}
          nodes={model?.order.length ?? 0}
          edges={model?.edges.length ?? 0}
        />
      </aside>
    </div>
  )
}
