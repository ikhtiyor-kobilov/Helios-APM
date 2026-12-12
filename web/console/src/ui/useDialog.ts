import { useEffect, useRef } from 'react'
import type { RefObject } from 'react'

/*
 * What `aria-modal="true"` actually promises.
 *
 * Two dialogs in this console declared themselves modal and then kept none of
 * it: the first-run tour could not be dismissed with Escape at all, neither
 * moved the focus into itself, and a Tab from either walked straight out into
 * the page behind the backdrop — where the operator was then clicking on
 * things they could not see. The palette handled Escape on its input's own
 * onKeyDown, which works exactly until the focus is anywhere else in the
 * dialog.
 *
 * Those are the same three rules every time, so they live here rather than
 * twice, differently, in two components.
 *
 * This is not `<dialog showModal()>`. That element would give the trap and the
 * inertness for free, but it also brings the platform's own backdrop and
 * top-layer positioning, and both dialogs here are drawn by the console's own
 * stylesheet over a specific stacking order.
 */

/** Everything that can take the focus, in document order. `tabindex="-1"` is
 *  excluded on purpose: it is reachable by script, which is what put the focus
 *  in here, but it is not a stop on the Tab cycle. */
const FOCUSABLE = [
  'a[href]',
  'button:not([disabled])',
  'input:not([disabled])',
  'select:not([disabled])',
  'textarea:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
].join(',')

function focusableIn(root: HTMLElement): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE)).filter(
    // Declared-hidden only. The obvious test here is `offsetParent !== null`,
    // and it is wrong twice over: it is null for a fixed-position element in
    // every browser — which both of these dialogs are — and it is null for
    // everything in jsdom, which has no layout, so the trap would have been
    // untestable as well as broken.
    (element) => !element.closest('[hidden],[aria-hidden="true"]'),
  )
}

export function useDialog<T extends HTMLElement>({
  open,
  onClose,
  initialFocus,
}: {
  open: boolean
  onClose: () => void
  /** Where the focus should land, when it is not simply the first control —
   *  the palette wants its search box, not its first row. */
  initialFocus?: RefObject<HTMLElement | null>
}): RefObject<T | null> {
  const ref = useRef<T>(null)
  const restoreTo = useRef<HTMLElement | null>(null)
  // Read through a ref: a caller's inline `() => setOpen(false)` is a new
  // function every render, and with it in the effect's dependencies every
  // keystroke in the dialog re-ran the effect and threw the focus back to
  // the first control — typing "new@example.com" left "n".
  const close = useRef(onClose)
  close.current = onClose

  useEffect(() => {
    if (!open) return
    const dialog = ref.current
    if (!dialog) return

    // Remembered before the focus is moved, and restored on the way out: a
    // palette that swallows the focus leaves a keyboard at the top of the
    // document, several Tabs from wherever it was working.
    restoreTo.current = document.activeElement as HTMLElement | null

    const first = initialFocus?.current ?? focusableIn(dialog)[0] ?? dialog
    first.focus()

    const onKey = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault()
        close.current()
        return
      }
      if (event.key !== 'Tab') return

      const stops = focusableIn(dialog)
      if (stops.length === 0) {
        event.preventDefault()
        return
      }
      const edge = event.shiftKey ? stops[0]! : stops[stops.length - 1]!
      const wrapTo = event.shiftKey ? stops[stops.length - 1]! : stops[0]!
      // Either the focus is on the edge it is about to leave from, or it has
      // already escaped — a click on the backdrop, a control that unmounted
      // under it — and either way the next Tab belongs back inside.
      if (document.activeElement === edge || !dialog.contains(document.activeElement)) {
        event.preventDefault()
        wrapTo.focus()
      }
    }

    // Captured at the document, not the dialog: Escape has to work when the
    // focus has ended up on the body, which is exactly the case a dialog that
    // never moved its focus leaves behind.
    document.addEventListener('keydown', onKey, true)
    return () => {
      document.removeEventListener('keydown', onKey, true)
      const previous = restoreTo.current
      restoreTo.current = null
      // Only if it is still on the page. A row that closed the dialog by
      // navigating away is gone, and focusing a detached node silently sends
      // the focus to the body instead.
      if (previous?.isConnected) previous.focus()
    }
  }, [open, initialFocus])

  return ref
}
