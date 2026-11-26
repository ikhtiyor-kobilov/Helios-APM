import { getMetricNames, queryMetric } from '../lib/api'
import { metricChart } from '../charts/buckets'
import type { MetricLine, MetricResult } from '../lib/api'
import { useResource } from '../hooks/useResource'
import { useWindowResolver } from '../state/query'
import { useT } from '../i18n/I18nProvider'
import { TimeSeriesChart } from '../charts/TimeSeriesChart'
import { EmptyState, ErrorState, Panel, Spinner } from '../ui/primitives'
import { formatMetricValue } from '../routes/Metrics'
import { perSecondUnit } from '../lib/format'

/*
 * One node's runtime over time: the AppDynamics node dashboard.
 *
 * The instances table says this pod's heap peaked at 96%; this says whether it
 * climbed all afternoon (a leak) or spiked with the traffic (a burst), which
 * is the next question and a different fix.
 *
 * Each chart lists the names the runtimes send for that one thing, newest
 * semantic convention first, and draws the first this service reports. A
 * runtime that sends none of them gets no chart rather than an empty one: a
 * Node process has no class loader, and a blank "classes" box says nothing.
 *
 * Multi-series metrics are split by their own attribute (memory pool, thread
 * state). Summing them is not something the query can do safely: it averages
 * the points in a bucket, and the average of six pools is not the heap.
 */

interface Candidate {
  name: string
  groupBy?: string
}

interface ChartSpec {
  key: string
  candidates: Candidate[]
}

/* Keys, not labels: built at import time, before a locale is resolved. */
const CHARTS: ChartSpec[] = [
  {
    key: 'node.chart.cpu',
    candidates: [
      { name: 'jvm.cpu.recent_utilization' },
      { name: 'process.runtime.jvm.cpu.utilization' },
      { name: 'process.cpu.utilization', groupBy: 'state' },
    ],
  },
  {
    key: 'node.chart.eventLoop',
    candidates: [{ name: 'nodejs.eventloop.time', groupBy: 'nodejs.eventloop.state' }],
  },
  {
    key: 'node.chart.heap',
    candidates: [
      { name: 'jvm.memory.used', groupBy: 'jvm.memory.pool.name' },
      { name: 'process.runtime.jvm.memory.usage', groupBy: 'pool' },
      { name: 'v8js.memory.heap.used', groupBy: 'v8js.heap.space.name' },
      { name: 'go.memory.used', groupBy: 'go.memory.type' },
      { name: 'process.runtime.go.mem.heap_alloc' },
      { name: 'dotnet.process.memory.working_set' },
    ],
  },
  {
    key: 'node.chart.memory',
    /* Not container.memory.usage.total: docker_stats points carry no instance,
       so the service would list it and this node's chart would draw empty. */
    candidates: [{ name: 'process.memory.usage' }],
  },
  {
    key: 'node.chart.gc',
    candidates: [
      { name: 'jvm.gc.duration', groupBy: 'jvm.gc.name' },
      { name: 'process.runtime.jvm.gc.duration', groupBy: 'gc' },
      { name: 'v8js.gc.duration', groupBy: 'v8js.gc.type' },
      { name: 'dotnet.gc.pause.time' },
      { name: 'process.runtime.go.gc.pause_total_ns' },
    ],
  },
  {
    key: 'node.chart.threads',
    candidates: [
      { name: 'jvm.thread.count', groupBy: 'jvm.thread.state' },
      { name: 'process.runtime.jvm.threads.count' },
      { name: 'go.goroutine.count' },
      { name: 'process.runtime.go.goroutines' },
      { name: 'dotnet.thread_pool.thread.count' },
      { name: 'process.thread.count' },
    ],
  },
  {
    key: 'node.chart.classes',
    candidates: [{ name: 'jvm.class.count' }, { name: 'process.runtime.jvm.classes.current_loaded' }],
  },
  {
    key: 'node.chart.connections',
    candidates: [
      {
        name: 'db.client.connection.count',
        groupBy: 'db.client.connection.state',
      },
      { name: 'db.client.connections.usage', groupBy: 'state' },
    ],
  },
]

