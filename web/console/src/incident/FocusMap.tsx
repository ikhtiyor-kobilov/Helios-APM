import { useMemo, useState } from 'react'
import { Link } from 'react-router'

import { getTopology } from '../lib/api'
import type { TimeRangeJSON, Topology } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { buildModel } from '../map/scene'
import { ServiceMapCanvas } from '../map/ServiceMapCanvas'
import { EmptyState, ErrorState, Spinner } from '../ui/primitives'
import { focusTopology } from './investigation'
import '../routes/map.css'
import { useT } from '../i18n/I18nProvider'

/*
 * Focus mode: the service map with everything the incident is not touching
 * taken off it.
 *
 * It is the same WebGL component the map page uses, given a narrower topology.
 * Reimplementing the drawing here would mean two renderers to keep in step,
 * and the second one would be the one nobody notices has drifted. Filtering
 * the data instead means focus mode is a set of names and nothing else.
 */

export interface FocusMapProps {
  range: TimeRangeJSON
  env?: string
  /** The services to keep. Empty means the whole graph, which is what the map
   *  page shows anyway. */
  focus: readonly string[]
  /** Drawn at full strength; everything else is context. */
  cause?: string
}

export function FocusMap({ range, env, focus, cause }: FocusMapProps) {
  const t = useT()
  const [selected, setSelected] = useState<string | null>(cause ?? null)

  const topology = useResource<Topology>(
    (signal) => getTopology({ from: range.from, to: range.to, ...(env ? { env } : {}) }, signal),
    [range.from, range.to, env],
  )

  // The filter and the layout are rebuilt only when the graph's shape moves.
  // The incident's window does not move on a timer, so in practice this is
  // built once and then panned.
  const focused = useMemo(
    () => (topology.data ? focusTopology(topology.data, focus) : null),
    [topology.data, focus],
  )
  const shape = useMemo(
    () =>
      focused
        ? `${focused.nodes.map((node) => node.name).sort().join(',')}|${focused.edges
            .map((edge) => `${edge.client}>${edge.server}`)
            .sort()
            .join(',')}`
        : '',
    [focused],
  )
  const model = useMemo(
    () => (focused ? buildModel(focused) : null),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [shape],
  )

  if (topology.loading) return <Spinner label={t('focusMap.loading')} />
  if (topology.error) return <ErrorState error={topology.error} onRetry={topology.reload} />
  if (!model || model.order.length === 0) {
    return (
      <EmptyState
        title={t('focusMap.empty.title')}
        hint={t('focusMap.empty.hint')}
      />
    )
  }

  return (
    <div className="focus-map">
      <div className="map-stage focus-map-stage">
        <ServiceMapCanvas model={model} selected={selected} onSelect={setSelected} />
      </div>
      <p className="focus-map-note">
        {model.order.length} of {topology.data?.nodes.length ?? 0} services — the blast radius and
        every candidate.{' '}
        {selected && (
          <Link to={`/services/${encodeURIComponent(selected)}`}>Open {selected}</Link>
        )}
      </p>
    </div>
  )
}
