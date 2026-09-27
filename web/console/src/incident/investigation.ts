/*
 * The reading order of an investigation, and the arithmetic behind the view.
 *
 * Everything here is pure. The engine already decided what is true; this
 * decides only what is shown, in what order, and what a focus or a cursor
 * leaves out — which are exactly the decisions worth a test.
 */

import type {
  CausalEdge,
  CausalGraph,
  Investigation,
  SignalEvent,
  Topology,
} from '../lib/api'

export type SectionID =
  | 'root-cause'
  | 'why'
  | 'first-bad-event'
  | 'evidence'
  | 'statements'
  | 'causal-chain'
  | 'blast-radius'
  | 'timeline'
  | 'deployments'
  | 'code'
  | 'traces'
  | 'actions'
  | 'autopsy'

export interface Section {
  id: SectionID
  /** A catalogue key. The table of contents is the first thing read on this
   *  page, and a label baked in here is built at import time, before a locale
   *  has been resolved. */
  labelKey: string
}

/*
 * The order is the order the question is asked in during an outage: what
 * broke, why we say so, when it started, what backs it, how it spread, how
 * wide it is, what happened when, what changed, which traces show it, what to
 * do, and only then the write-up. It is fixed and not sorted by confidence: a
 * page whose sections move between two loads cannot be read twice the same
 * way, and an operator learns a fixed page in one incident.
 */
const ORDER: Section[] = [
  { id: 'root-cause', labelKey: 'inv.section.rootCause' },
  { id: 'why', labelKey: 'inv.section.why' },
  { id: 'first-bad-event', labelKey: 'inv.section.firstBad' },
  { id: 'evidence', labelKey: 'inv.section.evidence' },
  { id: 'statements', labelKey: 'inv.section.statements' },
  { id: 'causal-chain', labelKey: 'inv.section.chain' },
  { id: 'blast-radius', labelKey: 'inv.section.blast' },
  { id: 'timeline', labelKey: 'inv.section.timeline' },
  { id: 'deployments', labelKey: 'inv.section.deployments' },
  { id: 'code', labelKey: 'inv.section.code' },
  { id: 'traces', labelKey: 'inv.section.traces' },
  { id: 'actions', labelKey: 'inv.section.actions' },
  { id: 'autopsy', labelKey: 'inv.section.autopsy' },
]

/** The sections this investigation can actually fill, in the fixed order.
 *
 *  A section with nothing behind it is dropped rather than rendered empty: an
 *  "Evidence" heading over the words "no evidence" reads as a failure of the
 *  engine, when it usually means the window held no deploys or no traces. */
export function sectionsFor(investigation: Investigation | null): Section[] {
  if (!investigation) return []

  const has: Record<SectionID, boolean> = {
    'root-cause': investigation.root_cause != null || (investigation.candidates ?? []).length > 0,
    why: (investigation.explanation?.reasons ?? []).length > 0 || Boolean(investigation.explanation?.summary),
    'first-bad-event': investigation.first_bad_event != null,
    evidence: (investigation.root_cause?.evidence ?? []).length > 0,
    statements: (investigation.statements ?? []).length > 0,
    'causal-chain': (investigation.causal_graph?.edges ?? []).length > 0,
    'blast-radius': investigation.blast_radius?.service_count > 0,
    timeline: (investigation.timeline ?? []).length > 0,
    deployments: (investigation.deployments ?? []).length > 0,
    traces: (investigation.trace_samples ?? []).length > 0,
    actions: (investigation.playbooks ?? []).length > 0,
    // The code panel loads separately — it is measured against the source
    // index rather than read out of the stored investigation — so this cannot
    // know whether it will have anything. It is offered whenever there is an
    // investigation, and the panel itself tells apart its three empty states:
    // no repository connected, no telemetry store, and nothing in the window
    // carrying code attributes. Each has a different fix, and hiding the
    // section would hide all three.
    code: true,
    // The autopsy is generated on demand from what is already here, so it is
    // offered whenever there is an investigation at all.
    autopsy: true,
  }

  return ORDER.filter((section) => has[section.id])
}

export interface ChainStep {
  eventID: string
  label: string
  event: SignalEvent | null
  /** The edge that got here from the previous step. The first step has none. */
  edge: CausalEdge | null
}

/** The chain from the root cause to the symptom, as steps a reader can follow.
 *
 *  The engine sends the chain as event IDs with labels beside them; the events
 *  and the edges are resolved here so each step can carry the relationship
 *  that produced it — "caused" and "correlated with" are the difference
 *  between an explanation and a coincidence, and a chain that hides which is
 *  which is worse than no chain. */
