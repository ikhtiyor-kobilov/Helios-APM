import { createContext, useContext } from 'react'
import type { ReactNode } from 'react'

import type { TopologyEdge, TopologyNode } from '../lib/api'
import type { Health } from '../lib/health'
import { changeHealthOf } from '../map/filters'
import { edgeHealth, nodeHealth } from './text'

/*
 * What the map's colours mean.
 *
 * By default a colour is health now. Through the change lens it is how much
 * worse each tier and each line got against the window of equal width just
 * before: the question an incident starts with is not "what is red" — a
 * service that has run at 3% errors for a month is red every day — but "what
 * is different". Both painters and the labels read the colour from here, so
 * they cannot disagree about which question the map is answering.
 */

export type MapLensName = 'health' | 'change'

interface MapLens {
  name: MapLensName
  node: (node: TopologyNode) => Health
  edge: (edge: TopologyEdge) => Health
}

const HEALTH: MapLens = { name: 'health', node: nodeHealth, edge: edgeHealth }

const CHANGE: MapLens = {
  name: 'change',
  // Idle traffic has nothing to compare; a line or tier with calls but no
  // earlier window is new, which is idle too — it is not "unchanged".
  node: (node) => (node.calls > 0 ? changeHealthOf(node) : 'idle'),
  edge: (edge) => (edge.calls > 0 ? changeHealthOf(edge) : 'idle'),
}

const LensContext = createContext<MapLens>(HEALTH)

export function MapLensProvider({ lens, children }: { lens: MapLensName; children: ReactNode }) {
  return <LensContext.Provider value={lens === 'change' ? CHANGE : HEALTH}>{children}</LensContext.Provider>
}

export function useMapLens(): MapLens {
  return useContext(LensContext)
}
