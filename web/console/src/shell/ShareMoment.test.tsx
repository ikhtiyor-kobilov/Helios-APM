import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'

import { I18nProvider } from '../i18n/I18nProvider'
import { ToastProvider } from '../ui/Toast'
import * as clipboard from '../lib/clipboard'
import { ShareMoment } from './ShareMoment'

vi.mock('../state/query', async () => {
  const { rangeById } = await import('../lib/timeRange')
  return { useQueryState: () => ({ range: rangeById('1h') }) }
})

afterEach(() => vi.restoreAllMocks())

function renderIt() {
  return render(
    <MemoryRouter>
      <I18nProvider initial="en">
        <ToastProvider>
          <ShareMoment />
        </ToastProvider>
      </I18nProvider>
    </MemoryRouter>,
  )
}

describe('ShareMoment', () => {
  it('copies the page with its window pinned and says which minutes it holds', async () => {
    const copy = vi.spyOn(clipboard, 'copyText').mockResolvedValue(true)
    renderIt()
    await userEvent.click(screen.getByRole('button', { name: 'Copy a link to this moment' }))
    const link = new URL(copy.mock.calls[0]![0])
    expect(link.searchParams.get('range')).toBe('abs')
    const width = Date.parse(link.searchParams.get('to')!) - Date.parse(link.searchParams.get('from')!)
    expect(width).toBe(3600_000)
    expect(await screen.findByText(/^Link copied: /)).toBeInTheDocument()
  })

  it('says so when the copy fails', async () => {
    vi.spyOn(clipboard, 'copyText').mockResolvedValue(false)
    renderIt()
    await userEvent.click(screen.getByRole('button', { name: 'Copy a link to this moment' }))
    expect(await screen.findByText(/Could not copy/)).toBeInTheDocument()
  })
})
