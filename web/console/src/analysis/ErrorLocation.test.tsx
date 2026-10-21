import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { ErrorLocation } from './ErrorLocation'
import { I18nProvider } from '../i18n/I18nProvider'

/*
 * Where in the code a failure was thrown — the line somebody opens first.
 */

function show(failure: { location?: string; stack?: string }, withStack = true) {
  return render(
    <I18nProvider initial="en">
      <ErrorLocation failure={failure} withStack={withStack} />
    </I18nProvider>,
  )
}

describe('the error location', () => {
  it('names the line and keeps the stack one click away, with a copy for the developer', () => {
    show({ location: 'OrderService.java:142 · place', stack: 'IllegalStateException\n\tat OrderService.place(OrderService.java:142)' })
    expect(screen.getByText('OrderService.java:142 · place')).toBeInTheDocument()

    fireEvent.click(screen.getByText('Stack trace'))
    expect(screen.getByText(/at OrderService\.place/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Copy' })).toBeInTheDocument()
  })

  it('says nothing when the telemetry said nothing', () => {
    const { container } = show({})
    expect(container).toBeEmptyDOMElement()
  })

  it('leaves the stack out where the row is itself a link', () => {
    show({ location: 'orders.go:77', stack: 'panic' }, false)
    expect(screen.getByText('orders.go:77')).toBeInTheDocument()
    expect(screen.queryByText('Stack trace')).not.toBeInTheDocument()
  })
})
