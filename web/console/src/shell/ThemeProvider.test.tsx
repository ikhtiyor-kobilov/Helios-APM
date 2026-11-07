import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { MemoryRouter } from 'react-router'

import { AccountMenu } from './AccountMenu'
import { readerPlace, sunAt } from './sky'
import { ThemeProvider } from './ThemeProvider'
import type { Principal } from '../lib/api'

const principal: Principal = {
  user: { id: 1, email: 'oncall@example.com', display_name: 'Oncall', role: 'owner', kind: 'user' },
  permissions: [],
  scope: { mode: 'all', services: [] },
  auth_enabled: true,
}

function renderShell() {
  return render(
    <MemoryRouter>
      <ThemeProvider>
        <AccountMenu principal={principal} onSignOut={() => {}} />
      </ThemeProvider>
    </MemoryRouter>,
  )
}

describe('the theme', () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['Date'] })
    window.localStorage.clear()
  })
  afterEach(() => {
    vi.useRealTimers()
    delete document.documentElement.dataset.theme
  })

  it('follows the sun when nothing was chosen', () => {
    vi.setSystemTime(new Date(2026, 9, 16, 12))
    renderShell()
    expect(document.documentElement.dataset.theme).toBe('day')
  })

  it('is the night after dusk', () => {
    vi.setSystemTime(new Date(2026, 9, 16, 22))
    renderShell()
    expect(document.documentElement.dataset.theme).toBe('night')
  })

  describe('when the sun goes down on somebody working', () => {
    /* The zone is the machine's, so the test finds its own sunset. */
    function aboveAndBelowHorizon(): { before: Date; after: Date } {
      const place = readerPlace()
      for (let minute = 12 * 60; minute < 26 * 60; minute++) {
        const before = new Date(2026, 9, 16, 0, minute)
        const after = new Date(2026, 9, 16, 0, minute + 2)
        if (sunAt(before, place).elevation >= 0 && sunAt(after, place).elevation < 0) return { before, after }
      }
      throw new Error('no sunset')
    }

    beforeEach(() => {
      // Vitest keeps the first list of what to fake until time is real again.
      vi.useRealTimers()
      vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    })

    it('does not change the page under their hands, and changes it when they pause', () => {
      const { before, after } = aboveAndBelowHorizon()
      vi.setSystemTime(before)
      renderShell()
      expect(document.documentElement.dataset.theme).toBe('day')

      vi.setSystemTime(after)
      fireEvent.pointerMove(window)
      act(() => void vi.advanceTimersByTime(30_000))
      expect(document.documentElement.dataset.theme).toBe('day')

      act(() => void vi.advanceTimersByTime(30_000))
      expect(document.documentElement.dataset.theme).toBe('night')
    })

    it('dims the surfaces while the sun is low, and takes the dimming away with the shell', () => {
      const { before } = aboveAndBelowHorizon()
      vi.setSystemTime(before)
      const { unmount } = renderShell()
      const root = document.documentElement
      expect(root.style.getPropertyValue('--bg-panel')).not.toBe('')
      expect(root.style.getPropertyValue('--sky-x')).not.toBe('')
      unmount()
      expect(root.style.getPropertyValue('--bg-panel')).toBe('')
      expect(root.style.getPropertyValue('--sky-x')).toBe('')
    })
  })

  it('is chosen in the account menu and remembered', async () => {
    vi.setSystemTime(new Date(2026, 9, 16, 12))
    const user = userEvent.setup()
    renderShell()
    await user.click(screen.getByRole('button', { name: /oncall/i }))
    await user.click(screen.getByRole('combobox', { name: 'Theme' }))
    await user.click(screen.getByRole('option', { name: 'Night' }))
    expect(document.documentElement.dataset.theme).toBe('night')
    expect(window.localStorage.getItem('helios.theme')).toBe('night')
  })

  it('leaves the page to the night when the shell goes', () => {
    vi.setSystemTime(new Date(2026, 9, 16, 12))
    const { unmount } = renderShell()
    unmount()
    expect(document.documentElement.dataset.theme).toBeUndefined()
  })

  it('is not offered outside the shell', async () => {
    const user = userEvent.setup()
    render(
      <MemoryRouter>
        <AccountMenu principal={principal} onSignOut={() => {}} />
      </MemoryRouter>,
    )
    await user.click(screen.getByRole('button', { name: /oncall/i }))
    expect(screen.queryByRole('combobox', { name: 'Theme' })).not.toBeInTheDocument()
  })
})
