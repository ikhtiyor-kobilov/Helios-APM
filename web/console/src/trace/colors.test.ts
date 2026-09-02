import { describe, expect, it } from 'vitest'

import { SERVICE_HUES, SERVICE_OVERFLOW, serviceColors } from './colors'

describe('serviceColors', () => {
  it('assigns the hues in the order the services first appear', () => {
    const colors = serviceColors(['edge-gateway', 'checkout'])

    expect(colors.get('edge-gateway')).toBe(SERVICE_HUES[0])
    expect(colors.get('checkout')).toBe(SERVICE_HUES[1])
  })

  it('gives the neutral to everything past the last hue rather than repeating one', () => {
    const services = ['a', 'b', 'c', 'd', 'e', 'f']

    const colors = serviceColors(services)

    expect(colors.get('e')).toBe(SERVICE_OVERFLOW)
    expect(colors.get('f')).toBe(SERVICE_OVERFLOW)
    expect(new Set([...colors.values()]).size).toBe(SERVICE_HUES.length + 1)
  })
})
