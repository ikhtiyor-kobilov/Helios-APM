import { useCallback, useEffect, useMemo, useState } from 'react'
import { useLocation, useSearchParams } from 'react-router'

import { getTopology } from '../lib/api'
import type { Topology } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useQueryState, useWindowResolver } from '../state/query'
import { buildModel } from '../map/scene'
import type { ColorMode } from '../map/scene'
import { applyFilters } from '../map/filters'
import { ServiceMapCanvas } from '../map/ServiceMapCanvas'
import type { NodeMark } from '../map/ServiceMapCanvas'
import { MapDetail } from '../map/MapDetail'
import { useOverlays } from '../map/useOverlays'
import { MapRoster } from '../map/MapRoster'
import { Select } from '../ui/Select'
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

  /* The filters live in the URL next to the window and the selection, for the
     same reason the selection does: "payment's neighbourhood, last hour,
     coloured by what changed" should be one link rather than a set of
     instructions. */
  const query = params.get('q') ?? ''
  const unhealthyOnly = params.get('unhealthy') === '1'
  const colorMode: ColorMode = params.get('colour') === 'change' ? 'change' : 'health'

  const setParam = useCallback(
    (key: string, value: string) => {
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (value) next.set(key, value)
          else next.delete(key)
          return next
        },
        { replace: true },
      )
    },
    [setParams],
  )

  const topology = useResource<Topology>(
    (signal) => getTopology(resolveWindow(), signal),
    [range.id, env],
    refresh.ms,
  )

  const selectedName = params.get('service')

  const visible = useMemo(
    () =>
      topology.data
        ? applyFilters(topology.data, { query, unhealthyOnly, keep: selectedName })
        : null,
    [topology.data, query, unhealthyOnly, selectedName],
  )

  // Rebuilt only when the set of nodes and edges actually changes: a poll that
  // returns the same graph with new numbers must not restart the simulation
  // and throw the layout away. A filter does change the set, and relaying out
  // what is left is the point of applying one.
  const shape = useMemo(() => {
    if (!visible) return ''
    const nodes = visible.nodes.map((n) => n.name).sort()
    const edges = visible.edges.map((e) => `${e.client}>${e.server}`).sort()
    return `${nodes.join(',')}|${edges.join(',')}`
  }, [visible])

  const model = useMemo(
    () => (visible ? buildModel(visible, colorMode) : null),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [shape],
  )

  // The numbers do change on every poll, and so does the colour when the mode
  // is switched, so refresh the view models in place rather than relaying out.
  useEffect(() => {
    if (!model || !visible) return
    const fresh = buildModel(visible, colorMode)
    for (const [name, view] of fresh.nodes) {
      const existing = model.nodes.get(name)
      if (existing) {
        existing.node = view.node
        existing.health = view.health
        existing.color = view.color
        existing.radius = view.radius
      }
    }
    model.edges = visible.edges
  }, [model, visible, colorMode])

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

  const selected = selectedName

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
            title={query || unhealthyOnly ? t('map.filter.none') : t('map.empty.title')}
            hint={query || unhealthyOnly ? t('map.roster.hint') : t('map.empty.hint')}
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

        <div className="map-overlay map-filters">
          <input
            type="search"
            value={query}
            placeholder={t('map.filter.search')}
            aria-label={t('map.filter.search')}
            onChange={(event) => setParam('q', event.target.value)}
          />
          <label className="map-filter-check">
            <input
              type="checkbox"
              checked={unhealthyOnly}
              onChange={(event) => setParam('unhealthy', event.target.checked ? '1' : '')}
            />
            {t('map.filter.unhealthy')}
          </label>
          <Select
            label={t('map.filter.colour')}
            value={colorMode}
            onChange={(value) => setParam('colour', value === 'change' ? 'change' : '')}
            options={[
              { value: 'health', label: t('map.filter.colour.health') },
              { value: 'change', label: t('map.filter.colour.change') },
            ]}
          />
          {topology.data && model && model.order.length !== topology.data.nodes.length && (
            <span className="map-hint">
              {t('map.filter.hidden', { shown: model.order.length, total: topology.data.nodes.length })}
            </span>
          )}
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
        {/* Only when nothing is selected: "which of these should I be looking
            at" is the question the panel is otherwise not answering. */}
        {!detail && model && <MapRoster model={model} overlays={overlays} onSelect={select} />}
      </aside>
    </div>
  )
}
