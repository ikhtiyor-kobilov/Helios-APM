import { useState } from 'react'
import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { MemoryRouter, useNavigate } from 'react-router'

import { ConfirmProvider, useConfirm } from './Confirm'

function Harness() {
  const confirm = useConfirm()
  const [answer, setAnswer] = useState<string>('—')
  return (
    <>
      <button
        type="button"
        onClick={() =>
          void confirm({
            title: 'Delete platform?',
            body: 'Members lose the visibility it granted.',
            confirmLabel: 'Delete team',
            tone: 'danger',
          }).then((yes) => setAnswer(yes ? 'deleted' : 'kept'))
        }
      >
        delete
      </button>
      <p>{answer}</p>
    </>
  )
}

function renderConfirm() {
  return render(
    <MemoryRouter>
      <ConfirmProvider>
        <Harness />
      </ConfirmProvider>
    </MemoryRouter>,
  )
}

describe('confirmation', () => {
  it('asks in the words the caller chose', async () => {
    const user = userEvent.setup()
    renderConfirm()
    await user.click(screen.getByRole('button', { name: 'delete' }))

    const dialog = screen.getByRole('dialog')
    expect(dialog).toHaveTextContent('Delete platform?')
    expect(dialog).toHaveTextContent('Members lose the visibility it granted.')
    expect(screen.getByRole('button', { name: 'Delete team' })).toBeInTheDocument()
  })

  it('answers yes', async () => {
    const user = userEvent.setup()
    renderConfirm()
    await user.click(screen.getByRole('button', { name: 'delete' }))
    await user.click(screen.getByRole('button', { name: 'Delete team' }))
    expect(await screen.findByText('deleted')).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('answers no', async () => {
    const user = userEvent.setup()
    renderConfirm()
    await user.click(screen.getByRole('button', { name: 'delete' }))
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(await screen.findByText('kept')).toBeInTheDocument()
  })

  /*
   * Escape is the answer somebody reaches for when the dialog was not what
   * they expected, and it has to mean no rather than nothing: a promise left
   * unsettled is a delete button that never works again.
   */
  it('reads Escape as no', async () => {
    const user = userEvent.setup()
    renderConfirm()
    await user.click(screen.getByRole('button', { name: 'delete' }))
    await user.keyboard('{Escape}')
    expect(await screen.findByText('kept')).toBeInTheDocument()
  })

  it('takes the focus and gives it back', async () => {
    const user = userEvent.setup()
    renderConfirm()
    const opener = screen.getByRole('button', { name: 'delete' })
    await user.click(opener)
    expect(screen.getByRole('dialog').contains(document.activeElement)).toBe(true)

    await user.keyboard('{Escape}')
    await screen.findByText('kept')
    expect(document.activeElement).toBe(opener)
  })

  /*
   * The dangerous button is not the one under the fingers when the dialog
   * opens. A confirmation whose destructive action is one blind Enter away is
   * a confirmation that has not asked anything.
   */
  it('opens on the way out, not on the way through', async () => {
    const user = userEvent.setup()
    renderConfirm()
    await user.click(screen.getByRole('button', { name: 'delete' }))
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cancel' }))
  })

  it('says no to the question it replaces rather than leaving it hanging', async () => {
    const user = userEvent.setup()

    function Two() {
      const confirm = useConfirm()
      const [log, setLog] = useState<string[]>([])
      return (
        <>
          <button
            type="button"
            onClick={() => {
              void confirm({ title: 'first' }).then((yes) => setLog((l) => [...l, `first:${yes}`]))
              void confirm({ title: 'second' }).then((yes) => setLog((l) => [...l, `second:${yes}`]))
            }}
          >
            ask twice
          </button>
          <p>{log.join(' ')}</p>
        </>
      )
    }

    render(
      <MemoryRouter>
        <ConfirmProvider>
          <Two />
        </ConfirmProvider>
      </MemoryRouter>,
    )
    await user.click(screen.getByRole('button', { name: 'ask twice' }))
    expect(await screen.findByText('first:false')).toBeInTheDocument()
    expect(screen.getByRole('dialog')).toHaveTextContent('second')
  })

  /*
   * The provider sits above the routes, so a question used to outlive the
   * page that asked it: signed out with "Delete dashboard?" open, the login
   * page came up under the dialog's dark backdrop, and whoever signed in next
   * and pressed Delete deleted it with their own session. A question is about
   * something on the page that asked it; leaving the page answers it no.
   */
  it('answers no for a page that has been left', async () => {
    const user = userEvent.setup()

    function Leave() {
      const navigate = useNavigate()
      return (
        <button type="button" onClick={() => void navigate('/login')}>
          leave
        </button>
      )
    }

    render(
      <MemoryRouter initialEntries={['/dashboards']}>
        <ConfirmProvider>
          <Harness />
          <Leave />
        </ConfirmProvider>
      </MemoryRouter>,
    )
    await user.click(screen.getByRole('button', { name: 'delete' }))
    expect(screen.getByRole('dialog')).toBeInTheDocument()

    // The dialog is modal; what moves the page under it is a redirect, as
    // signing out is. fireEvent reaches past the modal the way code does.
    fireEvent.click(screen.getByRole('button', { name: 'leave', hidden: true }))

    expect(await screen.findByText('kept')).toBeInTheDocument()
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })
})
