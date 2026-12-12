import { describe, expect, it } from 'vitest'

import { appInitials } from './AppSwitch'

describe('appInitials', () => {
  it('takes two letters, skipping what is not one', () => {
    expect(appInitials('bugshop')).toBe('BU')
    expect(appInitials('my-shop')).toBe('MY')
    expect(appInitials('ödeme')).toBe('ÖD')
    expect(appInitials('--')).toBe('··')
  })
})
