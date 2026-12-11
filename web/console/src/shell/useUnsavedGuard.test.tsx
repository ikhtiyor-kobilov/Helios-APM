import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { Link, MemoryRouter, Route, Routes } from 'react-router'

import { I18nProvider } from '../i18n/I18nProvider'
import { ConfirmProvider } from '../ui/Confirm'
import { hasUnsaved, useUnsavedGuard } from './useUnsavedGuard'

function Page() {
  useUnsavedGuard()
  return (
    <>
      <form data-guard onSubmit={(event) => event.preventDefault()}>
        <input aria-label="name" />
        <button type="submit">save</button>
      </form>
      <Link to="/other">away</Link>
    </>
  )
}

function renderPage() {
  return render(
    <I18nProvider initial="en">
      <MemoryRouter initialEntries={['/rules']}>
        <ConfirmProvider>
          <Routes>
            <Route path="/rules" element={<Page />} />
            <Route path="/other" element={<p>other page</p>} />
          </Routes>
        </ConfirmProvider>
      </MemoryRouter>
    </I18nProvider>,
  )
}

describe('useUnsavedGuard', () => {
  it('lets an untouched form go without asking', async () => {
    renderPage()
    await userEvent.click(screen.getByText('away'))
    expect(screen.getByText('other page')).toBeInTheDocument()
  })

  it('asks before a link discards a typed draft, and stays when told to', async () => {
    renderPage()
    await userEvent.type(screen.getByLabelText('name'), 'p99 too high')
    expect(hasUnsaved()).toBe(true)

    await userEvent.click(screen.getByText('away'))
    expect(screen.getByRole('dialog', { name: 'Leave without saving?' })).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Stay' }))
    expect(screen.getByLabelText('name')).toHaveValue('p99 too high')

    await userEvent.click(screen.getByText('away'))
    await userEvent.click(screen.getByRole('button', { name: 'Leave' }))
    expect(screen.getByText('other page')).toBeInTheDocument()
  })

  it('counts a submitted form as saved and blocks a reload only while unsaved', async () => {
    renderPage()
    await userEvent.type(screen.getByLabelText('name'), 'x')
    const before = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(before)
    expect(before.defaultPrevented).toBe(true)

    fireEvent.submit(screen.getByLabelText('name').closest('form')!)
    expect(hasUnsaved()).toBe(false)
    await userEvent.click(screen.getByText('away'))
    expect(screen.getByText('other page')).toBeInTheDocument()
  })
})
