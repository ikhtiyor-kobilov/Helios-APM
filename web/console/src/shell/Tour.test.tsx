import { afterEach, describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

import { I18nProvider } from '../i18n/I18nProvider'
import { Tour } from './Tour'

afterEach(() => window.localStorage.clear())

describe('Tour', () => {
  it('walks four steps and never comes back once finished', async () => {
    const { unmount } = render(
      <I18nProvider initial="en">
        <Tour />
      </I18nProvider>,
    )

    expect(await screen.findByText('1 / 4')).toBeInTheDocument()
    for (const _ of [1, 2, 3]) {
      await userEvent.click(screen.getByRole('button', { name: 'Next' }))
    }
    await userEvent.click(screen.getByRole('button', { name: 'Done' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    unmount()
    render(
      <I18nProvider initial="en">
        <Tour />
      </I18nProvider>,
    )
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('takes skip as an answer, not as "ask again next time"', async () => {
    const { unmount } = render(
      <I18nProvider initial="en">
        <Tour />
      </I18nProvider>,
    )
    await userEvent.click(await screen.findByRole('button', { name: 'Skip' }))
    unmount()

    render(
      <I18nProvider initial="en">
        <Tour />
      </I18nProvider>,
    )
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('speaks the reader’s language', async () => {
    render(
      <I18nProvider initial="uz">
        <Tour />
      </I18nProvider>,
    )
    expect(await screen.findByText('Xizmatlardan boshlang')).toBeInTheDocument()
  })

  /*
   * It calls itself aria-modal, which is a promise about three things: that
   * Escape gets out, that the focus is inside it, and that the focus cannot
   * wander out into the page it is covering. It kept none of them — the first
   * thing a new operator saw was a dialog a keyboard could not dismiss and
   * could Tab straight behind.
   */
  it('takes Escape as an answer', async () => {
    const { unmount } = render(
      <I18nProvider initial="en">
        <Tour />
      </I18nProvider>,
    )
    await screen.findByRole('dialog')

    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    // And it is an answer, not a postponement: a tour dismissed on purpose
    // that comes back next time is the same tour nobody wanted.
    unmount()
    render(
      <I18nProvider initial="en">
        <Tour />
      </I18nProvider>,
    )
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('moves the focus into itself and keeps it there', async () => {
    render(
      <I18nProvider initial="en">
        <Tour />
      </I18nProvider>,
    )
    const dialog = await screen.findByRole('dialog')
    expect(dialog.contains(document.activeElement)).toBe(true)

    // Two controls, so a Tab from the last one has to come back to the first
    // rather than land on the document behind the backdrop.
    await userEvent.tab()
    await userEvent.tab()
    expect(dialog.contains(document.activeElement)).toBe(true)
  })
})
