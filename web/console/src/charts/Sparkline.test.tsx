import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { Sparkline } from './Sparkline'

describe('Sparkline', () => {
  it('draws one point per value', () => {
    render(<Sparkline values={[1, 4, 2, 8]} label="calls" color="var(--ok)" />)
    const path = screen.getByRole('img', { name: 'calls' }).querySelector('path[data-line]')
    expect(path?.getAttribute('d')?.match(/[ML]/g)).toHaveLength(4)
  })

  it('draws a flat line rather than dividing by a zero range', () => {
    render(<Sparkline values={[3, 3, 3]} label="flat" color="var(--ok)" />)
    const d = screen.getByRole('img', { name: 'flat' }).querySelector('path[data-line]')?.getAttribute('d')
    // Every y the same, and a number rather than NaN: a constant series is the
    // common case on a quiet service, not an edge case.
    expect(d).not.toContain('NaN')
  })

  it('breaks the line where nothing was reported, keeping each value at its own time', () => {
    render(<Sparkline values={[1, 2, null, null, 5]} label="gap" color="var(--ok)" />)
    const d = screen.getByRole('img', { name: 'gap' }).querySelector('path[data-line]')?.getAttribute('d') ?? ''
    // Two runs: 1-2, then 5 starting a new move at the last x.
    expect(d.match(/M/g)).toHaveLength(2)
    expect(d.match(/[ML]/g)).toHaveLength(3)
    expect(d).toMatch(/M132\.0 /)
    expect(d).not.toContain('NaN')
  })

  it('renders nothing it cannot draw', () => {
    const { container } = render(<Sparkline values={[]} label="empty" color="var(--ok)" />)
    expect(container.querySelector('svg')).toBeNull()
  })

  it('is one image to a screen reader, not a list of numbers', () => {
    render(<Sparkline values={[1, 2]} label="p99 over the window" color="var(--warn)" />)
    expect(screen.getByRole('img', { name: 'p99 over the window' })).toBeInTheDocument()
  })
})
