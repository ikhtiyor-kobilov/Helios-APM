import { useState } from 'react'
import type { CSSProperties } from 'react'

import { getInstances, getServiceMemory } from '../lib/api'
import type { HeapVerdict, InstanceResources, ServiceInstance } from '../lib/api'
import { Sparkline } from '../charts/Sparkline'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { Delta } from '../ui/Delta'
import { EmptyState, Panel, Spinner } from '../ui/primitives'
import { formatBytes, formatCount, formatDurationNs, formatPercent, formatRelative, formatDecimal } from '../lib/format'
import { HEALTH_VAR, healthOf } from '../lib/health'
import { NodeRuntime } from './NodeRuntime'

/*
 * The processes behind a service.
 *
 * Every other number on this page is the pool's. A pool average is exactly
 * what hides the failure that wastes the most time in practice: nineteen
 * instances answer, the twentieth times out, the service sits at 95%, no
 * endpoint is to blame, and the afternoon goes into traces.
 *
 * Ranked by failures, then by traffic, because a list of forty pods is opened
 * to find the one that is wrong. The version is on the row for the same
 * reason: a half-applied deploy is two versions in one list, and the failing
 * half is usually all of one of them.
 *
 * Beside the RED columns sits what the process's runtime reported: CPU, heap,
 * time in garbage collection and threads. The slow pod's row then says
 * whether it is busy, full or collecting — the next question, answered on the
 * same line. The columns only appear when some instance sends runtime metrics.
 *
 * Picking a row opens that node's runtime over time beneath the table: the
 * peak in the row says "96% heap", the chart says leak or burst.
 */

/** Past these a resource is the likely reason a row is slow. 85% is where
 *  queueing stops being kind; a tenth of wall time in GC is a runtime working
 *  for itself rather than its callers. */
const SATURATED = 0.85
const GC_HEAVY = 0.1

/** A process silent this long before the window's end has stopped: rows are
 *  minute buckets that land a minute or two late, so less would flag live ones. */
const STOPPED_MS = 5 * 60_000

interface Props {
  service: string
  refreshMs: number
  /** The service's server and consumer spans in the same window, from its
   *  summary: an empty list then says which of two facts it is, a quiet
   *  service or spans without service.instance.id. */
  calls?: number
}

