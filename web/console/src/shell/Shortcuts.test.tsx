import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter, Route, Routes, useLocation } from 'react-router'

import { I18nProvider } from '../i18n/I18nProvider'
import { Shortcuts } from './Shortcuts'

function Where() {
  const { pathname, search } = useLocation()
  return <output data-testid="where">{pathname + search}</output>
}

function renderAt(path = '/services?range=1h') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <I18nProvider initial="en">
        <Shortcuts />
        <Routes>
          <Route
            path="*"
            element={
              <>
                <Where />
                <input aria-label="box" />
                <table>
                  <tbody>
                    <tr className="clickable">
                      <td>
                        <a className="row-link" href="/a">
                          first
                        </a>
                      </td>
                    </tr>
                    <tr className="clickable">
                      <td>
                        <a className="row-link" href="/b">
                          second
                        </a>
                      </td>
                    </tr>
                  </tbody>
                </table>
              </>
            }
          />
        </Routes>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('Shortcuts', () => {
  it('opens the list of keys on ? and closes it on Escape', async () => {
    renderAt()
    await userEvent.keyboard('?')
    expect(screen.getByRole('dialog', { name: 'Keyboard shortcuts' })).toBeInTheDocument()
    expect(screen.getByText('Traces')).toBeInTheDocument()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('goes to a page on g then a letter, keeping the window', async () => {
    renderAt()
    await userEvent.keyboard('gt')
    expect(screen.getByTestId('where')).toHaveTextContent('/traces?range=1h')
  })

  it('does nothing while typing into a box', async () => {
    renderAt()
    await userEvent.click(screen.getByRole('textbox', { name: 'box' }))
    await userEvent.keyboard('gt?')
    expect(screen.getByTestId('where')).toHaveTextContent('/services?range=1h')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})
