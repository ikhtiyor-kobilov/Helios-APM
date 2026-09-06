import { describe, expect, it } from 'vitest'

import type { FlameRow } from '../lib/api'
import {
  ROOT_FRAME,
  buildFlameTree,
  flatten,
  formatProfileValue,
  shareOf,
  splitFrame,
  topFunctions,
} from './flame'

const rows: FlameRow[] = [
  { stack: ['main.run', 'main.handle', 'db.query'], value: 60 },
  { stack: ['main.run', 'main.handle', 'json.encode'], value: 30 },
  { stack: ['main.run', 'gc.mark'], value: 10 },
]

describe('buildFlameTree', () => {
  it('merges shared prefixes and totals them at the root', () => {
    const tree = buildFlameTree(rows)

    expect(tree.name).toBe(ROOT_FRAME)
    expect(tree.value).toBe(100)
    expect(tree.children).toHaveLength(1)

    const run = tree.children[0]
    expect(run.name).toBe('main.run')
    expect(run.value).toBe(100)
    expect(run.children.map((child) => child.name)).toEqual(['main.handle', 'gc.mark'])
    expect(run.children[0].value).toBe(90)
  })

  it('attributes self time to the leaf and nothing to its callers', () => {
    const tree = buildFlameTree(rows)
    const byName = new Map(flatten(tree).map((node) => [node.name, node]))

    expect(byName.get('db.query')?.self).toBe(60)
    expect(byName.get('main.handle')?.self).toBe(0)
    expect(byName.get('main.handle')?.value).toBe(90)
  })

  it('counts a frame that is both a leaf and a caller in both roles', () => {
    const tree = buildFlameTree([
      { stack: ['main.run', 'main.parse'], value: 40 },
      { stack: ['main.run'], value: 25 },
    ])
    const run = tree.children[0]

    expect(run.value).toBe(65)
    expect(run.self).toBe(25)
  })

  it('lays children out widest first, contiguously inside their parent', () => {
    const tree = buildFlameTree(rows)
    const handle = tree.children[0].children[0]

    expect(handle.children.map((child) => child.name)).toEqual(['db.query', 'json.encode'])
    expect(handle.children[0].start).toBeCloseTo(0)
    expect(handle.children[0].end).toBeCloseTo(0.6)
    expect(handle.children[1].start).toBeCloseTo(0.6)
    expect(handle.children[1].end).toBeCloseTo(0.9)
  })

  it('breaks ties on the name so a refetch cannot reshuffle the picture', () => {
    const tie: FlameRow[] = [
      { stack: ['root', 'zeta'], value: 10 },
      { stack: ['root', 'alpha'], value: 10 },
    ]
    const names = buildFlameTree(tie).children[0].children.map((child) => child.name)
    expect(names).toEqual(['alpha', 'zeta'])
  })

  it('ignores rows that would draw nothing', () => {
    const tree = buildFlameTree([
      { stack: ['main.run'], value: 0 },
      { stack: [], value: 50 },
      { stack: ['main.run'], value: 20 },
    ])
    expect(tree.value).toBe(20)
    expect(tree.children).toHaveLength(1)
  })

  it('survives an empty or absent profile', () => {
    expect(buildFlameTree([]).value).toBe(0)
    expect(buildFlameTree(null).children).toEqual([])
  })
})

describe('topFunctions', () => {
  it('ranks by self time and reports the total beside it', () => {
    const top = topFunctions(rows)

    expect(top[0]).toEqual({ name: 'db.query', self: 60, total: 60 })
    expect(top.find((stat) => stat.name === 'main.run')).toEqual({
      name: 'main.run',
      self: 0,
      total: 100,
    })
  })

  it('counts a recursive frame once per stack', () => {
    // Without the guard, recursion would report more total time than the whole
    // profile contains.
    const top = topFunctions([{ stack: ['walk', 'walk', 'walk'], value: 30 }])

    expect(top).toHaveLength(1)
    expect(top[0]).toEqual({ name: 'walk', self: 30, total: 30 })
  })

  it('honours the limit', () => {
    expect(topFunctions(rows, 2)).toHaveLength(2)
  })
})

describe('shareOf', () => {
  it('is a fraction of the profile total, and zero when there is no total', () => {
    expect(shareOf(25, 100)).toBe(0.25)
    expect(shareOf(25, 0)).toBe(0)
    expect(shareOf(Number.NaN, 100)).toBe(0)
  })
})

describe('splitFrame', () => {
  it('separates the function from the source location the decoder packed in', () => {
    expect(splitFrame('main.handle (/src/main.go:42)')).toEqual({
      name: 'main.handle',
      location: '/src/main.go:42',
    })
  })

  it('leaves an unsymbolised frame alone', () => {
    expect(splitFrame('0x4f1c20')).toEqual({ name: '0x4f1c20', location: '' })
  })
})

describe('formatProfileValue', () => {
  it('reads a CPU profile as time and a heap profile as memory', () => {
    expect(formatProfileValue(1_500_000, 'nanoseconds')).toBe('1.5 ms')
    expect(formatProfileValue(4 * 1024 * 1024, 'bytes')).toBe('4.0 MiB')
    expect(formatProfileValue(512, 'bytes')).toBe('512 B')
  })

  it('leaves a unit it does not understand beside the number', () => {
    // Inventing a conversion would be worse than the raw value: the reader can
    // at least check that against the profiler.
    expect(formatProfileValue(1200, 'goroutines')).toBe('1.2k goroutines')
    expect(formatProfileValue(1200, 'count')).toBe('1.2k')
  })

  it('renders a value that is not a number as an em dash', () => {
    expect(formatProfileValue(Number.NaN, 'bytes')).toBe('—')
  })
})
