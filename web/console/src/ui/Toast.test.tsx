import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ToastProvider, useToast } from './Toast'

let numbered = 0
let undone = 0

function Harness() {
  const toast = useToast()
  return (
    <>
      <button type="button" onClick={() => toast.error(`Row ${(numbered += 1)} was refused.`)}>
        fail-row
      </button>
      <button type="button" onClick={() => toast.ok('Channel saved')}>
        save
      </button>
      <button type="button" onClick={() => toast.error('The channel could not be saved.')}>
        fail
      </button>
      <button type="button" onClick={() => toast.ok('User disabled', { label: 'Undo', run: () => (undone += 1) })}>
        disable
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
    act(() => void vi.advanceTimersByTime(5500))
    expect(screen.queryByText('Channel saved')).not.toBeInTheDocument()
  })

  // Another message arriving must not restart the clock of the ones already
  // up, or a busy minute keeps every one of them on screen.
  it('keeps each clock to its own toast', () => {
    renderToasts()
    click('save')
    act(() => void vi.advanceTimersByTime(4000))
    click('fail-row')
    act(() => void vi.advanceTimersByTime(1500))
    expect(screen.queryByText('Channel saved')).not.toBeInTheDocument()
  })

  /*
   * A failure stays twice as long, and not a moment less while somebody is
   * reading it: the pointer on it, or the focus in it, holds the clock.
   */
  it('takes a failure away later, but not while it is being read', () => {
    renderToasts()
    click('fail')
    const failure = screen.getByText('The channel could not be saved.').closest('.toast')!
    fireEvent.pointerEnter(failure)
    act(() => void vi.advanceTimersByTime(60_000))
    expect(screen.getByText('The channel could not be saved.')).toBeInTheDocument()

    fireEvent.pointerLeave(failure)
    act(() => void vi.advanceTimersByTime(10_500))
    expect(screen.queryByText('The channel could not be saved.')).not.toBeInTheDocument()
  })

  it('still lets a failure go at once', () => {
    renderToasts()
    click('fail')
    fireEvent.click(screen.getByRole('button', { name: /dismiss/i }))
    expect(screen.queryByText('The channel could not be saved.')).not.toBeInTheDocument()
  })

  // The same refusal six times is one message that happened six times.
  it('folds a repeated message into one, with its count', () => {
    renderToasts()
    for (let i = 0; i < 6; i += 1) click('fail')
    expect(screen.getAllByRole('alert')).toHaveLength(1)
    expect(screen.getByRole('alert')).toHaveTextContent('×6')
  })

  it('clears the whole column in one go', () => {
    renderToasts()
    click('save')
    click('fail-row')
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss all' }))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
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
    for (let i = 0; i < 6; i += 1) click('fail-row')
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

describe('an undoable change', () => {
  it('offers Undo on its toast, runs it once, and leaves', () => {
    renderToasts()
    fireEvent.click(screen.getByRole('button', { name: 'disable' }))
    fireEvent.click(screen.getByRole('button', { name: 'disable' }))
    // Two changes, two toasts: each undoes its own.
    expect(screen.getAllByRole('button', { name: 'Undo' })).toHaveLength(2)
    fireEvent.click(screen.getAllByRole('button', { name: 'Undo' })[0]!)
    expect(undone).toBe(1)
    expect(screen.getAllByRole('button', { name: 'Undo' })).toHaveLength(1)
  })
})