const LINE_COLORS = ['var(--plasma-500)', 'var(--solar-500)', 'var(--ok)', 'var(--warn)', 'var(--error)', 'var(--plasma-300)']

/** The first candidate of each chart that the service reports, or nothing. */
export function pickCharts(reported: readonly string[]): { key: string; metric: Candidate }[] {
  const have = new Set(reported)
  return CHARTS.flatMap((chart) => {
    const metric = chart.candidates.find((c) => have.has(c.name))
    return metric ? [{ key: chart.key, metric }] : []
  })
}

/**
 * The lines worth drawing: a pool that held nothing all window is noise beside
 * the one that filled. When every line is flat zero they all stay — "no GC at
 * all" is an answer, not an absence.
 */
export function drawnLines(result: MetricResult): MetricLine[] {
  const lines = (result.lines ?? []).filter((l) => (l.points ?? []).length > 0)
  const moving = lines.filter((l) => (l.points ?? []).some((p) => p.value !== 0))
  return moving.length > 0 ? moving : lines
}

interface Props {
  service: string
  instance: string
  refreshMs: number
}

export function NodeRuntime({ service, instance, refreshMs }: Props) {
  const t = useT()
  const resolveWindow = useWindowResolver()

  const loaded = useResource(
    async (signal) => {
      const { names } = await getMetricNames({ service, limit: 1000 }, signal)
      const charts = pickCharts(names ?? [])
      return Promise.all(
        charts.map(async ({ key, metric }) => ({
          key,
          result: await queryMetric(
            {
              ...resolveWindow(),
              name: metric.name,
              service,
              instance,
              ...(metric.groupBy ? { group_by: metric.groupBy } : {}),
              // V8 alone reports eleven heap spaces, half of them always empty.
              max_series: 12,
            },
            signal,
          ),
        })),
      )
    },
    [resolveWindow, service, instance],
    refreshMs,
  )

  const charts = (loaded.data ?? []).filter(({ result }) => drawnLines(result).length > 0)

  return (
    <Panel title={t('node.title', { instance })} subtitle={t('node.hint')}>
      {loaded.error ? (
        <ErrorState error={loaded.error} onRetry={loaded.reload} />
      ) : !loaded.data ? (
        <Spinner label={t('node.loading')} />
      ) : charts.length === 0 ? (
        <EmptyState title={t('node.none')} hint={t('node.none.hint')} />
      ) : (
        <div className="node-charts">
          {charts.map(({ key, result }) => (
            <NodeChart key={key} title={t(key)} result={result} />
          ))}
        </div>
      )}
    </Panel>
  )
}

function NodeChart({ title, result }: { title: string; result: MetricResult }) {
  const lines = drawnLines(result)
  // The window's grid, each line by its own times: a pool that appeared late
  // is not shifted onto the first buckets.
  const { timestamps, values } = metricChart({ ...result, lines })
  // A counter comes back as a per-second rate: GC seconds per second is the
  // share of wall time spent collecting, and the axis has to say "/s".
  const perSecond = result.aggregation === 'rate' ? perSecondUnit() : ''

  return (
    <figure className="node-chart">
      <figcaption>
        <span>{title}</span> <span className="cell-sub">{result.name}</span>
      </figcaption>
      <TimeSeriesChart
        label={title}
        timestamps={timestamps}
        format={(value) => formatMetricValue(value, result.unit, result.name) + perSecond}
        height={160}
        series={lines.map((line, index) => {
          const label =
            Object.values(line.labels ?? {})
              .filter(Boolean)
              .join(' · ') || result.name
          return {
            id: label,
            label,
            values: values[index] ?? [],
            color: LINE_COLORS[index % LINE_COLORS.length] ?? 'var(--plasma-500)',
          }
        })}
      />
    </figure>
  )
}
