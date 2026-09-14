import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ErrorBoundary } from './ErrorBoundary'

/*
 * What is being tested is containment, not the wording: a component that
 * throws must take its own subtree down and nothing else, and must leave the
 * operator a way out that is not the browser's reload button.
 */

function Boom({ throws }: { throws: boolean }): React.ReactElement {
  if (throws) throw new Error('the panel could not read its own props')
  return <p>the panel</p>
}

// React logs a caught error to the console on every boundary test. That is
// React working, not the test failing, and it buries the real output.
beforeEach(() => {
  vi.spyOn(console, 'error').mockImplementation(() => {})
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe('the error boundary', () => {
  it('renders its children while nothing throws', () => {
    render(
      <ErrorBoundary>
        <Boom throws={false} />
      </ErrorBoundary>,
    )

    expect(screen.getByText('the panel')).toBeInTheDocument()
  })

  it('replaces only its own subtree, and says what broke', () => {
    render(
      <div>
        <p>the navigation</p>
        <ErrorBoundary>
          <Boom throws />
        </ErrorBoundary>
      </div>,
    )

    expect(screen.getByRole('alert')).toBeInTheDocument()
    expect(screen.getByText('the panel could not read its own props')).toBeInTheDocument()
    expect(screen.getByText('Something in this page stopped working')).toBeInTheDocument()
    // The whole point: the chrome around the crash is still there to navigate
    // with, rather than a blank document.
    expect(screen.getByText('the navigation')).toBeInTheDocument()
  })

  it('offers a retry that re-renders the subtree', async () => {
    function Flaky() {
      const [broken, setBroken] = useState(true)
      return (
        <>
          <button type="button" onClick={() => setBroken(false)}>
            mend it
          </button>
          <ErrorBoundary>
            <Boom throws={broken} />
          </ErrorBoundary>
        </>
      )
    }
    render(<Flaky />)

    expect(screen.getByRole('alert')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'mend it' }))
    await userEvent.click(screen.getByRole('button', { name: 'Try again' }))

    expect(screen.getByText('the panel')).toBeInTheDocument()
  })

  it('clears itself when the reset key changes', () => {
    const { rerender } = render(
      <ErrorBoundary resetKey="/services/checkout">
        <Boom throws />
      </ErrorBoundary>,
    )
    expect(screen.getByRole('alert')).toBeInTheDocument()

    // Navigating away is the other way out of a caught state: a boundary that
    // stays caught across a route change makes every later page blank too.
    rerender(
      <ErrorBoundary resetKey="/traces">
        <Boom throws={false} />
      </ErrorBoundary>,
    )
    expect(screen.getByText('the panel')).toBeInTheDocument()
  })
})
