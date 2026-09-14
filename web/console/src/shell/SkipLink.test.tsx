import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { I18nProvider } from '../i18n/I18nProvider'
import { SkipLink } from './SkipLink'

/*
 * The sidebar is thirteen links and the top bar is another eight controls.
 * Reaching the page itself by keyboard means going through all of them, on
 * every route, and that is what this link is for.
 */

function renderShell() {
  return render(
    <I18nProvider initial="en">
      <SkipLink />
      <nav>
        <a href="/traces">Traces</a>
      </nav>
      <main id="content" tabIndex={-1}>
        <h1>Services</h1>
      </main>
    </I18nProvider>,
  )
}

describe('SkipLink', () => {
  it('is the first thing the keyboard reaches', async () => {
    const user = userEvent.setup()
    renderShell()
    await user.tab()
    expect(screen.getByRole('link', { name: 'Skip to content' })).toHaveFocus()
  })

  // Moved rather than left to the browser: a fragment jump puts the viewport on
  // the target but several browsers leave the focus where it was, which is the
  // top of the navigation the operator was trying to get out of.
  it('puts the focus in the content, not just the viewport', async () => {
    const user = userEvent.setup()
    renderShell()
    await user.click(screen.getByRole('link', { name: 'Skip to content' }))
    expect(document.getElementById('content')).toHaveFocus()
  })

  it('still names its target for a browser with no script', () => {
    renderShell()
    expect(screen.getByRole('link', { name: 'Skip to content' })).toHaveAttribute('href', '#content')
  })
})
