import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { MemoryRouter } from 'react-router'

import { I18nProvider } from '../i18n/I18nProvider'
import { QuickOpen, applicationLinks, quickSearch, serviceLinks, transactionLinks } from './QuickOpen'
import { opensInWindow } from './WindowStack'

describe('the buttons that open an application in windows', () => {
  it('keeps the console-wide choices and drops the page own ones', () => {
    expect(quickSearch('?range=1h&tab=trends&app=shop&w=/errors', { problem: 'slow' })).toBe('?app=shop&range=1h&problem=slow')
  })

  /* Every one of them has to arrive as a window, or the button is a way to lose
     the page it was pressed on. */
  it.each([
    ['application', applicationLinks('shop', 2, 3)],
    ['service', serviceLinks('orders')],
    ['transaction', transactionLinks('orders', 'GET /x')],
  ])('sends a %s only to pages that open as windows', (_, links) => {
    for (const link of links) expect(opensInWindow(link.pathname), link.pathname).toBe(true)
  })

  it('narrows to the application, and says how many there are', () => {
    render(
      <MemoryRouter initialEntries={['/applications/shop?range=1h&tab=trends']}>
        <I18nProvider initial="en">
          <QuickOpen links={applicationLinks('shop', 2, 3)} />
        </I18nProvider>
      </MemoryRouter>,
    )
    expect(screen.getByRole('link', { name: 'Errors' })).toHaveAttribute('href', '/errors?range=1h&app=shop')
    expect(screen.getByRole('link', { name: /Tiers/ })).toHaveTextContent('2')
    expect(screen.getByRole('link', { name: 'Slow requests' })).toHaveAttribute('href', '/transactions?range=1h&app=shop&problem=slow')
  })
})
