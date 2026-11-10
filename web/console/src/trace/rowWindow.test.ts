import { act, renderHook, waitFor } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { useRowWindow, windowRange } from './rowWindow'

describe('windowRange', () => {
  it('draws the rows on screen and a margin beyond them', () => {
    // The list starts 200px down a 780px screen: rows 0..22 are visible.
    expect(windowRange(200, 780, 10_000, 26, 20)).toEqual({ start: 0, end: 43 })
  })

  it('follows the list once it is scrolled past the top', () => {
    // 2600px scrolled past the list's top: row 100 is the first on screen.
    expect(windowRange(-2600, 780, 10_000, 26, 20)).toEqual({ start: 80, end: 150 })
  })

  it('never runs past either end', () => {
    expect(windowRange(-1e9, 780, 500, 26, 20)).toEqual({ start: 500, end: 500 })
    expect(windowRange(5000, 780, 500, 26, 20)).toEqual({ start: 0, end: 0 })
    expect(windowRange(0, 780, 0)).toEqual({ start: 0, end: 0 })
  })
})

/*
 * The console scrolls in the shell's content column, not the document. An
 * element's scroll event does not bubble, so a hook listening on the window
 * for it alone never heard the page move and left a long trace blank past its
 * first screen.
 */
describe('useRowWindow', () => {
  it('follows a scroll inside an element, not only the document', async () => {
    let listTop = 0
    const list = document.createElement('div')
    list.getBoundingClientRect = () => ({ top: listTop }) as DOMRect
    const column = document.createElement('main')
    column.appendChild(list)
    document.body.appendChild(column)

    const { result } = renderHook(() => useRowWindow({ current: list }, 10_000, true))
    expect(result.current.start).toBe(0)

    listTop = -2600
    act(() => {
      column.dispatchEvent(new Event('scroll'))
    })
    await waitFor(() => expect(result.current.start).toBeGreaterThan(0))
    column.remove()
  })
})
