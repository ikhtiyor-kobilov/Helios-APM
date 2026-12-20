import { describe, expect, it } from 'vitest'

import { appInitials } from './AppSwitch'

describe('appInitials', () => {
  it('takes two letters, skipping what is not one, one from each end of a name with words', () => {
    expect(appInitials('bugshop')).toBe('BU')
    expect(appInitials('bugshop-java')).toBe('BJ')
    expect(appInitials('my-shop')).toBe('MS')
    expect(appInitials('ödeme')).toBe('ÖD')
    expect(appInitials('--')).toBe('··')
  })
})
