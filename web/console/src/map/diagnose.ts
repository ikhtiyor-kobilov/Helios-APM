/*
 * What is wrong with this node, and what to do about it.
 *
 * The map could already show that something was red. What it could not do was
 * say why, and "why" is the whole of the distance between a picture of a system
 * and a tool somebody can use on their first day. A person who has been here a
 * year looks at a red node, glances at its dependencies, spots that its p99
 * moved when the database's did, and knows. A person who has not is looking at
 * a red circle.
 *
 * So the rules that person applies are written down. Every one of them is
 * arithmetic over numbers that are already on the screen — the node's own
 * rollup, the window before it, the edges either side, the endpoints
 * underneath — and every one of them produces two sentences: what was measured,
 * and what to do next. Nothing here is a model, nothing is learned, and nothing
 * is guessed: a finding names the numbers it was derived from so a reader can
 * disagree with it.
 *
 * The API has its own answer to the same question — /services/{name}/explain
 * and /services/{name}/playbook, which read change events, anomaly history and
 * a rule catalogue this cannot see. That answer is better when it exists. This
 * is what the panel says while that request is in flight, when it 403s, and
 * when the investigator is not configured on this instance — which is to say,
 * this is the floor, not the ceiling.
 */

import type { OperationSummary, ServiceDetail, TopologyEdge, TopologyNode } from '../lib/api'
import type { Health } from '../lib/health'
import { HEALTH_RANK, healthOf } from '../lib/health'
import { formatCount, formatDurationNs, formatPercent, formatRate } from '../lib/format'

/** A phrase and the values it interpolates, so the sentence itself lives in the
 *  catalogue and this file holds only the reasoning. */
export interface Phrase {
  key: string
  params?: Record<string, string | number>
}

export interface Finding {
  /** Stable across polls, so a list of findings does not reshuffle under a
   *  cursor when one of them changes by a percentage point. */
  id: string
  severity: Health
  /** What was measured. */
  problem: Phrase
  /** What to do about it, in the order somebody would actually do it. */
  solution: Phrase
  /** The numbers behind the claim, already formatted. A finding a reader
   *  cannot check is a finding they have to take on faith. */
  evidence: string[]
  /** Which page answers the next question, as a route and a catalogue key for
   *  its label. Undefined when the answer is on this page already. */
  link?: { to: string; labelKey: string; service?: string }
}

export interface DiagnosisInput {
  node: TopologyNode
  /** Edges where this node is the callee, and where it is the caller. */
  inbound: TopologyEdge[]
  outbound: TopologyEdge[]
  /** The service page's own answer, when it has arrived. Absent is normal:
   *  the map draws before it does. */
  detail?: ServiceDetail
  /** Deploys and rollbacks counted on this node inside the window. */
  deploys?: number
}

/*
 * The thresholds.
 *
 * Stated here rather than scattered through the rules, and deliberately the
 * same numbers the health colours already use where there is an equivalent:
 * a node the map drew as "warn" must not produce a finding that calls it fine.
 */
export const DIAGNOSIS = {
  /** A latency rise worth mentioning, as a fraction of what it was. */
  latencyRise: 0.5,
  /** An error-rate rise worth mentioning, in fractions — 0.01 is one point. */
  errorRise: 0.01,
  /** Share of a service's own p99 that a dependency has to account for before
   *  "it is waiting on something else" is the honest description. */
  dependencyShare: 0.5,
  /** A timeout rate above this is a budget disagreement rather than noise. */
  timeoutRate: 0.01,
  /** How much worse than its service an endpoint has to be before it is worth
   *  naming as the one doing the failing. */
  endpointFactor: 3,
  /** Below this many calls a percentage is arithmetic on noise. Every rule
   *  that divides checks it first. */
  minCalls: 20,
} as const

/**
 * Everything wrong with one node, worst first.
 *
 * Deterministic and ordered: severity, then the size of the deviation. Two
 * polls of an unchanged window produce the same list in the same order, which
 * is what lets somebody read it while it refreshes underneath them.
 */
export function diagnose(input: DiagnosisInput): Finding[] {
  const findings: Finding[] = [
    ...failingNow(input),
    ...gotWorse(input),
    ...waitingOnSomething(input),
    ...callersGivingUp(input),
    ...oneBadEndpoint(input),
    ...deployedThenBroke(input),
  ]

  return findings.sort(
    (a, b) => HEALTH_RANK[b.severity] - HEALTH_RANK[a.severity] || a.id.localeCompare(b.id),
  )
}

