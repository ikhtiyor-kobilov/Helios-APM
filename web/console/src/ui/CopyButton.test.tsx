import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { CopyButton } from './CopyButton'

vi.mock('../lib/clipboard', () => ({ copyText: vi.fn() }))
import { copyText } from '../lib/clipboard'

describe('CopyButton', () => {
  afterEach(() => vi.useRealTimers())

  it('copies its text and says so', async () => {
    vi.mocked(copyText).mockResolvedValue(true)
    render(<CopyButton text="secret-123" />)
    await userEvent.click(screen.getByRole('button', { name: 'Copy' }))
    expect(copyText).toHaveBeenCalledWith('secret-123')
    expect(await screen.findByRole('button', { name: 'Copied' })).toBeInTheDocument()
  })

  it('says when the browser refused', async () => {
    vi.mocked(copyText).mockResolvedValue(false)
    render(<CopyButton text="x" />)
    await userEvent.click(screen.getByRole('button', { name: 'Copy' }))
    expect(await screen.findByRole('button', { name: /select and copy/i })).toBeInTheDocument()
  })

  it('goes back to its label after a moment', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    vi.mocked(copyText).mockResolvedValue(true)
    render(<CopyButton text="x" />)
    await userEvent.click(screen.getByRole('button', { name: 'Copy' }))
    await screen.findByRole('button', { name: 'Copied' })
    act(() => {
      vi.advanceTimersByTime(3000)
    })
    expect(screen.getByRole('button', { name: 'Copy' })).toBeInTheDocument()
  })

  it('takes its own label', () => {
    render(<CopyButton text="x" label="Copy all" />)
    expect(screen.getByRole('button', { name: 'Copy all' })).toBeInTheDocument()
  })
})
