import { describe, expect, it } from 'vitest'

import { mapKeyAction } from './keys'

const order = ['edge-gateway', 'checkout', 'payment']

describe('the map’s keyboard', () => {
  it('starts at the first node from no selection, in either direction', () => {
    expect(mapKeyAction('ArrowRight', order, null)).toEqual({ kind: 'select', name: 'edge-gateway' })
    expect(mapKeyAction('ArrowLeft', order, null)).toEqual({ kind: 'select', name: 'payment' })
  })

  it('steps along the order the API gave', () => {
    expect(mapKeyAction('ArrowDown', order, 'edge-gateway')).toEqual({
      kind: 'select',
      name: 'checkout',
    })
    expect(mapKeyAction('ArrowUp', order, 'checkout')).toEqual({
      kind: 'select',
      name: 'edge-gateway',
    })
  })

  it('wraps at both ends rather than stopping at an arbitrary one', () => {
    expect(mapKeyAction('ArrowRight', order, 'payment')).toEqual({
      kind: 'select',
      name: 'edge-gateway',
    })
    expect(mapKeyAction('ArrowLeft', order, 'edge-gateway')).toEqual({
      kind: 'select',
      name: 'payment',
    })
  })

  it('jumps to either end', () => {
    expect(mapKeyAction('Home', order, 'checkout')).toEqual({ kind: 'select', name: 'edge-gateway' })
    expect(mapKeyAction('End', order, 'checkout')).toEqual({ kind: 'select', name: 'payment' })
  })

  it('lets go on Escape, and does nothing when there is nothing to let go of', () => {
    expect(mapKeyAction('Escape', order, 'checkout')).toEqual({ kind: 'clear' })
    expect(mapKeyAction('Escape', order, null)).toBeNull()
  })

  it('offers the Fit button’s job to the keyboard too', () => {
    // A keyboard selection moves the camera onto the node, so getting back to
    // the whole graph cannot be a button only a mouse can reach.
    expect(mapKeyAction('f', order, 'checkout')).toEqual({ kind: 'fit' })
  })

  it('ignores everything else, and an empty graph', () => {
    expect(mapKeyAction('a', order, null)).toBeNull()
    expect(mapKeyAction('Enter', order, 'checkout')).toBeNull()
    expect(mapKeyAction('ArrowRight', [], null)).toBeNull()
  })
})
