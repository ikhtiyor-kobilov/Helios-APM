import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { useFieldValidity } from './useFieldValidity'

function Form() {
  useFieldValidity()
  return (
    <form onSubmit={(event) => event.preventDefault()}>
      <input aria-label="url" type="url" required />
      <input aria-label="name" required />
      <button type="submit">save</button>
    </form>
  )
}

describe('useFieldValidity', () => {
  it('leaves an untouched field alone when tabbed past', async () => {
    render(<Form />)
    await userEvent.click(screen.getByLabelText('url'))
    await userEvent.tab()
    expect(screen.getByLabelText('url')).not.toHaveAttribute('aria-invalid')
  })

  it('marks a typed field invalid on leaving it, and clears it on the fixing keystroke', async () => {
    render(<Form />)
    const url = screen.getByLabelText('url')
    await userEvent.type(url, 'not a url')
    await userEvent.tab()
    expect(url).toHaveAttribute('aria-invalid', 'true')

    await userEvent.clear(url)
    await userEvent.type(url, 'https://shop.example')
    expect(url).not.toHaveAttribute('aria-invalid')
  })

  it('marks every failing field when a submit is refused', () => {
    render(<Form />)
    const form = screen.getByLabelText('name').closest('form')!
    // jsdom does not run constraint validation on submit; checkValidity fires
    // the same `invalid` events the browser fires then.
    form.checkValidity()
    expect(screen.getByLabelText('url')).toHaveAttribute('aria-invalid', 'true')
    expect(screen.getByLabelText('name')).toHaveAttribute('aria-invalid', 'true')
  })
})
