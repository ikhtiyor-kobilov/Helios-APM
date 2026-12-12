import { useEffect, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { useT } from '../i18n/I18nProvider'
import { useDialog } from '../ui/useDialog'
import { GO_TARGETS, OPEN_KEYS_EVENT, chordTarget, isTyping, nextRowIndex } from './shortcuts'
import './shortcuts.css'

/*
 * The console's keyboard: `?` for the list of keys, `g` then a letter for a
 * page, `j`/`k` down and up the rows of the table in front of you, Enter to
 * open one. The keys other components own (Ctrl-K, `/`, `[`) stay theirs;
 * the sheet only lists them, so there is one place to learn all of them.
 */

/** The rows j/k walk: those of the tables that can be acted on, and not under
 *  an inert layer — with a window open over the page, its rows. */
function actionableRows(): HTMLElement[] {
  return [...document.querySelectorAll<HTMLElement>('table tbody tr.clickable')].filter(
    (row) => row.closest('[inert]') === null && row.offsetParent !== null,
  )
}

/** A link row's stop is its link; a row with its own click is the row. */
function focusRow(row: HTMLElement) {
  const target = row.querySelector<HTMLElement>('a.row-link') ?? row
  target.focus()
  target.scrollIntoView?.({ block: 'nearest' })
}

export function Shortcuts() {
  const t = useT()
  const navigate = useNavigate()
  const { search } = useLocation()
  const [open, setOpen] = useState(false)
  const pendingG = useRef<number | null>(null)
  // Read inside the listener, which is attached once.
  const searchRef = useRef(search)
  searchRef.current = search

  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return
      if (isTyping(event.target)) return

      if (event.key === '?') {
        event.preventDefault()
        setOpen((was) => !was)
        return
      }

      const target = chordTarget(pendingG.current, event.key, Date.now())
      pendingG.current = null
      if (target) {
        event.preventDefault()
        // The window and the environment travel, as they do from the rail.
        navigate({ pathname: target.path, search: searchRef.current })
        return
      }
      if (event.key === 'g') {
        pendingG.current = Date.now()
        return
      }

      if (event.key === 'j' || event.key === 'k') {
        const rows = actionableRows()
        const current = rows.findIndex((row) => row.contains(document.activeElement))
        const next = nextRowIndex(rows.length, current, event.key === 'j' ? 1 : -1)
        if (next < 0) return
        event.preventDefault()
        focusRow(rows[next]!)
      }
    }
    const onOpen = () => setOpen(true)
    window.addEventListener('keydown', onKey)
    window.addEventListener(OPEN_KEYS_EVENT, onOpen)
    return () => {
      window.removeEventListener('keydown', onKey)
      window.removeEventListener(OPEN_KEYS_EVENT, onOpen)
    }
  }, [navigate])

  const close = () => setOpen(false)
  const ref = useDialog<HTMLDivElement>({ open, onClose: close })

  if (!open) return null

  return (
    <div className="keys-backdrop" onMouseDown={close}>
      <div
        ref={ref}
        className="keys-sheet"
        role="dialog"
        aria-modal="true"
        aria-labelledby="keys-title"
        onMouseDown={(event) => event.stopPropagation()}
      >
        <header className="keys-head">
          <h2 id="keys-title">{t('keys.title')}</h2>
          <button type="button" className="button" onClick={close}>
            {t('keys.close.button')}
          </button>
        </header>
        <ShortcutList />
      </div>
    </div>
  )
}

/** Every key, grouped: the sheet's body, and the account page's list. */
export function ShortcutList() {
  const t = useT()
  const general: [string[], string][] = [
    [['Ctrl', 'K'], t('keys.palette')],
    [['?'], t('keys.sheet')],
    [['/'], t('keys.filter')],
    [['['], t('keys.rail')],
    [['Esc'], t('keys.close')],
  ]
  const lists: [string[], string][] = [
    [['j'], t('keys.down')],
    [['k'], t('keys.up')],
    [['Enter'], t('keys.open')],
  ]
  return (
    <div className="keys-groups">
      <KeyGroup title={t('keys.group.general')} rows={general} />
      <KeyGroup title={t('keys.group.go')} rows={GO_TARGETS.map((target) => [['g', target.key], t(target.label)] as [string[], string])} />
      <KeyGroup title={t('keys.group.lists')} rows={lists} />
    </div>
  )
}

function KeyGroup({ title, rows }: { title: string; rows: [string[], string][] }) {
  return (
    <section className="keys-group">
      <h3>{title}</h3>
      <dl>
        {rows.map(([keys, what]) => (
          <div key={keys.join('+')} className="keys-row">
            <dt>
              {keys.map((key, index) => (
                <kbd key={index}>{key}</kbd>
              ))}
            </dt>
            <dd>{what}</dd>
          </div>
        ))}
      </dl>
    </section>
  )
}
