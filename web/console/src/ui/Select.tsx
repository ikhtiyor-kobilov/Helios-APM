import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import { createPortal } from 'react-dom'
import type { CSSProperties, KeyboardEvent, ReactNode } from 'react'

import { useT } from '../i18n/I18nProvider'
import './Select.css'

/*
 * A dropdown the console actually owns.
 *
 * A `<select>` can be styled down to its border, but the popup it opens is
 * drawn by the platform, not by the page: on Linux and Windows Chrome that is
 * a white sheet in the middle of a dark console, in the desktop's UI font, and
 * no stylesheet can reach it. It also cannot carry a second line, so an
 * environment cannot say how many services are in it and an alert kind cannot
 * say what it means.
 *
 * So this renders its own list. It is the pattern from the ARIA combobox
 * guidance rather than a div with a click handler: a real button with
 * aria-expanded, a listbox whose active option is named by aria-activedescendant
 * rather than focused, arrow and type-ahead navigation, and Escape restoring
 * what was there before. Screen readers announce it as the control it looks
 * like, which a `<div onClick>` never does.
 *
 * The popup is rendered into the body rather than next to the trigger, and
 * positioned from the trigger's rect. A popup that is a child of its control
 * is clipped by any ancestor that scrolls, and the console has several: the
 * topbar's control row scrolls sideways on a narrow screen, which — because
 * overflow that is not `visible` on one axis makes the other axis clip too —
 * cut the list down to the height of that row and left its options
 * unclickable.
 *
 * It is now the only dropdown in the console. That was not the plan — a native
 * `<select>` is one element, keyboard-complete for free, and on a phone it
 * opens the platform's own picker, so the short plain lists were left on it.
 * But the popup is drawn by the desktop wherever it appears, and thirty-three
 * of them across fifteen routes meant that every filter row an operator
 * touched opened the same white sheet the top bar had already been fixed for.
 * One control, drawn once. `styles/controls.test.ts` keeps it that way.
 */

export interface SelectOption {
  value: string
  label: string
  /** A second line: what the option means, or how much is behind it. */
  hint?: ReactNode
  disabled?: boolean
}

export interface SelectProps {
  /** The accessible name. Rendered by the caller if it wants a visible one. */
  label: string
  /** The id of a visible label to point at instead of repeating `label` in an
   *  aria-label. A caller that already prints the name beside the control
   *  should pass this: a screen reader reading the visible text and then a
   *  button whose name is the same words says it twice for one control.
   *  `label` is still required — it names the popup, which has no visible
   *  label of its own. */
  labelledBy?: string
  value: string
  options: SelectOption[]
  onChange: (value: string) => void
  disabled?: boolean
  /** Shown when `value` matches no option — a filter whose target has gone. */
  empty?: string
  className?: string
  /** Widens the popup past the trigger, for long metric names. */
  wide?: boolean
  /** Whether the popup carries a filter box. Left alone it appears once the
   *  list is long enough to need one; pass it to settle the question either
   *  way for a list whose length the caller knows better. */
  searchable?: boolean
}

/*
 * Where a list stops being readable.
 *
 * Type-ahead alone matches from the first letter, which is the wrong end of
 * the names this console actually holds: a fleet is `checkout-api`,
 * `checkout-worker`, `checkout-web`, and the part that tells them apart is at
 * the end. Twelve is about one screenful of options — below it the eye finds
 * the row faster than the hand finds the box.
 */
const FILTER_THRESHOLD = 12

/** How long consecutive keystrokes are treated as one type-ahead word. */
const TYPEAHEAD_MS = 700

/** The gap between the trigger and its popup, and the margin kept off the
 *  window's edges so a list never sits flush against them. */
const GAP = 4
const EDGE = 8

/** Tall enough to show a real list, short enough not to fill a laptop screen. */
const MAX_HEIGHT = 320

/** Below this there is not enough room to be worth opening downwards. */
const MIN_HEIGHT = 140

/** Where the popup is drawn. Fixed coordinates, because it is rendered into
 *  the body rather than next to the trigger. */
