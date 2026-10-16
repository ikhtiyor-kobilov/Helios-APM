import { afterEach, describe, expect, it, vi } from 'vitest'

import { copyText } from './clipboard'

describe('copyText', () => {
  afterEach(() => {
    vi.restoreAllMocks()
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true })
  })

  it('uses the async clipboard where the page is a secure context', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    await expect(copyText('abc')).resolves.toBe(true)
    expect(writeText).toHaveBeenCalledWith('abc')
  })

  // The console is usually opened as http://<server-ip>:8081, where
  // navigator.clipboard does not exist at all — the case that left every copy
  // button in the console doing nothing.
  it('falls back to a selected textarea when there is no async clipboard', async () => {
    const exec = vi.fn().mockReturnValue(true)
    document.execCommand = exec
    await expect(copyText('over plain http')).resolves.toBe(true)
    expect(exec).toHaveBeenCalledWith('copy')
    // The helper textarea does not stay behind.
    expect(document.querySelector('textarea')).toBeNull()
  })

  it('falls back when the async clipboard refuses', async () => {
    const writeText = vi.fn().mockRejectedValue(new Error('denied'))
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    document.execCommand = vi.fn().mockReturnValue(true)
    await expect(copyText('x')).resolves.toBe(true)
  })

  it('reports failure when neither way works', async () => {
    document.execCommand = vi.fn().mockReturnValue(false)
    await expect(copyText('x')).resolves.toBe(false)
  })
})