export function Instances({ service, refreshMs, calls }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()
  const [picked, setPicked] = useState('')

  const loaded = useResource(
    (signal) => getInstances(service, { ...resolveWindow() }, signal),
    [resolveWindow, service],
    refreshMs,
  )

  // Whether each process's heap floor is climbing: a second read, and allowed
  // to fail — the table is the table without it.
  const memory = useResource(
    (signal) => getServiceMemory(service, { ...resolveWindow() }, signal).catch(() => null),
    [resolveWindow, service],
    refreshMs,
  )
  const heapOf = new Map((memory.data?.instances ?? []).map((verdict) => [verdict.instance, verdict]))

  const instances = loaded.data?.instances ?? []
  const withResources = instances.some((instance) => instance.resources)
  const withHeap = heapOf.size > 0

  const node = instances.find((instance) => instance.id === picked)
  const stoppedBefore = Date.parse(resolveWindow().to) - STOPPED_MS

  return (
    <>
      <Panel title={t('instances.title')} subtitle={t('instances.hint')} flush>
        {loaded.loading && instances.length === 0 ? (
          <Spinner label={t('instances.loading')} />
        ) : instances.length === 0 ? (
          <EmptyState
            title={t('instances.none')}
            hint={
              calls && calls > 0
                ? t('instances.none.unidentified', { calls: formatCount(calls) })
                : calls === 0
                  ? t('instances.none.quiet')
                  : undefined
            }
          />
        ) : (
          <div className="instances-scroll">
            <table className="instances-table">
              <caption className="sr-only">{t('instances.caption', { service })}</caption>
              <thead>
                <tr>
                  <th scope="col">{t('instances.column.instance')}</th>
                  <th scope="col" className="num">
                    {t('instances.column.calls')}
                  </th>
                  <th scope="col" className="num">
                    {t('instances.column.failing')}
                  </th>
                  <th scope="col" className="num">
                    {t('instances.column.p95')}
                  </th>
                  {withResources && (
                    <>
                      <th scope="col" className="num">
                        {t('instances.column.cpu')}
                      </th>
                      <th scope="col" className="num">
                        {t('instances.column.memory')}
                      </th>
                      <th scope="col" className="num">
                        {t('instances.column.gc')}
                      </th>
                      <th scope="col" className="num">
                        {t('instances.column.threads')}
                      </th>
                    </>
                  )}
                  {withHeap && <th scope="col">{t('instances.column.heapTrend')}</th>}
                  <th scope="col" className="num">
                    {t('instances.column.lastSeen')}
                  </th>
                </tr>
              </thead>
              <tbody>
                {instances.map((instance) => (
                  <InstanceRow
                    key={instance.id}
                    instance={instance}
                    withResources={withResources}
                    heap={withHeap ? (heapOf.get(instance.id) ?? null) : undefined}
                    active={instance.id === picked}
                    stopped={Date.parse(instance.last_seen) < stoppedBefore}
                    onPick={() => setPicked(instance.id === picked ? '' : instance.id)}
                  />
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {node ? (
        <NodeRuntime service={service} instance={node.id} refreshMs={refreshMs} />
      ) : (
        instances.length > 0 && <p className="section-hint">{t('instances.pick')}</p>
      )}
    </>
  )
}

interface RowProps {
  instance: ServiceInstance
  withResources: boolean
  /** Undefined: the column is not shown. Null: shown, nothing for this row. */
  heap: HeapVerdict | null | undefined
  active: boolean
  /** Silent since well before the window ended: replaced or gone. */
  stopped: boolean
  onPick: () => void
}

function InstanceRow({ instance, withResources, heap, active, stopped, onPick }: RowProps) {
  const t = useT()
  const health = healthOf(instance)

  return (
    // The button is the keyboard stop; the row takes the pointer's click too.
    <tr className={[active && 'active', stopped && 'instances-stopped'].filter(Boolean).join(' ') || undefined} onClick={onPick}>
      <th scope="row">
        <span className="instances-name">
          <i className="instances-dot" style={{ background: HEALTH_VAR[health] }} aria-hidden="true" />
          <button
            type="button"
            className="instances-pick"
            title={instance.id}
            aria-expanded={active}
            onClick={(e) => {
              e.stopPropagation()
              onPick()
            }}
          >
            {instance.id}
          </button>
          {instance.version && <span className="instances-version">{instance.version}</span>}
          {stopped && <span className="instances-version">{t('instances.stopped')}</span>}
        </span>
      </th>
      <td className="num">{formatCount(instance.calls)}</td>
      <td className={instance.errors > 0 ? 'num cell-bad' : 'num'}>
        {formatPercent(instance.error_rate)}
        <Delta
          now={instance.error_rate}
          before={instance.previous?.error_rate}
          unit="points"
          polarity="up-is-bad"
          metric={t('instances.column.failing')}
        />
      </td>
      <td className="num">
        {formatDurationNs(instance.latency.p95_ns)}
        <Delta
          now={instance.latency.p95_ns}
          before={instance.previous?.latency.p95_ns}
          unit="ratio"
          polarity="up-is-bad"
          metric={t('instances.column.p95')}
        />
      </td>
      {withResources && <ResourceCells resources={instance.resources} />}
      {heap !== undefined && <HeapCell verdict={heap} />}
      <td className="num">{formatRelative(instance.last_seen)}</td>
    </tr>
  )
}

/** The heap's floor over the window, and what it says. The line is the
 *  floors, not the heap: a sawtooth that climbs is what a leak looks like,
 *  and only the floors show the climb without the teeth. */
const VERDICT_TONE: Record<string, string> = {
  leak: 'var(--error)',
  growing: 'var(--warn)',
  stable: 'var(--ok)',
  insufficient: 'var(--idle)',
}

function HeapCell({ verdict }: { verdict: HeapVerdict | null }) {
  const t = useT()
  if (!verdict || verdict.floors.length < 2) return <td className="cell-empty">—</td>
  const tone = VERDICT_TONE[verdict.verdict] ?? 'var(--idle)'
  // What was measured, with its sign: the first and last floor, the change
  // between them, the fitted slope. Where the runtime reports a limit, where
  // the floor stands against it; never the date it "would" get there.
  const first = verdict.floors[0]!.bytes
  const last = verdict.floors[verdict.floors.length - 1]!.bytes
  const signed = (value: number, text: string) => `${value < 0 ? '−' : value > 0 ? '+' : ''}${text}`
  const title = [
    t('instances.leak.title', {
      from: formatBytes(first),
      to: formatBytes(last),
      change: signed(verdict.growth, formatPercent(Math.abs(verdict.growth))),
      slope: signed(verdict.slope_bytes_per_hour, formatBytes(Math.abs(verdict.slope_bytes_per_hour))),
      fit: formatDecimal(verdict.fit, 2),
    }),
    verdict.limit_bytes ? t('instances.leak.limit', { limit: formatBytes(verdict.limit_bytes), share: formatPercent(last / verdict.limit_bytes) }) : '',
  ]
    .filter(Boolean)
    .join(' · ')
  return (
    <td title={title}>
      <span className="instances-heap">
        <Sparkline values={verdict.floors.map((floor) => floor.bytes)} label={title} color={tone} width={80} height={22} />
        <span className="instances-leak" style={{ '--tone': tone } as CSSProperties}>
          {t(`instances.leak.${verdict.verdict}`)}
        </span>
      </span>
    </td>
  )
}

function ResourceCells({ resources: r }: { resources: InstanceResources | undefined }) {
  const t = useT()
  const dash = <td className="num cell-empty">—</td>

  const cpu = r?.cpu_peak
  const heapFraction = r?.heap_used_bytes && r.heap_limit_bytes ? r.heap_used_bytes / r.heap_limit_bytes : undefined

  return (
    <>
      {cpu ? (
        <td
          className={cpu >= SATURATED ? 'num cell-bad' : 'num'}
          title={t('instances.cpu.title', {
            mean: formatPercent(r?.cpu_mean ?? 0),
            peak: formatPercent(cpu),
          })}
        >
          {formatPercent(r?.cpu_mean ?? 0)}
          <span className="instances-peak">{formatPercent(cpu)}</span>
        </td>
      ) : (
        dash
      )}
      {heapFraction !== undefined ? (
        <td
          className={heapFraction >= SATURATED ? 'num cell-bad' : 'num'}
          title={t('instances.heap.title', {
            used: formatBytes(r?.heap_used_bytes ?? 0),
            limit: formatBytes(r?.heap_limit_bytes ?? 0),
          })}
        >
          {formatPercent(heapFraction)}
          <span className="instances-peak">{formatBytes(r?.heap_used_bytes ?? 0)}</span>
        </td>
      ) : r?.memory_bytes ? (
        <td className="num">{formatBytes(r.memory_bytes)}</td>
      ) : (
        dash
      )}
      {r?.gc_share !== undefined ? (
        <td className={r.gc_share >= GC_HEAVY ? 'num cell-bad' : 'num'}>{formatPercent(r.gc_share)}</td>
      ) : (
        dash
      )}
      {r?.threads ? <td className="num">{formatCount(r.threads)}</td> : dash}
    </>
  )
}
