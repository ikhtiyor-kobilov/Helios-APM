import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ToastProvider, useToast } from './Toast'

function Harness() {
  const toast = useToast()
  return (
    <>
      <button type="button" onClick={() => toast.ok('Channel saved')}>
        save
      </button>
      <button type="button" onClick={() => toast.error('The channel could not be saved.')}>
        fail
      </button>
    </>
  )
}

function renderToasts() {
  return render(
    <ToastProvider>
      <Harness />
    </ToastProvider>,
  )
}

/*
 * fireEvent rather than userEvent throughout.
 *
 * What is under test here is a timer, so the clock has to be fake — and
 * userEvent schedules its own work on that clock, so every click it makes
 * waits for a tick nothing in the test advances. fireEvent dispatches the
 * event and returns.
 */
describe('toasts', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }))

  it('says what happened', () => {
    renderToasts()
    click('save')
    expect(screen.getByText('Channel saved')).toBeInTheDocument()
  })

  it('takes a confirmation away again on its own', () => {
    renderToasts()
    click('save')
    act(() => void vi.advanceTimersByTime(6500))
    expect(screen.queryByText('Channel saved')).not.toBeInTheDocument()
  })

  /*
   * A failure is the one thing on this screen somebody may need to read twice,
   * copy into a ticket, or still find after walking away from the desk. It
   * waits to be dismissed.
   */
  it('leaves a failure until it is dismissed', () => {
    renderToasts()
    click('fail')
    act(() => void vi.advanceTimersByTime(60_000))
    expect(screen.getByText('The channel could not be saved.')).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: /dismiss/i }))
    expect(screen.queryByText('The channel could not be saved.')).not.toBeInTheDocument()
  })

  it('interrupts for a failure and waits its turn for a confirmation', () => {
    renderToasts()
    click('save')
    expect(screen.getByRole('status')).toHaveTextContent('Channel saved')

    click('fail')
    expect(screen.getByRole('alert')).toHaveTextContent('The channel could not be saved.')
  })

  // A run of failures — a table where every row's save is refused — must not
  // become a column of toasts taller than the window.
  it('keeps the newest few and drops what scrolled past', () => {
    renderToasts()
    for (let i = 0; i < 6; i += 1) click('fail')
    expect(screen.getAllByRole('alert')).toHaveLength(4)
  })

  /*
   * Outside a provider this does nothing rather than throwing. Half the
   * console is mounted alone in tests and inside error boundaries, and a
   * missing provider should cost a message, not the screen.
   */
  it('is safe to call with no provider above it', () => {
    render(<Harness />)
    click('save')
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })
})
