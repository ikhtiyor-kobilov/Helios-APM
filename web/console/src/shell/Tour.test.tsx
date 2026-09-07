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
})
