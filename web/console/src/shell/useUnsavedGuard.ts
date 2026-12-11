import { useEffect, useRef } from 'react'
import { useNavigate } from 'react-router'

import { useT } from '../i18n/I18nProvider'
import { useConfirm } from '../ui/Confirm'

/*
 * Half a written alert rule is lost to one click on the sidebar. Each form
 * here keeps its draft in its own state and none of them knew whether it had
 * been touched, so the guard is one listener on the document instead of a
 * flag threaded through twenty forms: a `<form data-guard>` becomes unsaved on
 * its first input event and saved again on submit or reset.
 *
 * It asks twice: before the tab closes or reloads (the browser's own prompt,
 * the only one allowed there) and before a link takes the page somewhere
 * else (the console's own dialog). A link that stays on the same path — a tab,
 * a filter — leaves the form mounted, so it is let through.
 *
 * shortcut: back/forward, the command palette and navigate() calls are not
 * caught — BrowserRouter has no blocker; move to a data router if they matter.
 * shortcut: submit counts as saved even when the save then fails, and a
 * Cancel button that clears a draft by hand leaves it "unsaved" until it
 * unmounts.
 */

const unsaved = new Set<HTMLFormElement>()

export function hasUnsaved(): boolean {
  // A form that unmounted took its draft with it: nothing left to protect.
  for (const form of unsaved) if (!form.isConnected) unsaved.delete(form)
  return unsaved.size > 0
}

export function useUnsavedGuard() {
  const t = useT()
  const confirm = useConfirm()
  const navigate = useNavigate()
  // Listeners are added once; these always reach the latest render's values.
  const latest = useRef({ t, confirm, navigate })
  latest.current = { t, confirm, navigate }

  useEffect(() => {
    const touched = (event: Event) => {
      const form = (event.target as Element | null)?.closest?.('form[data-guard]')
      if (form instanceof HTMLFormElement) unsaved.add(form)
    }
    const settled = (event: Event) => {
      if (event.target instanceof HTMLFormElement) unsaved.delete(event.target)
    }
    const leaving = (event: BeforeUnloadEvent) => {
      if (hasUnsaved()) event.preventDefault()
    }
    const clicked = (event: MouseEvent) => {
      if (event.defaultPrevented || event.button !== 0) return
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return // a new tab keeps this one
      const link = (event.target as Element | null)?.closest?.('a[href]')
      if (!(link instanceof HTMLAnchorElement)) return
      if ((link.target && link.target !== '_self') || link.hasAttribute('download')) return
      const url = new URL(link.href, window.location.href)
      // Another site unloads this one, and beforeunload asks for that.
      if (url.origin !== window.location.origin) return
      if (url.pathname === window.location.pathname) return
      if (!hasUnsaved()) return

      // Capture phase on the document runs before React's root listener, so
      // stopping here keeps the router's Link from navigating.
      event.preventDefault()
      event.stopPropagation()
      const { t, confirm, navigate } = latest.current
      void confirm({
        title: t('unsaved.title'),
        body: t('unsaved.body'),
        confirmLabel: t('unsaved.leave'),
        cancelLabel: t('unsaved.stay'),
        tone: 'danger',
      }).then((leave) => {
        if (!leave) return
        unsaved.clear()
        navigate(url.pathname + url.search + url.hash)
      })
    }

    document.addEventListener('input', touched, true)
    document.addEventListener('submit', settled, true)
    document.addEventListener('reset', settled, true)
    document.addEventListener('click', clicked, true)
    window.addEventListener('beforeunload', leaving)
    return () => {
      document.removeEventListener('input', touched, true)
      document.removeEventListener('submit', settled, true)
      document.removeEventListener('reset', settled, true)
      document.removeEventListener('click', clicked, true)
      window.removeEventListener('beforeunload', leaving)
    }
  }, [])
}
