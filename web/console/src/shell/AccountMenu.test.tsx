import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { AccountMenu } from './AccountMenu'
import type { Principal } from '../lib/api'

const principal: Principal = {
  user: { id: 1, email: 'oncall@example.com', display_name: 'Oncall', role: 'owner', kind: 'user' },
  permissions: [],
  scope: { mode: 'all', services: [] },
  auth_enabled: true,
}

function renderMenu(overrides: Partial<Parameters<typeof AccountMenu>[0]> = {}) {
  const onSignOut = vi.fn()
  render(
    <MemoryRouter>
      <AccountMenu principal={principal} version="1.4.0" onSignOut={onSignOut} {...overrides} />
    </MemoryRouter>,
  )
  return { onSignOut }
}

describe('the account menu', () => {
  /*
   * The top bar carried thirteen things: four controls, a button, the saved
   * views, two status dots, a clock, a version chip, an email, a role badge
   * and a sign-out button. The five that are about who you are and how the
   * console reads — rather than about what is on the screen — are behind one
   * control now.
   */
  it('is one control until it is opened', () => {
    renderMenu()
    expect(screen.getByRole('button', { name: /oncall/i })).toBeInTheDocument()
    expect(screen.queryByRole('group', { name: /account|hisob/i })).not.toBeInTheDocument()
    expect(screen.queryByText('1.4.0')).not.toBeInTheDocument()
  })

  it('says who is signed in, in what role, on what build', async () => {
    const user = userEvent.setup()
    renderMenu()
    await user.click(screen.getByRole('button', { name: /oncall/i }))

    const menu = screen.getByRole('group', { name: /account|hisob/i })
    expect(menu).toHaveTextContent('oncall@example.com')
    expect(menu).toHaveTextContent('owner')
    expect(menu).toHaveTextContent('1.4.0')
  })

  it('carries the language, because it changes every page rather than this one', async () => {
    const user = userEvent.setup()
    renderMenu()
    await user.click(screen.getByRole('button', { name: /oncall/i }))
    expect(screen.getByRole('combobox', { name: 'Language' })).toBeInTheDocument()
  })

  it('leads to the password and the sessions, for a person but not a key', async () => {
    const user = userEvent.setup()
    renderMenu()
    await user.click(screen.getByRole('button', { name: /oncall/i }))
    expect(screen.getByRole('link', { name: 'Password and sessions' })).toHaveAttribute('href', '/account')
  })

  it('offers an API key no password page', async () => {
    const user = userEvent.setup()
    renderMenu({ principal: { ...principal, user: { ...principal.user, kind: 'api_key' } } })
    await user.click(screen.getByRole('button', { name: /oncall/i }))
    expect(screen.queryByRole('link', { name: 'Password and sessions' })).not.toBeInTheDocument()
  })

  it('signs out', async () => {
    const user = userEvent.setup()
    const { onSignOut } = renderMenu()
    await user.click(screen.getByRole('button', { name: /oncall/i }))
    await user.click(screen.getByRole('button', { name: 'Sign out' }))
    expect(onSignOut).toHaveBeenCalled()
  })

  it('closes on Escape and gives the focus back', async () => {
    const user = userEvent.setup()
    renderMenu()
    const trigger = screen.getByRole('button', { name: /oncall/i })
    await user.click(trigger)
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('group', { name: /account|hisob/i })).not.toBeInTheDocument()
    expect(document.activeElement).toBe(trigger)
  })

  it('closes when something else is clicked', async () => {
    const user = userEvent.setup()
    render(
      <MemoryRouter>
        <AccountMenu principal={principal} version="1.4.0" onSignOut={() => {}} />
        <button type="button">elsewhere</button>
      </MemoryRouter>,
    )
    await user.click(screen.getByRole('button', { name: /oncall/i }))
    await user.click(screen.getByRole('button', { name: 'elsewhere' }))
    expect(screen.queryByRole('group', { name: /account|hisob/i })).not.toBeInTheDocument()
  })

  /*
   * With HELIOS_AUTH_ENABLED=false there is nobody to be, but the language and
   * the build are still worth reaching — and offering a sign-out that cannot
   * sign anybody out is worse than not offering one.
   */
  it('still opens when the instance has no accounts', async () => {
    const user = userEvent.setup()
    renderMenu({ principal: { ...principal, auth_enabled: false } })
    await user.click(screen.getByRole('button', { name: /account|hisob/i }))
    expect(screen.getByRole('group', { name: /account|hisob/i })).toHaveTextContent('1.4.0')
    expect(screen.queryByRole('button', { name: 'Sign out' })).not.toBeInTheDocument()
  })

  /*
   * The language list is rendered into the body rather than into the panel,
   * so a pick from it used to read as a click outside and shut the panel
   * under the pointer. And Escape inside the open list is the list's, not the
   * panel's.
   */
  it('stays open while a language is picked, and Escape closes the list first', async () => {
    const user = userEvent.setup()
    renderMenu()
    await user.click(screen.getByRole('button', { name: /oncall/i }))
    const language = screen.getByRole('combobox', { name: 'Language' })

    await user.click(language)
    expect(screen.getByRole('listbox')).toBeInTheDocument()
    await user.keyboard('{Escape}')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
    expect(screen.getByRole('group', { name: /account|hisob/i })).toBeInTheDocument()

    await user.click(language)
    await user.click(screen.getAllByRole('option')[1])
    expect(screen.getByRole('group', { name: /account|hisob/i })).toBeInTheDocument()
  })
})
