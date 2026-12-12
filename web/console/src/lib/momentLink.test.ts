import { describe, expect, it } from 'vitest'

import { momentLink } from './momentLink'
import { absoluteRange, rangeById } from './timeRange'

describe('momentLink', () => {
  const now = new Date('2026-12-12T10:15:30.400Z')

  it('pins a relative window to the instants it covers now, keeping the rest of the address', () => {
    const link = new URL(momentLink('http://h:8081/services/orders?range=15m&env=prod&refresh=10s&tab=ops', rangeById('15m'), now))
    expect(link.pathname).toBe('/services/orders')
    expect(link.searchParams.get('range')).toBe('abs')
    expect(link.searchParams.get('from')).toBe('2026-12-12T10:00:30.000Z')
    expect(link.searchParams.get('to')).toBe('2026-12-12T10:15:30.000Z')
    expect(link.searchParams.get('env')).toBe('prod')
    expect(link.searchParams.get('tab')).toBe('ops')
    expect(link.searchParams.has('refresh')).toBe(false)
  })

  it('leaves an absolute window as it is', () => {
    const range = absoluteRange('2026-12-01T02:10:00Z', '2026-12-01T02:40:00Z')!
    const link = new URL(momentLink('http://h/traces?range=abs&from=x&to=y', range, now))
    expect(link.searchParams.get('from')).toBe('2026-12-01T02:10:00.000Z')
    expect(link.searchParams.get('to')).toBe('2026-12-01T02:40:00.000Z')
  })
})
