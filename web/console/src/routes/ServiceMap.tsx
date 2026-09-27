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
import { MapLegend } from '../map/MapLegend'
import { MapTransactions, isTransactionSort } from '../map/MapTransactions'
import { MapTransactionDetail } from '../map/MapTransactionDetail'
import type { TransactionSort } from '../map/MapTransactions'
import { MapTimeline, isTimelineMetric } from '../map/MapTimeline'
import type { TimelineMetric } from '../map/MapTimeline'
import { SelectField } from '../ui/Field'
import { useT } from '../i18n/I18nProvider'
import { EmptyState, ErrorState, Spinner } from '../ui/primitives'
import './map.css'

/*
 * The service map.
 *
 * Three things are on this screen and they are three views of one window, not
 * three pages that happen to share a route:
 *
 *   the drawing   — what the estate is shaped like, and which part of it is red
 *   the rail      — one node in full: what it is, what is wrong, what to do
 *   the band      — what the system was asked to do, and how the window moved
 *
 * They are kept in step by putting every piece of state that could disagree
 * into the URL — the window, the environment, the selected node, the selected
 * transaction, the filters, the measure the chart is showing — and reading it
 * back in one place. "Payment's neighbourhood, last hour, error rate, and the
 * checkout transaction lit up" is then a link somebody can paste into a
 * channel, which is the first thing anybody does with a screen showing a
 * problem.
 *
 * The band exists because the drawing structurally cannot answer two
 * questions. Every number on a map is an average over the window, so it cannot
 * say *when* — that is the chart. And every number on it is a service's
 * number, so it cannot say whether the thing a customer was trying to do
 * worked — that is the transaction table, which is measured end to end across
 * however many services one request crossed.
 */

