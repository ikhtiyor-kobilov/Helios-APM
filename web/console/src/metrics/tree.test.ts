import { describe, expect, it } from 'vitest'

import { allFolders, ancestorsOf, metricTree } from './tree'
import type { MetricFolder } from './tree'

const NAMES = [
  'http.server.request.duration',
  'http.server.active_requests',
  'http.client.request.duration',
  'jvm.memory.used',
  'jvm.memory.committed',
  'jvm.gc.duration',
  'process.cpu.time',
  'up',
]

describe('metricTree', () => {
  it('folds names at their dots, folders first, then metrics', () => {
    const tree = metricTree(NAMES)
    expect(tree.map((n) => n.label)).toEqual(['http', 'jvm', 'process.cpu.time', 'up'])
    const http = tree[0] as MetricFolder
    expect(http.count).toBe(3)
    expect(http.children.map((n) => n.label)).toEqual(['server', 'client.request.duration'])
  })

  it('joins a chain of single folders into one row', () => {
    const [jvm] = metricTree(['jvm.memory.heap.used', 'jvm.memory.heap.committed'])
    expect(jvm).toMatchObject({ kind: 'folder', label: 'jvm.memory.heap', path: 'jvm.memory.heap', count: 2 })
  })

  it('makes a folder with one metric in it that metric', () => {
    expect(metricTree(['process.cpu.time'])).toEqual([{ kind: 'leaf', name: 'process.cpu.time', label: 'process.cpu.time' }])
  })

  it('keeps a name that is also a namespace, inside its own folder', () => {
    const [server] = metricTree(['http.server', 'http.server.duration']) as MetricFolder[]
    expect(server!.label).toBe('http.server')
    expect(server!.children.map((n) => (n.kind === 'leaf' ? n.name : n.path))).toEqual(['http.server', 'http.server.duration'])
    expect(server!.count).toBe(2)
  })

  it('leaves a name without dots at the top', () => {
    expect(metricTree(['up', 'scrape_duration_seconds'])).toEqual([
      { kind: 'leaf', name: 'scrape_duration_seconds', label: 'scrape_duration_seconds' },
      { kind: 'leaf', name: 'up', label: 'up' },
    ])
  })
})

describe('ancestorsOf', () => {
  it('names the folders to open for the metric on screen', () => {
    expect(ancestorsOf(metricTree(NAMES), 'jvm.memory.used')).toEqual(['jvm', 'jvm.memory'])
    expect(ancestorsOf(metricTree(NAMES), 'up')).toEqual([])
    expect(ancestorsOf(metricTree(NAMES), 'missing.metric')).toEqual([])
  })
})

describe('allFolders', () => {
  it('lists every folder, nested ones too', () => {
    expect(allFolders(metricTree(NAMES))).toContain('jvm.memory')
  })
})
