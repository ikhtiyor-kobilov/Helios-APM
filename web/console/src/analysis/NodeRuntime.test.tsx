import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { drawnLines, NodeRuntime, pickCharts } from './NodeRuntime'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * One node's runtime over time. The names are what the labs' Node services
 * really send (read off ClickHouse on 2026-10-26), not invented ones.
 */

const NODE_NAMES = [
  'v8js.memory.heap.used',
  'v8js.gc.duration',
  'nodejs.eventloop.time',
  'db.client.connection.count',
  'http.server.request.duration',
]

function point(at: string, value: number) {
  return { timestamp: at, value }
}

function stub() {
  const calls: URL[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: string) => {
      const url = new URL(input, 'http://x')
      calls.push(url)
      const body = url.pathname.endsWith('/metrics/names')
        ? { names: NODE_NAMES }
        : {
            name: url.searchParams.get('name'),
            unit: 'By',
            kind: 'gauge',
            aggregation: 'avg',
            step_seconds: 60,
            truncated: false,
            lines: [
              {
                labels: { 'v8js.heap.space.name': 'old_space' },
                points: [point('2026-10-26T10:00:00Z', 1e6), point('2026-10-26T10:01:00Z', 2e6)],
              },
            ],
          }
      return {
        ok: true,
        status: 200,
        statusText: '200',
        json: async () => body,
      }
    }) as unknown as typeof fetch,
  )
  return calls
}

afterEach(() => vi.unstubAllGlobals())

describe('pickCharts', () => {
  it('draws only what the runtime sends, newest convention first', () => {
    const charts = pickCharts(['jvm.memory.used', 'process.runtime.jvm.memory.usage', 'jvm.thread.count'])
    expect(charts.map((c) => c.key)).toEqual(['node.chart.heap', 'node.chart.threads'])
    expect(charts[0]?.metric).toEqual({
      name: 'jvm.memory.used',
      groupBy: 'jvm.memory.pool.name',
    })
  })

  it('gives a Node process no class-loader chart', () => {
    const keys = pickCharts(NODE_NAMES).map((c) => c.key)
    expect(keys).toEqual(['node.chart.eventLoop', 'node.chart.heap', 'node.chart.gc', 'node.chart.connections'])
  })
})

describe('drawnLines', () => {
  const line = (pool: string, ...values: number[]) => ({
    labels: { pool },
    points: values.map((v, i) => point(`2026-10-26T10:0${i}:00Z`, v)),
  })
  const result = (...lines: ReturnType<typeof line>[]) =>
    ({ name: 'm', unit: 'By', kind: 'gauge', aggregation: 'avg', step_seconds: 60, truncated: false, lines }) as never

  it('drops a pool that held nothing all window', () => {
    expect(drawnLines(result(line('old', 1, 2), line('shared', 0, 0))).map((l) => l.labels?.pool)).toEqual(['old'])
  })

  it('keeps flat zero when that is all there is', () => {
    expect(drawnLines(result(line('minor', 0, 0), line('major', 0, 0)))).toHaveLength(2)
  })
})

describe('the node runtime panel', () => {
  it('asks for one instance, split by the metric’s own attribute', async () => {
    const calls = stub()
    render(
      <MemoryRouter initialEntries={['/tiers?range=1h']}>
        <I18nProvider initial="en">
          <QueryProvider>
            <NodeRuntime service="notes" instance="1be468c5" refreshMs={0} />
          </QueryProvider>
        </I18nProvider>
      </MemoryRouter>,
    )

    expect((await screen.findAllByText('Heap by pool')).length).toBeGreaterThan(0)
    expect(screen.getAllByText('DB connection pool').length).toBeGreaterThan(0)

    const heap = calls.find((u) => u.searchParams.get('name') === 'v8js.memory.heap.used')
    expect(heap?.searchParams.get('instance')).toBe('1be468c5')
    expect(heap?.searchParams.get('service')).toBe('notes')
    expect(heap?.searchParams.get('group_by')).toBe('v8js.heap.space.name')
  })
})
