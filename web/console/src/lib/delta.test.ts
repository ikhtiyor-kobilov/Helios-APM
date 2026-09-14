import { describe, expect, it } from 'vitest'

import { changeOf, formatChange, worseness } from './delta'

describe('changeOf', () => {
  it('has nothing to say without a baseline', () => {
    // No previous window is not "was zero": a service that first reported in
    // this window has no history to be worse than.
    expect(changeOf(0.05, undefined)).toBeNull()
  })

  it('reports a ratio against a non-zero baseline', () => {
    const change = changeOf(150, 100)
    expect(change).not.toBeNull()
    expect(change?.ratio).toBeCloseTo(0.5)
    expect(change?.absolute).toBe(50)
  })

  it('calls a rise from nothing new rather than infinite', () => {
    const change = changeOf(10, 0)
    expect(change?.ratio).toBeNull()
    expect(change?.absolute).toBe(10)
  })

  it('is flat inside the noise floor', () => {
    // A 0.4% wobble between two polls is not a change anyone should be shown
    // an arrow for.
    expect(changeOf(100.4, 100)?.direction).toBe('flat')
    expect(changeOf(112, 100)?.direction).toBe('up')
    expect(changeOf(88, 100)?.direction).toBe('down')
  })
})

describe('formatChange', () => {
  it('renders a ratio as a signed percentage', () => {
    expect(formatChange(changeOf(150, 100), 'ratio')).toEqual({ kind: 'value', text: '+50%' })
    expect(formatChange(changeOf(50, 100), 'ratio')).toEqual({ kind: 'value', text: '−50%' })
  })

  it('renders a rate as percentage points', () => {
    // 1% to 4.5% is 3.5 points, not "+350%": a rate compared against a rate
    // multiplies into a number nobody can act on.
    expect(formatChange(changeOf(0.045, 0.01), 'points')).toEqual({ kind: 'value', text: '+3.5 pp' })
  })

  it('leaves the words to the catalogue', () => {
    // Not the strings "new" and "—": this module is used by three translations
    // and must not decide which language they are read in.
    expect(formatChange(null, 'ratio')).toEqual({ kind: 'none' })
    expect(formatChange(changeOf(10, 0), 'ratio')).toEqual({ kind: 'new' })
    expect(formatChange(changeOf(100, 100), 'ratio')).toEqual({ kind: 'flat' })
  })
})

describe('worseness', () => {
  it('knows which way is bad for each metric', () => {
    expect(worseness(changeOf(0.05, 0.01), 'up-is-bad')).toBe('bad')
    expect(worseness(changeOf(0.01, 0.05), 'up-is-bad')).toBe('good')
    // Throughput is not a verdict. A service handling twice the traffic is
    // news, not a fault, and colouring it red would cry wolf on every peak.
    expect(worseness(changeOf(200, 100), 'neutral')).toBe('neutral')
    expect(worseness(null, 'up-is-bad')).toBe('neutral')
  })
})