export function chainSteps(graph: CausalGraph | null | undefined): ChainStep[] {
  const ids = graph?.chain ?? []
  if (!graph || ids.length === 0) return []

  const labels = graph.chain_labels ?? []
  const events = new Map((graph.events ?? []).map((event) => [event.id, event]))
  const edges = graph.edges ?? []

  return ids.map((id, index) => ({
    eventID: id,
    label: labels[index] ?? events.get(id)?.message ?? id,
    event: events.get(id) ?? null,
    edge:
      index === 0
        ? null
        : edges.find((edge) => edge.source_event === ids[index - 1] && edge.target_event === id) ??
          null,
  }))
}

/** The services focus mode keeps on the map.
 *
 *  The blast radius plus every candidate, not the blast radius alone: the
 *  point of focusing is to see the cause beside what it broke, and a candidate
 *  that is not yet touching anything — the database nobody calls directly — is
 *  exactly the node that would be dropped by a symptom-only filter. */
export function focusServices(investigation: Investigation | null): string[] {
  if (!investigation) return []

  const names = new Set<string>()
  for (const name of investigation.blast_radius?.services ?? []) if (name) names.add(name)
  for (const candidate of investigation.candidates ?? []) {
    const name = candidate.service || candidate.component
    if (name) names.add(name)
  }
  const root = investigation.root_cause
  if (root) names.add(root.service || root.component)

  return [...names].sort()
}

/** Narrows a topology to the focused nodes.
 *
 *  An edge survives only when both of its ends do. Keeping a half-edge would
 *  draw a call to a node that is not on the map, which reads as a service that
 *  vanished rather than as one that was filtered out. */
export function focusTopology(topology: Topology, focus: readonly string[]): Topology {
  const allow = new Set(focus)
  if (allow.size === 0) return topology

  return {
    ...topology,
    nodes: topology.nodes.filter((node) => allow.has(node.name)),
    edges: topology.edges.filter((edge) => allow.has(edge.client) && allow.has(edge.server)),
  }
}

/*
 * The time machine.
 *
 * Fixed offsets around the incident's own start rather than a free date
 * picker: during an outage the questions are "what did it look like five
 * minutes before" and "what did it look like fifteen minutes in", and typing a
 * timestamp is how those questions get abandoned. Zero is the incident itself.
 */
export const TIME_OFFSETS: readonly number[] = [-30, -15, -5, 0, 15, 30]

/** The cursor: the incident's start moved by an offset in minutes. */
export function cursorAt(start: string, offsetMinutes: number): string {
  const at = Date.parse(start)
  if (!Number.isFinite(at)) return start
  return new Date(at + offsetMinutes * 60_000).toISOString()
}

/** The window the cursor asks about: the span *before* the cursor, never
 *  after. The reader is asking what the system looked like at that moment, and
 *  data from after it is not evidence for that. */
export function windowAround(cursor: string, spanMinutes = 15): { from: string; to: string } {
  const at = Date.parse(cursor)
  const to = Number.isFinite(at) ? at : Date.now()
  return { from: new Date(to - spanMinutes * 60_000).toISOString(), to: new Date(to).toISOString() }
}

/** Splits the timeline at the cursor. Events after it are kept rather than
 *  dropped — they are what the incident became — but they are the part the
 *  view dims, because at the cursor's moment nobody could see them yet. */
export function splitAtCursor(
  events: readonly SignalEvent[] | null,
  cursor: string | null,
): { before: SignalEvent[]; after: SignalEvent[] } {
  const all = [...(events ?? [])].sort(
    (a, b) => Date.parse(a.timestamp) - Date.parse(b.timestamp),
  )
  if (!cursor) return { before: all, after: [] }

  const at = Date.parse(cursor)
  if (!Number.isFinite(at)) return { before: all, after: [] }

  return {
    before: all.filter((event) => Date.parse(event.timestamp) <= at),
    after: all.filter((event) => Date.parse(event.timestamp) > at),
  }
}

/** How stale the analysis is, in seconds, against a clock the caller passes so
 *  a test is not at the mercy of the machine's. */
export function ageOf(investigation: Investigation | null, now: Date = new Date()): number {
  if (!investigation?.computed_at) return 0
  const at = Date.parse(investigation.computed_at)
  if (!Number.isFinite(at)) return 0
  return Math.max(0, (now.getTime() - at) / 1000)
}
