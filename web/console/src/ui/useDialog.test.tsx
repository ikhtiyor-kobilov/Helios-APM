import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { describe, expect, it } from 'vitest'

import { useDialog } from './useDialog'

function Dialog() {
  const [open, setOpen] = useState(true)
  const [text, setText] = useState('')
  // An inline close, as most callers write it: a new function every render.
  const ref = useDialog<HTMLDivElement>({ open, onClose: () => setOpen(false) })
  if (!open) return <p>closed</p>
  return (
    <div role="dialog" ref={ref}>
      <button type="button">first</button>
      <input aria-label="name" value={text} onChange={(event) => setText(event.target.value)} />
    </div>
  )
}

describe('useDialog', () => {
  it('keeps the focus where the typing is, with an inline onClose', async () => {
    const user = userEvent.setup()
    render(<Dialog />)
    await user.type(screen.getByLabelText('name'), 'new@example.com')
    expect(screen.getByLabelText('name')).toHaveValue('new@example.com')
    await user.keyboard('{Escape}')
    expect(screen.getByText('closed')).toBeInTheDocument()
  })
})
