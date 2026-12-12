import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react'
import type { ReactNode } from 'react'

import { useT } from '../i18n/I18nProvider'
import './Toast.css'

/*
 * What the console says when an action has landed.
 *
 * Before this, every page that could change something kept its own `notice`
 * and `error` string and printed them at the top of its panel. That works
 * while the panel is what somebody is looking at, and stops working the moment
 * it is not: a retention change confirmed above a table that has been scrolled
 * past is a confirmation nobody sees, and a row-level failure in a twenty-row
 * registry was announced a screenful away from the row that caused it.
 *
 * So the answer moves to a fixed corner and comes with the two things a
 * message about an action needs — a way to leave, and a way to stay.
 *
 * What does NOT belong here is a view that failed to load. That belongs in the
 * space the view would have filled, with the retry beside it: a toast over an
 * empty panel says the panel is fine and something else went wrong.
 */

type Tone = 'ok' | 'error'

/** A way to take the action back, offered on the toast that reports it. */
export interface ToastAction {
  label: string
  run: () => void
}

interface Toast {
  id: number
  tone: Tone
  message: string
  action?: ToastAction
  /** How many times this same message was raised while it was up. */
  count: number
  /** Bumped by a repeat, so the toast's clock starts again. */
  stamp: number
}

export interface ToastApi {
  /** Something worked. Reads itself out politely and leaves on its own. With
   *  an action (Undo), the action is a button on the toast, for as long as the
   *  toast is up: a change that can be reversed needs no "are you sure". */
  ok: (message: string, action?: ToastAction) => void
  /** Something did not. Interrupts, and stays longer. */
  error: (message: string) => void
}

/** How long each tone stays. A confirmation long enough to read once more;
 *  a failure twice that, and neither while the pointer or focus is on it, so
 *  one being read or copied never leaves under the reader. A failure that
 *  waited forever turned a bad minute into a column of ✕ to click through. */
const DISMISS_MS: Record<Tone, number> = { ok: 5000, error: 10_000 }

/** Past this the column is taller than the failures are useful. The oldest go
 *  first: in a run of them the newest is the one being worked on. */
const MAX = 4

const ToastContext = createContext<ToastApi | null>(null)

export function ToastProvider({ children }: { children: ReactNode }) {
  const t = useT()
  const [toasts, setToasts] = useState<Toast[]>([])
  // A ref rather than the array's length: two messages raised in the same tick
  // would otherwise be handed the same id and React would draw one of them.
  const nextID = useRef(1)

  const dismiss = useCallback((id: number) => {
    setToasts((current) => current.filter((toast) => toast.id !== id))
  }, [])

  const push = useCallback((tone: Tone, message: string, action?: ToastAction) => {
    const id = nextID.current
    nextID.current += 1
    setToasts((current) => {
      // The same message again is one thing that happened n times, not n things.
      // An undoable one is never folded into another: each undoes its own change.
      const same = action ? undefined : current.find((toast) => toast.tone === tone && toast.message === message && !toast.action)
      if (same) return current.map((toast) => (toast === same ? { ...toast, count: toast.count + 1, stamp: id } : toast))
      return [...current, { id, tone, message, count: 1, stamp: id, ...(action ? { action } : {}) }].slice(-MAX)
    })
  }, [])

  const dismissAll = useCallback(() => setToasts([]), [])

  const api = useMemo<ToastApi>(
    () => ({
      ok: (message, action) => push('ok', message, action),
      error: (message) => push('error', message),
    }),
    [push],
  )

  return (
    <ToastContext.Provider value={api}>
      {children}
      {/* Rendered even when empty, so a screen reader has the live region
          mounted before the first message arrives. A region created and filled
          in the same frame is announced by roughly half the readers in use. */}
      <div className="toasts" role="region" aria-label={t('toast.region')}>
        {toasts.length > 1 && (
          <button type="button" className="toasts-clear" onClick={dismissAll}>
            {t('toast.dismissAll')}
          </button>
        )}
        {toasts.map((toast) => (
          <ToastRow key={toast.id} toast={toast} onDismiss={dismiss} />
        ))}
      </div>
    </ToastContext.Provider>
  )
}

function ToastRow({ toast, onDismiss }: { toast: Toast; onDismiss: (id: number) => void }) {
  const t = useT()
  const [hovered, setHovered] = useState(false)
  const [focused, setFocused] = useState(false)
  const held = hovered || focused

  // Keyed on this toast's own stamp only: a stable onDismiss(id) means another
  // toast arriving or leaving no longer restarts this one's clock.
  useEffect(() => {
    if (held) return
    const timer = setTimeout(() => onDismiss(toast.id), DISMISS_MS[toast.tone])
    return () => clearTimeout(timer)
  }, [held, toast.id, toast.tone, toast.stamp, onDismiss])

  return (
    <div
      className={`toast toast-${toast.tone}`}
      /* `alert` is assertive and interrupts; `status` waits for a gap. A
         success message that cuts into what a reader is already hearing is
         worse than one that arrives a sentence late. */
      role={toast.tone === 'error' ? 'alert' : 'status'}
      onPointerEnter={() => setHovered(true)}
      onPointerLeave={() => setHovered(false)}
      onFocus={() => setFocused(true)}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget as Node | null)) setFocused(false)
      }}
    >
      <span className="toast-message">{toast.message}</span>
      {toast.count > 1 && <span className="toast-count num">×{toast.count}</span>}
      {toast.action && (
        <button
          type="button"
          className="button toast-action"
          onClick={() => {
            toast.action!.run()
            onDismiss(toast.id)
          }}
        >
          {toast.action.label}
        </button>
      )}
      <button type="button" className="toast-dismiss" onClick={() => onDismiss(toast.id)}>
        <span className="visually-hidden">{t('toast.dismiss')}</span>
        <svg viewBox="0 0 12 12" aria-hidden="true">
          <path d="M3 3l6 6M9 3l-6 6" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" />
        </svg>
      </button>
    </div>
  )
}

/** The one that does nothing, for a component mounted without a provider. */
const SILENT: ToastApi = { ok: () => {}, error: () => {} }

export function useToast(): ToastApi {
  return useContext(ToastContext) ?? SILENT
}