export function ServiceMap() {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const { range, env, refresh } = useQueryState()
  const [params, setParams] = useSearchParams()
  const { search } = useLocation()
  const [fitToken, setFitToken] = useState(0)

  /* Every control's state is a query parameter, for the same reason the
     selection is: a screen that cannot be linked to is a screen that gets
     described in prose in a chat window instead. */
  const query = params.get('q') ?? ''
  const unhealthyOnly = params.get('unhealthy') === '1'
  const colorMode: ColorMode = params.get('colour') === 'change' ? 'change' : 'health'
  const selectedName = params.get('service')
  const selectedTx = params.get('tx')
  const txSort: TransactionSort = isTransactionSort(params.get('txsort'))
    ? (params.get('txsort') as TransactionSort)
    : 'busiest'
  const metric: TimelineMetric = isTimelineMetric(params.get('series'))
    ? (params.get('series') as TimelineMetric)
    : 'throughput'

  /* A hover is not a navigation. Lighting a transaction's path while the
     pointer crosses its row must not push a history entry, and must not
     survive the pointer leaving — so this one piece of state is the exception
     to the rule above and stays in React. */
  const [hoveredPath, setHoveredPath] = useState<string[] | null>(null)

  /* The selected transaction's path, which the table hands over when a row is
     clicked. It is not in the URL: it is derived from the trace index and
     would be stale the moment the window moved, so a pasted link recomputes
     it from the table rather than trusting a list somebody copied. */
  const [selectedPath, setSelectedPath] = useState<string[] | null>(null)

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
        existing.shown = view.shown
        existing.color = view.color
        existing.radius = view.radius
        existing.width = view.width
        existing.height = view.height
        existing.tech = view.tech
      }
    }
    model.edges = visible.edges
    model.maxNodeCalls = fresh.maxNodeCalls
  }, [model, visible, colorMode])

  const { byService: overlays, deploys } = useOverlays(refresh.ms)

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

  /* Selecting a transaction selects its entry point too. The two answer
     different halves of the same question — "what was asked for" and "who was
     asked" — and a reader who has clicked a failing checkout should not have
     to then find checkout on the map by hand. */
  const selectTransaction = useCallback(
    (key: string | null, services?: string[]) => {
      setSelectedPath(key ? (services ?? null) : null)
      setParams(
        (previous) => {
          const next = new URLSearchParams(previous)
          if (key) {
            next.set('tx', key)
            const entry = key.split('|')[0]
            if (entry) next.set('service', entry)
          } else {
            next.delete('tx')
          }
          return next
        },
        { replace: true },
      )
    },
    [setParams],
  )

  useEffect(() => setFitToken((token) => token + 1), [shape])

  const detail = selectedName ? model?.nodes.get(selectedName) : undefined
  const inbound = model && selectedName ? model.edges.filter((e) => e.server === selectedName) : []
  const outbound = model && selectedName ? model.edges.filter((e) => e.client === selectedName) : []

  /* Deploy markers on the chart are scoped the way the chart is: one service's
     line gets that service's deploys, and the whole-estate line gets all of
     them. A deploy marker from another service on a single service's chart is
     an invitation to see a cause that is not there. */
  const timelineDeploys = useMemo(
    () => (selectedName ? deploys.filter((change) => change.service === selectedName) : deploys),
    [deploys, selectedName],
  )

  return (
    <div className="map-page">
      {/* The one page without a printed title, because the canvas is the
          title. A screen reader's list of headings still needs it to be a
          page: every other route opens on an h1. */}
      <h1 className="visually-hidden">{t('nav.map')}</h1>
      <div className="map-toolbar">
        <input
          type="search"
          className="map-search"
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
        <SelectField
          label={t('map.filter.colour')}
          value={colorMode}
          onChange={(value) => setParam('colour', value === 'change' ? 'change' : '')}
          options={[
            { value: 'health', label: t('map.filter.colour.health') },
            { value: 'change', label: t('map.filter.colour.change') },
          ]}
        />

        {/* `token`, not `t`: `t` is the translate function in this scope. */}
        <button type="button" className="button" onClick={() => setFitToken((token) => token + 1)}>
          {t('map.fit')}
        </button>
        <MapLegend />

        {topology.data && model && model.order.length !== topology.data.nodes.length && (
          <span className="map-hint">
            {t('map.filter.hidden', { shown: model.order.length, total: topology.data.nodes.length })}
          </span>
        )}
      </div>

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
            selected={selectedName}
            onSelect={select}
            fitToken={fitToken}
            marks={marks}
            /* A hover beats a selection: pointing at a row is a question
               about that row, whatever was chosen before. */
            emphasis={hoveredPath ?? visiblePath(selectedPath, selectedTx, model?.order)}
          />
        )}
      </div>

      <div className="map-band">
        <MapTransactions
          selected={selectedTx}
          onSelect={selectTransaction}
          onHover={setHoveredPath}
          sort={txSort}
          onSort={(next) => setParam('txsort', next === 'busiest' ? '' : next)}
          refreshMs={refresh.ms}
        />
        <MapTimeline
          service={selectedName}
          metric={metric}
          onMetric={(next) => setParam('series', next === 'throughput' ? '' : next)}
          deploys={timelineDeploys}
          refreshMs={refresh.ms}
        />
      </div>

      <aside className="map-detail">
        {/* Above the node panel, because a reader who clicked a failing
            checkout asked about the checkout. The node panel below still
            answers "and what is wrong with the service it enters through",
            which is the next question rather than the one that was asked. */}
        <MapTransactionDetail selected={selectedTx} refreshMs={refresh.ms} />
        <MapDetail
          detail={detail}
          inbound={inbound}
          outbound={outbound}
          onSelect={select}
          search={search}
          refreshMs={refresh.ms}
          overlay={selectedName ? overlays.get(selectedName) : undefined}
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

/*
 * The path a selected transaction takes, as far as this map can draw it.
 *
 * The table knows which services a transaction's traces crossed; the map may
 * be filtered to fewer of them. Intersecting the two rather than passing the
 * list straight through is what stops a selection from dimming the whole graph
 * when the path was filtered off it — an empty intersection means "no path",
 * and no path has to mean "dim nothing".
 *
 * A link pasted into a channel arrives with a transaction in the URL and no
 * path at all, because the path is derived from the trace index and would be
 * a lie by the time anybody opened it. Holding up the entry point alone is the
 * honest version of that, and the table fills in the rest the moment somebody
 * points at the row.
 */
function visiblePath(
  path: string[] | null,
  key: string | null,
  order: readonly string[] | undefined,
): string[] | null {
  if (!key || !order) return null

  const names = path ?? [key.split('|')[0] ?? '']
  const drawn = names.filter((name) => order.includes(name))
  return drawn.length > 0 ? drawn : null
}