/** The node is failing, whatever it was doing before. */
function failingNow({ node }: DiagnosisInput): Finding[] {
  const health = healthOf(node)
  if (health === 'ok' || health === 'idle') return []
  if (node.calls < DIAGNOSIS.minCalls) return []

  const isService = node.kind === 'service'
  return [
    {
      id: 'failing',
      severity: health,
      problem: {
        key: isService ? 'map.finding.failing' : 'map.finding.failing.infra',
        params: {
          name: node.name,
          rate: formatPercent(node.error_rate),
          errors: formatCount(node.errors),
          calls: formatCount(node.calls),
        },
      },
      solution: {
        key: isService ? 'map.finding.failing.fix' : 'map.finding.failing.infra.fix',
        params: { name: node.name },
      },
      evidence: [
        `${formatCount(node.errors)} / ${formatCount(node.calls)}`,
        formatRate(node.calls_per_sec),
      ],
      link: isService
        ? { to: '/traces', labelKey: 'map.finding.link.traces', service: node.name }
        : undefined,
    },
  ]
}

/** It is worse than it was, which is a different fact from it being bad. */
function gotWorse({ node }: DiagnosisInput): Finding[] {
  const was = node.previous
  // Nothing to compare against is not "unchanged". A node first seen in this
  // window has no history, and inventing one would be the map making something
  // up about a service on its first day.
  if (!was || was.calls < DIAGNOSIS.minCalls || node.calls < DIAGNOSIS.minCalls) return []

  const out: Finding[] = []

  const errorRise = node.error_rate - was.error_rate
  if (errorRise >= DIAGNOSIS.errorRise) {
    out.push({
      id: 'errors-rose',
      severity: errorRise >= 0.05 ? 'critical' : 'error',
      problem: {
        key: 'map.finding.errorsRose',
        params: {
          name: node.name,
          now: formatPercent(node.error_rate),
          before: formatPercent(was.error_rate),
          points: (errorRise * 100).toFixed(errorRise < 0.1 ? 1 : 0),
        },
      },
      solution: { key: 'map.finding.errorsRose.fix', params: { name: node.name } },
      evidence: [`${formatPercent(was.error_rate)} → ${formatPercent(node.error_rate)}`],
      link: { to: '/changes', labelKey: 'map.finding.link.changes', service: node.name },
    })
  }

  const p99 = node.latency.p99_ns
  const before = was.latency.p99_ns
  if (before > 0 && p99 > before) {
    const ratio = (p99 - before) / before
    if (ratio >= DIAGNOSIS.latencyRise) {
      out.push({
        id: 'slower',
        severity: ratio >= 2 ? 'error' : 'warn',
        problem: {
          key: 'map.finding.slower',
          params: {
            name: node.name,
            now: formatDurationNs(p99),
            before: formatDurationNs(before),
            factor: (p99 / before).toFixed(1),
          },
        },
        solution: { key: 'map.finding.slower.fix', params: { name: node.name } },
        evidence: [`p99 ${formatDurationNs(before)} → ${formatDurationNs(p99)}`],
        link: { to: '/traces', labelKey: 'map.finding.link.slowTraces', service: node.name },
      })
    }
  }

  return out
}

/*
 * Most of this node's time is somebody else's time.
 *
 * The single most useful thing a map knows and a service page does not: a
 * service at a 900ms p99 with an 800ms database call underneath it is not a
 * slow service, and tuning its code is an afternoon spent on the wrong thing.
 */
function waitingOnSomething({ node, outbound }: DiagnosisInput): Finding[] {
  const own = node.latency.p99_ns
  if (own <= 0 || node.kind !== 'service') return []

  const worst = [...outbound]
    .filter((edge) => edge.calls >= DIAGNOSIS.minCalls)
    .sort((a, b) => b.latency.p99_ns - a.latency.p99_ns)[0]
  if (!worst) return []

  const share = worst.latency.p99_ns / own
  if (share < DIAGNOSIS.dependencyShare) return []

  return [
    {
      id: `waiting:${worst.server}`,
      // Not an error on its own: a service that spends its time in its
      // database is the normal shape of a service. It becomes a finding
      // because it changes where to look, not because it is a fault.
      severity: share >= 0.8 && own > 500e6 ? 'warn' : 'ok',
      problem: {
        key: connectionKey(worst.connection_type, 'map.finding.waiting'),
        params: {
          name: node.name,
          peer: worst.server,
          share: formatPercent(Math.min(share, 1)),
          peerLatency: formatDurationNs(worst.latency.p99_ns),
          own: formatDurationNs(own),
        },
      },
      solution: {
        key: connectionKey(worst.connection_type, 'map.finding.waiting.fix'),
        params: { peer: worst.server, name: node.name },
      },
      evidence: [
        `${node.name} p99 ${formatDurationNs(own)}`,
        `→ ${worst.server} p99 ${formatDurationNs(worst.latency.p99_ns)}`,
        formatCount(worst.calls),
      ],
    },
  ]
}

