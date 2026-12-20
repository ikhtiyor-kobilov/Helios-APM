import { beforeEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { I18nProvider } from '../i18n/I18nProvider'
import type { UserPreferences } from '../lib/api'
import { ToastProvider } from '../ui/Toast'
import { SavedSearches } from './SavedSearches'

// The account as the server holds it, read and written through the client.
let stored: UserPreferences
vi.mock('../lib/api', async (original) => ({
  ...(await original<typeof import('../lib/api')>()),
  getPreferences: vi.fn(async () => stored),
  setPreferences: vi.fn(async (next: UserPreferences) => (stored = next)),
}))

function renderAt(url: string) {
  return render(
    <MemoryRouter initialEntries={[url]}>
      <I18nProvider initial="en">
        <ToastProvider>
          <SavedSearches path="/logs" />
        </ToastProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('SavedSearches', () => {
  beforeEach(() => {
    stored = { language: 'uz', saved_searches: [{ name: 'slow traces', path: '/traces', query: 'order=duration' }] }
  })

  it("saves the page's filters under a name, keeping the rest of the account", async () => {
    const user = userEvent.setup()
    renderAt('/logs?service=checkout&level=error&range=1h')
    await user.click(screen.getByText('Saved searches (0)'))
    await user.type(screen.getByLabelText('Name for these filters'), 'checkout errors')
    await user.click(screen.getByRole('button', { name: 'Save' }))

    await waitFor(() =>
      expect(stored).toEqual({
        language: 'uz',
        saved_searches: [
          { name: 'slow traces', path: '/traces', query: 'order=duration' },
          { name: 'checkout errors', path: '/logs', query: 'service=checkout&level=error&range=1h' },
        ],
      }),
    )
    expect(await screen.findByRole('link', { name: 'checkout errors' })).toHaveAttribute('href', '/logs?service=checkout&level=error&range=1h')
    // Another page's searches are not this page's list.
    expect(screen.queryByRole('link', { name: 'slow traces' })).toBeNull()
  })

  it('removes one with an undo', async () => {
    stored.saved_searches!.push({ name: 'errors', path: '/logs', query: 'level=error' })
    const user = userEvent.setup()
    renderAt('/logs')
    await user.click(await screen.findByText('Saved searches (1)'))
    await user.click(screen.getByRole('button', { name: 'Remove “errors”' }))
    await waitFor(() => expect(stored.saved_searches).toHaveLength(1))
    await user.click(await screen.findByRole('button', { name: 'Undo' }))
    await waitFor(() => expect(stored.saved_searches?.map((s) => s.name)).toEqual(['slow traces', 'errors']))
  })
})
