import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import type { BusinessTransaction } from '../lib/api'
import { I18nProvider } from '../i18n/I18nProvider'
import { UnroutedNote, unrouted } from './UnroutedNote'

const tx = (service: string, name: string) => ({ service, name }) as BusinessTransaction

describe('a transaction with no route', () => {
  it('is a bare verb, not a path', () => {
    const found = unrouted([tx('gateway', 'GET'), tx('gateway', 'POST'), tx('orders', 'GET /orders/:id'), tx('edge', 'HTTP GET')])
    expect(found.services).toEqual(['edge', 'gateway'])
    expect(found.names).toEqual(['GET', 'HTTP GET', 'POST'])
  })

  it('is said out loud, with what to do', () => {
    render(
      <I18nProvider initial="en">
        <UnroutedNote rows={[tx('gateway', 'GET')]} />
      </I18nProvider>,
    )
    expect(screen.getByRole('note')).toHaveTextContent('gateway')
    expect(screen.getByRole('note')).toHaveTextContent('http.route')
  })

  it('says nothing when every transaction has one', () => {
    const { container } = render(
      <I18nProvider initial="en">
        <UnroutedNote rows={[tx('orders', 'POST /checkout')]} />
      </I18nProvider>,
    )
    expect(container).toBeEmptyDOMElement()
  })
})
