import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react'
import { useLocation } from 'react-router'
import type { ReactNode } from 'react'

import { useT } from '../i18n/I18nProvider'
import { useDialog } from './useDialog'
import './Confirm.css'

/*
 * Asking before doing something that cannot be undone.
 *
 * Three of these were `window.confirm`. That dialog is drawn by the browser
 * for the same reason a native dropdown's popup is — it is not part of the
 * page — so it arrived in the desktop's font over a dark console, it could not
 * carry the console's own emphasis on which button is the dangerous one, and
 * its text could not be translated: all three call sites had their sentence
 * hard-coded in English, in a console whose every other string is a catalogue
 * key.
 *
 * It is a promise rather than a pair of callbacks because that is the shape
 * the call sites already had:
 *
 *     if (!(await confirm({ … }))) return
 *
 * reads the same way `window.confirm` did, so what each of them does after the
 * question stayed where it was.
 *
 * The typed-name purge in routes/admin/Registry.tsx is deliberately not this.
 * It asks for something rather than asking a question, because the API refuses
 * a purge that does not repeat the service name.
 */

export interface ConfirmRequest {
  title: string
  body?: ReactNode
  /** The word on the button that does it. Defaults to a plain "Confirm" —
   *  pass the verb, because "Delete team" on the button is what tells somebody
   *  which of the two answers they are about to give. */
  confirmLabel?: string
  cancelLabel?: string
  /** `danger` paints the confirming button as destructive. */
  tone?: 'default' | 'danger'
}

type Ask = (request: ConfirmRequest) => Promise<boolean>

const ConfirmContext = createContext<Ask | null>(null)

interface Pending {
  request: ConfirmRequest
  settle: (answer: boolean) => void
}

export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [pending, setPending] = useState<Pending | null>(null)
  // The one on screen, reachable from the next call without making `ask`
  // depend on it — a new identity for `ask` on every question would re-run
  // every effect that has one in its dependencies.
  const current = useRef<Pending | null>(null)

  const close = useCallback((answer: boolean) => {
    const asked = current.current
    current.current = null
    setPending(null)
    asked?.settle(answer)
  }, [])

  // A question is about something on the page that asked it. The provider is
  // above the routes, so without this it outlived that page: a sign-out
  // redirected to /login under the open dialog's backdrop, and whoever signed
  // in next could answer it with their own session. Leaving the page is no.
  const { pathname } = useLocation()
  useEffect(
    () => () => {
      if (current.current) close(false)
    },
    [pathname, close],
  )

  const ask = useCallback<Ask>((request) => {
    return new Promise<boolean>((resolve) => {
      // A second question replaces the first, and the first is answered no. A
      // promise nobody settles is a button that never works again, and the
      // caller waiting on it has no way to find out it was abandoned.
      current.current?.settle(false)
      const next = { request, settle: resolve }
      current.current = next
      setPending(next)
    })
  }, [])

  return (
    <ConfirmContext.Provider value={ask}>
      {children}
      {pending && <ConfirmDialog request={pending.request} onAnswer={close} />}
    </ConfirmContext.Provider>
  )
}

function ConfirmDialog({
  request,
  onAnswer,
}: {
  request: ConfirmRequest
  onAnswer: (answer: boolean) => void
}) {
  const t = useT()
  const cancelRef = useRef<HTMLButtonElement>(null)
  const dialogRef = useDialog<HTMLDivElement>({
    open: true,
    onClose: () => onAnswer(false),
    // Cancel, not confirm. A destructive action under the fingers when the
    // dialog opens is one blind Enter from happening, which is the thing this
    // dialog exists to prevent.
    initialFocus: cancelRef,
  })

  const danger = request.tone === 'danger'

  return (
    <div className="confirm-backdrop">
      <div
        ref={dialogRef}
        className="confirm-dialog"
        role="dialog"
        aria-modal="true"
        aria-labelledby="confirm-title"
      >
        <h2 id="confirm-title" className="confirm-title">
          {request.title}
        </h2>
        {request.body && <p className="confirm-body">{request.body}</p>}
        <div className="confirm-actions">
          <button ref={cancelRef} type="button" className="button" onClick={() => onAnswer(false)}>
            {request.cancelLabel ?? t('common.cancel')}
          </button>
          <button
            type="button"
            className={danger ? 'button button-danger' : 'button button-primary'}
            onClick={() => onAnswer(true)}
          >
            {request.confirmLabel ?? t('confirm.default')}
          </button>
        </div>
      </div>
    </div>
  )
}

/*
 * Outside a provider this falls back to the browser's own dialog rather than
 * answering for somebody. The fallback is ugly, which is the point: it is the
 * behaviour these call sites had before, so a missing provider costs the
 * appearance of the question and never the question itself.
 */
export function useConfirm(): Ask {
  const ask = useContext(ConfirmContext)
  return (
    ask ??
    ((request) => Promise.resolve(window.confirm([request.title].filter(Boolean).join('\n'))))
  )
}
