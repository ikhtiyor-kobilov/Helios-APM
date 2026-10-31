import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { Header } from './Header'
import { Sidebar } from './Sidebar'
import { AuthProvider } from '../auth/AuthProvider'
import { I18nProvider } from '../i18n/I18nProvider'
import { QueryProvider } from '../state/query'

/*
 * On a phone the rail is a drawer the header's menu button opens. The CSS
 * decides when that is; these say what the two halves promise each other:
 * the button names the drawer and says whether it is open, and the drawer
 * takes the focus when it opens and gives up on Escape or a link.
 */

beforeEach(() => {
  window.localStorage.clear()
  vi.stubGlobal(
    'fetch',
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      const body = url.includes('/auth/me')
        ? {
            user: { id: 1, email: 'sre@example.com', display_name: 'sre', role: 'admin', kind: 'user' },
            permissions: ['telemetry:read'],
            scope: { mode: 'all', services: [] },
            auth_enabled: true,
          }
        : {}
      return { ok: true, status: 200, statusText: '200', json: async () => body }
    }) as unknown as typeof fetch,
  )
})

afterEach(() => vi.unstubAllGlobals())

function tree(open: boolean, onClose: () => void, onMenu: () => void) {
  return (
    <MemoryRouter initialEntries={['/traces']}>
      <I18nProvider initial="en">
        <AuthProvider>
          <QueryProvider>
            <Header menuOpen={open} onMenu={onMenu} />
            <Sidebar open={open} onClose={onClose} />
          </QueryProvider>
        </AuthProvider>
      </I18nProvider>
    </MemoryRouter>
  )
}

/** Shut, with its links loaded, as it is by the time anybody can open it. */
async function show() {
  const onClose = vi.fn()
  const onMenu = vi.fn()
  const result = render(tree(false, onClose, onMenu))
  await screen.findByRole('link', { name: 'Traces' })
  const open = () => result.rerender(tree(true, onClose, onMenu))
  return { ...result, onClose, onMenu, open }
}

const drawer = () => screen.getByRole('navigation', { name: 'Primary' })

describe('the drawer', () => {
  it('is opened by a button that names it and says whether it is open', async () => {
    const { onMenu } = await show()
    const button = await screen.findByRole('button', { name: 'Open the menu' })
    expect(button).toHaveAttribute('aria-expanded', 'false')
    expect(button).toHaveAttribute('aria-controls', drawer().id)
    expect(drawer()).not.toHaveClass('is-open')

    await userEvent.click(button)
    expect(onMenu).toHaveBeenCalledTimes(1)
  })

  it('takes the focus to the page it is open on, and closes on Escape', async () => {
    const { onClose, open } = await show()
    open()
    expect(screen.getByRole('button', { name: 'Close the menu' })).toHaveAttribute('aria-expanded', 'true')
    expect(drawer()).toHaveClass('is-open')
    expect(screen.getByRole('link', { name: 'Traces' })).toHaveFocus()

    fireEvent.keyDown(window, { key: 'Escape' })
    expect(onClose).toHaveBeenCalledTimes(1)
    expect(screen.getByRole('button', { name: 'Close the menu' })).toHaveFocus()
  })

  it('closes when a link is followed, the open page included', async () => {
    const { onClose, open } = await show()
    open()
    await userEvent.click(screen.getByRole('link', { name: 'Traces' }))
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it('leaves Escape alone while it is shut', async () => {
    const { onClose } = await show()
    fireEvent.keyDown(window, { key: 'Escape' })
    expect(onClose).not.toHaveBeenCalled()
  })
})