interface Anchor {
  left: number
  minWidth: number
  top?: number
  bottom?: number
  maxHeight: number
}

function anchorTo(trigger: DOMRect, wide: boolean): Anchor {
  const below = window.innerHeight - trigger.bottom - GAP - EDGE
  const above = trigger.top - GAP - EDGE
  // Flip only when below is genuinely too short and above is better: a list
  // that jumps sides on a few pixels of scroll is worse than a short one.
  const flip = below < MIN_HEIGHT && above > below

  // The popup is at least as wide as the trigger, and wider than it for the
  // callers whose labels do not fit in one.
  const minWidth = wide ? Math.max(trigger.width, 260) : trigger.width
  const left = Math.max(EDGE, Math.min(trigger.left, window.innerWidth - minWidth - EDGE))

  return {
    left,
    minWidth,
    ...(flip ? { bottom: window.innerHeight - trigger.top + GAP } : { top: trigger.bottom + GAP }),
    maxHeight: Math.min(MAX_HEIGHT, Math.max(flip ? above : below, MIN_HEIGHT)),
  }
}

export function Select({
  label,
  labelledBy,
  value,
  options,
  onChange,
  disabled = false,
  empty = '—',
  className = '',
  wide = false,
  searchable,
}: SelectProps) {
  const t = useT()
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(0)
  const [query, setQuery] = useState('')
  const [anchor, setAnchor] = useState<Anchor | null>(null)
  const rootRef = useRef<HTMLDivElement>(null)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const searchRef = useRef<HTMLInputElement>(null)
  const typed = useRef({ text: '', at: 0 })
  const baseID = useId()
  const listID = `${baseID}-list`

  const filtering = searchable ?? options.length >= FILTER_THRESHOLD

  /* What the popup is showing. Every index below — the active row, the tick,
     what Enter commits — is an index into this and never into `options`: a
     filter that hid three rows without moving the cursor would leave Enter
     committing whatever now sits at the old position, which is a different
     service. */
  const shown = useMemo(() => {
    const needle = query.trim().toLowerCase()
    if (!filtering || !needle) return options
    return options.filter((option) => option.label.toLowerCase().includes(needle))
  }, [filtering, options, query])

  // The trigger reads from the whole list, not from what survived the filter:
  // the selected value is what the control says it is whether or not the
  // filter currently admits it.
  const selected = options.find((option) => option.value === value)
  const selectedIndex = shown.findIndex((option) => option.value === value)

  const firstEnabled = useMemo(() => shown.findIndex((o) => !o.disabled), [shown])

  // The active row is derived rather than trusted, because `options` can be
  // replaced while the popup is open: the environment list is refreshed on a
  // timer, and an index left pointing past the end of a shorter list makes
  // aria-activedescendant a dangling reference and Enter commit nothing.
  const activeIndex = active < shown.length ? active : Math.max(firstEnabled, 0)

  const openAt = useCallback(() => {
    if (disabled) return
    // Opening lands on the current value so the first arrow press is a step
    // from where the operator already is, not from the top of a list they did
    // not choose.
    setActive(selectedIndex >= 0 && !shown[selectedIndex].disabled ? selectedIndex : Math.max(firstEnabled, 0))
    setOpen(true)
  }, [disabled, firstEnabled, shown, selectedIndex])

  const commit = useCallback(
    (index: number) => {
      const option = shown[index]
      if (!option || option.disabled) return
      setOpen(false)
      // Fired even when the value is unchanged: a caller may treat re-picking
      // the current option as "apply again", and swallowing it here would make
      // that impossible to build on top.
      onChange(option.value)
    },
    [onChange, shown],
  )

  /** The next selectable index in `step` direction, or `from` if there is none. */
  const step = useCallback(
    (from: number, direction: 1 | -1) => {
      for (let i = from + direction; i >= 0 && i < shown.length; i += direction) {
        if (!shown[i].disabled) return i
      }
      return from
    },
    [shown],
  )

  // A click outside closes it. Registered only while open, so a page with
  // twenty of these does not carry twenty idle document listeners.
  useEffect(() => {
    if (!open) return
    const onPointerDown = (event: PointerEvent) => {
      const target = event.target as Node
      // The list is a child of the body, not of the root, so "inside" is the
      // two of them together.
      if (rootRef.current?.contains(target) || listRef.current?.contains(target)) return
      setOpen(false)
    }
    // A window that lost focus comes back to a popup nobody opened this hour,
    // sitting over the page it was covering. On a wall display nobody ever
    // comes back to close it.
    const close = () => setOpen(false)
    // `true` so it fires before a click handler inside the page can navigate
    // away with the popup still mounted.
    document.addEventListener('pointerdown', onPointerDown, true)
    window.addEventListener('blur', close)
    return () => {
      document.removeEventListener('pointerdown', onPointerDown, true)
      window.removeEventListener('blur', close)
    }
  }, [open])

  // A popup reopened on last week's filter is a popup that opens empty for no
  // reason anybody can see.
  useEffect(() => {
    if (!open) setQuery('')
  }, [open])

  // The filter box is where the typing has to land, so it takes the focus the
  // moment the popup exists. Guarded on `anchor`, because until the trigger
  // has been measured the popup is not rendered and there is nothing to focus.
  useLayoutEffect(() => {
    if (open && filtering && anchor) searchRef.current?.focus()
  }, [open, filtering, anchor])

  // A narrowed list is read from the top. The active row is an index, and
  // leaving it where it was points it at a row the filter has moved.
  useEffect(() => {
    setActive(Math.max(firstEnabled, 0))
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [query])

  // The popup is measured from the trigger, so it has to be re-measured
  // whenever the trigger moves: any ancestor scrolling, or the window
  // resizing. `true` catches scrolls in containers that do not bubble.
  useLayoutEffect(() => {
    if (!open) {
      setAnchor(null)
      return
    }
    const place = () => {
      const rect = triggerRef.current?.getBoundingClientRect()
      if (rect) setAnchor(anchorTo(rect, wide))
    }
    place()
    window.addEventListener('scroll', place, true)
    window.addEventListener('resize', place)
    return () => {
      window.removeEventListener('scroll', place, true)
      window.removeEventListener('resize', place)
    }
  }, [open, wide])

  // Keep the active option in view. useLayoutEffect rather than useEffect: an
  // option scrolled into place after the paint is a visible jump.
  useLayoutEffect(() => {
    if (!open) return
    const row = listRef.current?.querySelector<HTMLElement>('[data-active="true"]')
    // Guarded rather than called: jsdom has no layout and therefore no
    // scrollIntoView, and a popup that throws in the test environment is a
    // popup nobody can write a test for.
    row?.scrollIntoView?.({ block: 'nearest' })
  }, [open, activeIndex])

  function onKeyDown(event: KeyboardEvent) {
    if (disabled) return

    if (!open) {
      if (event.key === 'ArrowDown' || event.key === 'ArrowUp' || event.key === 'Enter' || event.key === ' ') {
        event.preventDefault()
        openAt()
      }
      return
    }

    switch (event.key) {
      case 'Escape':
        event.preventDefault()
        // Two things to come back from, innermost first: what has been typed,
        // and then the popup itself.
        if (filtering && query) setQuery('')
        else setOpen(false)
        return
      case 'Tab':
        // Not preventDefault: Tab should move on, and leaving a popup open
        // behind a focus that has left it is how a menu ends up orphaned.
        setOpen(false)
        return
      case 'ArrowDown':
        event.preventDefault()
        setActive(step(activeIndex, 1))
        return
      case 'ArrowUp':
        event.preventDefault()
        setActive(step(activeIndex, -1))
        return
      case 'Home':
        // Left to the caret when there is a filter box: Home in a text field
        // is how somebody gets back to the start of what they typed.
        if (filtering) break
        event.preventDefault()
        setActive(firstEnabled >= 0 ? firstEnabled : 0)
        return
      case 'End': {
        if (filtering) break
        event.preventDefault()
        setActive(step(shown.length, -1))
        return
      }
      case ' ':
        // A space is a character in a filter and a commit everywhere else.
        if (filtering) break
        event.preventDefault()
        commit(activeIndex)
        return
      case 'Enter':
        event.preventDefault()
        commit(activeIndex)
        return
      default:
        break
    }

    // Past here is type-ahead, which a filter box replaces outright: the keys
    // it would swallow are the ones being typed into the box.
    if (filtering) return

    // Type-ahead. Single printable characters only: anything else is a chord
    // the page or the browser owns.
    if (event.key.length !== 1 || event.metaKey || event.ctrlKey || event.altKey) return
    const now = Date.now()
    const text = (now - typed.current.at < TYPEAHEAD_MS ? typed.current.text : '') + event.key.toLowerCase()
    typed.current = { text, at: now }
    const match = shown.findIndex((o) => !o.disabled && o.label.toLowerCase().startsWith(text))
    if (match >= 0) {
      event.preventDefault()
      setActive(match)
    }
  }

  return (
    <div ref={rootRef} className={`sel ${className}`}>
      <button
        type="button"
        role="combobox"
        className="sel-trigger"
        aria-label={labelledBy ? undefined : label}
        aria-labelledby={labelledBy}
        aria-expanded={open}
        aria-haspopup="listbox"
        aria-controls={open ? listID : undefined}
        /* Named on whatever has the focus. With a filter box open that is the
           box, and a reader following the trigger would be reading a control
           it has already left. */
        aria-activedescendant={
          open && !filtering && shown[activeIndex] ? `${baseID}-o${activeIndex}` : undefined
        }
        ref={triggerRef}
        disabled={disabled}
        onClick={() => (open ? setOpen(false) : openAt())}
        onKeyDown={filtering && open ? undefined : onKeyDown}
      >
        <span className="sel-value">{selected ? selected.label : empty}</span>
        <svg className="sel-caret" viewBox="0 0 12 12" aria-hidden="true">
          <path d="M2.5 4.5L6 8l3.5-3.5" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" />
        </svg>
      </button>

      {open &&
        anchor !== null &&
        createPortal(
          <div
            ref={listRef}
            id={listID}
            role="listbox"
            aria-label={label}
            className="sel-list"
            style={
              {
                left: anchor.left,
                top: anchor.top,
                bottom: anchor.bottom,
                minWidth: anchor.minWidth,
                maxHeight: anchor.maxHeight,
              } as CSSProperties
            }
          >
          {filtering && (
            <input
              ref={searchRef}
              type="search"
              className="sel-search"
              value={query}
              aria-label={t('select.filter')}
              placeholder={t('select.filter.placeholder')}
              aria-controls={listID}
              aria-activedescendant={shown[activeIndex] ? `${baseID}-o${activeIndex}` : undefined}
              onChange={(event) => setQuery(event.target.value)}
              onKeyDown={onKeyDown}
            />
          )}

          {shown.length === 0 && <p className="sel-empty">{t('select.empty')}</p>}

          {shown.map((option, index) => (
            <div
              key={option.value}
              id={`${baseID}-o${index}`}
              role="option"
              aria-selected={option.value === value}
              aria-disabled={option.disabled || undefined}
              data-active={index === activeIndex}
              className="sel-option"
              // onPointerDown rather than onClick: the trigger keeps focus, so
              // the popup is never closed by a blur before the pick lands. And
              // a pointer rather than a mouse, because a tap or a pen is a
              // pointer event — the mouse events a browser synthesises after
              // one are late, and on some of them never arrive.
              onPointerDown={(event) => {
                event.preventDefault()
                commit(index)
              }}
              onMouseEnter={() => !option.disabled && setActive(index)}
            >
              <span className="sel-option-label">{option.label}</span>
              {option.hint !== undefined && <span className="sel-option-hint">{option.hint}</span>}
              {option.value === value && (
                <svg className="sel-tick" viewBox="0 0 12 12" aria-hidden="true">
                  <path d="M2.5 6.3 5 8.8l4.5-5.4" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
                </svg>
              )}
            </div>
          ))}
          </div>,
          document.body,
        )}
    </div>
  )
}
