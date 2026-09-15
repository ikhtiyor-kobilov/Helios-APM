import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { MapLegend } from './MapLegend'

describe('the map legend', () => {
  it('is a button until it is asked for', () => {
    render(<MapLegend />)
    expect(screen.getByRole('button', { name: 'Legend' })).toBeInTheDocument()
    expect(screen.queryByRole('note')).not.toBeInTheDocument()
  })

  it('names every colour the map draws with', async () => {
    const user = userEvent.setup()
    render(<MapLegend />)
    await user.click(screen.getByRole('button', { name: 'Legend' }))

    const panel = screen.getByRole('note')
    for (const word of ['Healthy', 'Degraded', 'Failing', 'Critical', 'No traffic']) {
      expect(panel).toHaveTextContent(word)
    }
  })

  /*
   * The things a first-time reader cannot work out from the picture: which
   * silhouette is a database and which is a queue, what the bar along the
   * bottom of a card counts, what the two marks on one mean, and that the
   * canvas can be dragged at all.
   */
  it('says what the shapes and the marks mean, and how to move around', async () => {
    const user = userEvent.setup()
    render(<MapLegend />)
    await user.click(screen.getByRole('button', { name: 'Legend' }))

    const panel = screen.getByRole('note')
    expect(panel).toHaveTextContent(/database/i)
    expect(panel).toHaveTextContent(/queue or broker/i)
    expect(panel).toHaveTextContent(/share of the busiest node/i)
    expect(panel).toHaveTextContent(/ring/i)
    expect(panel).toHaveTextContent(/drag to pan/i)
  })

  it('closes on Escape and gives the focus back', async () => {
    const user = userEvent.setup()
    render(<MapLegend />)
    const trigger = screen.getByRole('button', { name: 'Legend' })
    await user.click(trigger)
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('note')).not.toBeInTheDocument()
    expect(document.activeElement).toBe(trigger)
  })

  /*
   * Escape on this map already means "clear the selection". A popover that
   * lets its own Escape through would close itself and throw away the node
   * underneath it, which is two answers to one keystroke.
   */
  it('does not let its Escape reach the map behind it', async () => {
    const user = userEvent.setup()
    let reachedTheMap = 0
    render(
      <div onKeyDown={() => { reachedTheMap += 1 }}>
        <MapLegend />
      </div>,
    )
    await user.click(screen.getByRole('button', { name: 'Legend' }))
    await user.keyboard('{Escape}')
    expect(reachedTheMap).toBe(0)
  })

  it('closes when something else is clicked', async () => {
    const user = userEvent.setup()
    render(
      <>
        <MapLegend />
        <button type="button">elsewhere</button>
      </>,
    )
    await user.click(screen.getByRole('button', { name: 'Legend' }))
    await user.click(screen.getByRole('button', { name: 'elsewhere' }))
    expect(screen.queryByRole('note')).not.toBeInTheDocument()
  })
})