/** Callers are giving up before this node answers. */
function callersGivingUp({ node, inbound }: DiagnosisInput): Finding[] {
  const worst = [...inbound]
    .filter((edge) => edge.calls >= DIAGNOSIS.minCalls && edge.timeout_rate > DIAGNOSIS.timeoutRate)
    .sort((a, b) => b.timeout_rate - a.timeout_rate)[0]
  if (!worst) return []

  return [
    {
      id: `timeouts:${worst.client}`,
      severity: worst.timeout_rate >= 0.05 ? 'critical' : 'error',
      problem: {
        key: 'map.finding.timeouts',
        params: {
          caller: worst.client,
          name: node.name,
          rate: formatPercent(worst.timeout_rate),
          latency: formatDurationNs(node.latency.p99_ns),
        },
      },
      solution: {
        key: 'map.finding.timeouts.fix',
        params: { caller: worst.client, name: node.name, latency: formatDurationNs(node.latency.p99_ns) },
      },
      evidence: [
        `${worst.client} → ${node.name}`,
        `${formatPercent(worst.timeout_rate)} ${formatCount(worst.calls)}`,
      ],
      link: { to: '/traces', labelKey: 'map.finding.link.traces', service: node.name },
    },
  ]
}

/*
 * One endpoint is doing most of the failing.
 *
 * A service at 4% errors is almost never 4% broken. It is one endpoint that is
 * entirely broken while the rest are fine, and the difference decides whether
 * the next step is a rollback or a line of code.
 */
function oneBadEndpoint({ node, detail }: DiagnosisInput): Finding[] {
  const operations = detail?.operations ?? []
  if (node.errors === 0 || operations.length < 2) return []

  const worst = worstEndpoint(operations, node.error_rate)
  if (!worst) return []

  return [
    {
      id: `endpoint:${worst.name}`,
      severity: healthOf(worst),
      problem: {
        key: 'map.finding.endpoint',
        params: {
          endpoint: worst.name,
          name: node.name,
          endpointRate: formatPercent(worst.error_rate),
          serviceRate: formatPercent(node.error_rate),
        },
      },
      solution: { key: 'map.finding.endpoint.fix', params: { endpoint: worst.name } },
      evidence: [
        worst.name,
        `${formatPercent(worst.error_rate)} ${formatCount(worst.calls)}`,
        formatDurationNs(worst.latency.p99_ns),
      ],
      link: { to: '/traces', labelKey: 'map.finding.link.traces', service: node.name },
    },
  ]
}

/** The busiest endpoint whose error rate is far above the service's own. */
function worstEndpoint(operations: OperationSummary[], serviceRate: number): OperationSummary | undefined {
  return [...operations]
    .filter(
      (op) =>
        op.calls >= DIAGNOSIS.minCalls &&
        op.errors > 0 &&
        op.error_rate >= Math.max(serviceRate * DIAGNOSIS.endpointFactor, 0.01),
    )
    .sort((a, b) => b.errors - a.errors)[0]
}

/** It was deployed inside the window, and it is not well. */
function deployedThenBroke({ node, deploys }: DiagnosisInput): Finding[] {
  if (!deploys) return []
  const health = healthOf(node)
  if (health === 'ok' || health === 'idle') return []

  return [
    {
      id: 'deployed',
      severity: 'warn',
      problem: {
        key: 'map.finding.deployed',
        params: { name: node.name, count: deploys },
      },
      solution: { key: 'map.finding.deployed.fix', params: { name: node.name } },
      evidence: [`${deploys}`],
      link: { to: '/changes', labelKey: 'map.finding.link.changes', service: node.name },
    },
  ]
}

/*
 * The same finding reads differently depending on what the far end is: waiting
 * on a database is a query, waiting on a queue is a consumer, waiting on an
 * HTTP service is that service's problem. One key per connection type, falling
 * back to the generic one for a connection nobody classified.
 */
const CONNECTION_SUFFIX: Record<string, string> = {
  db: '.db',
  messaging: '.queue',
}

function connectionKey(connectionType: string, base: string): string {
  return `${base}${CONNECTION_SUFFIX[connectionType] ?? ''}`
}
