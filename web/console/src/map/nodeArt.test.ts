import { describe, expect, it } from 'vitest'

import { nodeDetail, withAlpha } from './nodeArt'

/*
 * The parts of the card drawing that are arithmetic rather than pixels. What
 * the card looks like is a judgement; what survives a zoom is a rule, and a
 * rule can be wrong in a way a test catches.
 */

describe('nodeDetail', () => {
  it('drops the numbers before the name, and the name before the node', () => {
    expect(nodeDetail(200, false)).toBe('full')
    expect(nodeDetail(80, false)).toBe('compact')
    expect(nodeDetail(20, false)).toBe('dot')
  })

  it('keeps everything on the node somebody chose, at any zoom', () => {
    // A selection that becomes an anonymous dot is a selection nobody can
    // read, and zooming out to see the graph is exactly when it happens.
    expect(nodeDetail(12, true)).toBe('full')
  })
})

describe('withAlpha', () => {
  it('turns an accent into a fill', () => {
    expect(withAlpha('#5b9bd5', 0.14)).toBe('rgba(91, 155, 213, 0.14)')
    expect(withAlpha('#abc', 1)).toBe('rgba(170, 187, 204, 1)')
  })

  it('hands back anything it cannot parse rather than drawing in black', () => {
    expect(withAlpha('var(--fg-muted)', 0.2)).toBe('var(--fg-muted)')
  })
})
