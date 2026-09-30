import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { useResource } from './useResource'

describe('useResource polling', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  // A query slower than the refresh interval used to be aborted by every
  // tick and replaced by a new one, so the panel never showed an answer —
  // under load, exactly when it was wanted.
  it('does not abort a request that is still in flight when the timer fires', async () => {
    const signals: AbortSignal[] = []
    let resolveFirst: (value: string) => void = () => {}
    const fetcher = vi.fn((signal: AbortSignal) => {
      signals.push(signal)
      return new Promise<string>((resolve) => {
        if (signals.length === 1) resolveFirst = resolve
      })
    })

    const { result } = renderHook(() => useResource(fetcher, [], 1_000))
    expect(fetcher).toHaveBeenCalledTimes(1)

    await act(async () => {
      vi.advanceTimersByTime(3_500)
    })
    expect(fetcher).toHaveBeenCalledTimes(1)
    expect(signals[0].aborted).toBe(false)

    await act(async () => {
      resolveFirst('done')
    })
    expect(result.current.data).toBe('done')

    await act(async () => {
      vi.advanceTimersByTime(1_000)
    })
    expect(fetcher).toHaveBeenCalledTimes(2)
  })
})
