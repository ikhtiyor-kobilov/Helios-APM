import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { KeyboardEvent, ReactNode } from 'react'

import './Select.css'

/*
 * A dropdown the console actually owns.
 *
 * `<select>` is styled everywhere in styles/global.css, but the popup it opens
 * is drawn by the platform, not by the page: on Linux and Windows Chrome that
 * is a white sheet in the middle of a dark console, in the desktop's UI font,
 * and no stylesheet can reach it. It also cannot carry a second line, so an
 * environment cannot say how many services are in it and a metric cannot say
 * what it is aggregated over.
 *
 * So this renders its own list. It is the pattern from the ARIA combobox
 * guidance rather than a div with a click handler: a real button with
 * aria-expanded, a listbox whose active option is named by aria-activedescendant
 * rather than focused, arrow and type-ahead navigation, and Escape restoring
 * what was there before. Screen readers announce it as the control it looks
 * like, which a `<div onClick>` never does.
 *
 * Where a control is a plain list of short strings, a native `<select>` is
 * still the right answer and is still used — it is one element, it is
 * keyboard-complete for free, and on a phone it opens the platform's own
 * picker. This is for the ones an operator looks at during an incident.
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
  value: string
  options: SelectOption[]
  onChange: (value: string) => void
  disabled?: boolean
  /** Shown when `value` matches no option — a filter whose target has gone. */
  empty?: string
  className?: string
  /** Widens the popup past the trigger, for long metric names. */
  wide?: boolean
}

/** How long consecutive keystrokes are treated as one type-ahead word. */
const TYPEAHEAD_MS = 700

export function Select({
  label,
  value,
  options,
  onChange,
  disabled = false,
  empty = '—',
  className = '',
  wide = false,
}: SelectProps) {
  const [open, setOpen] = useState(false)
  const [active, setActive] = useState(0)
  const rootRef = useRef<HTMLDivElement>(null)
  const listRef = useRef<HTMLDivElement>(null)
  const typed = useRef({ text: '', at: 0 })
  const baseID = useId()
  const listID = `${baseID}-list`

  const selectedIndex = options.findIndex((option) => option.value === value)
  const selected = selectedIndex >= 0 ? options[selectedIndex] : undefined

  const firstEnabled = useMemo(() => options.findIndex((o) => !o.disabled), [options])

  const openAt = useCallback(() => {
    if (disabled) return
    // Opening lands on the current value so the first arrow press is a step
    // from where the operator already is, not from the top of a list they did
    // not choose.
    setActive(selectedIndex >= 0 && !options[selectedIndex].disabled ? selectedIndex : Math.max(firstEnabled, 0))
    setOpen(true)
  }, [disabled, firstEnabled, options, selectedIndex])

  const commit = useCallback(
    (index: number) => {
      const option = options[index]
      if (!option || option.disabled) return
      setOpen(false)
      // Fired even when the value is unchanged: a caller may treat re-picking
      // the current option as "apply again", and swallowing it here would make
      // that impossible to build on top.
      onChange(option.value)
    },
    [onChange, options],
  )

  /** The next selectable index in `step` direction, or `from` if there is none. */
  const step = useCallback(
    (from: number, direction: 1 | -1) => {
      for (let i = from + direction; i >= 0 && i < options.length; i += direction) {
        if (!options[i].disabled) return i
      }
      return from
    },
    [options],
  )

  // A click outside closes it. Registered only while open, so a page with
  // twenty of these does not carry twenty idle document listeners.
  useEffect(() => {
    if (!open) return
    const onPointerDown = (event: PointerEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false)
    }
    // `true` so it fires before a click handler inside the page can navigate
    // away with the popup still mounted.
    document.addEventListener('pointerdown', onPointerDown, true)
    return () => document.removeEventListener('pointerdown', onPointerDown, true)
  }, [open])

  // Keep the active option in view. useLayoutEffect rather than useEffect: an
  // option scrolled into place after the paint is a visible jump.
  useLayoutEffect(() => {
    if (!open) return
    const row = listRef.current?.querySelector<HTMLElement>('[data-active="true"]')
    // Guarded rather than called: jsdom has no layout and therefore no
    // scrollIntoView, and a popup that throws in the test environment is a
    // popup nobody can write a test for.
    row?.scrollIntoView?.({ block: 'nearest' })
  }, [open, active])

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
        setOpen(false)
        return
      case 'Tab':
        // Not preventDefault: Tab should move on, and leaving a popup open
        // behind a focus that has left it is how a menu ends up orphaned.
        setOpen(false)
        return
      case 'ArrowDown':
        event.preventDefault()
        setActive((i) => step(i, 1))
        return
      case 'ArrowUp':
        event.preventDefault()
        setActive((i) => step(i, -1))
        return
      case 'Home':
        event.preventDefault()
        setActive(firstEnabled >= 0 ? firstEnabled : 0)
        return
      case 'End': {
        event.preventDefault()
        setActive(step(options.length, -1))
        return
      }
      case 'Enter':
      case ' ':
        event.preventDefault()
        commit(active)
        return
      default:
        break
    }

    // Type-ahead. Single printable characters only: anything else is a chord
    // the page or the browser owns.
    if (event.key.length !== 1 || event.metaKey || event.ctrlKey || event.altKey) return
    const now = Date.now()
    const text = (now - typed.current.at < TYPEAHEAD_MS ? typed.current.text : '') + event.key.toLowerCase()
    typed.current = { text, at: now }
    const match = options.findIndex((o) => !o.disabled && o.label.toLowerCase().startsWith(text))
    if (match >= 0) {
      event.preventDefault()
      setActive(match)
    }
  }

  return (
    <div ref={rootRef} className={`sel ${wide ? 'sel-wide' : ''} ${className}`}>
      <button
        type="button"
        role="combobox"
        className="sel-trigger"
        aria-label={label}
        aria-expanded={open}
        aria-haspopup="listbox"
        aria-controls={open ? listID : undefined}
        aria-activedescendant={open && options[active] ? `${baseID}-o${active}` : undefined}
        disabled={disabled}
        onClick={() => (open ? setOpen(false) : openAt())}
        onKeyDown={onKeyDown}
      >
        <span className="sel-value">{selected ? selected.label : empty}</span>
        <svg className="sel-caret" viewBox="0 0 12 12" aria-hidden="true">
          <path d="M2.5 4.5L6 8l3.5-3.5" fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" />
        </svg>
      </button>

      {open && (
        <div ref={listRef} id={listID} role="listbox" aria-label={label} className="sel-list">
          {options.map((option, index) => (
            <div
              key={option.value}
              id={`${baseID}-o${index}`}
              role="option"
              aria-selected={option.value === value}
              aria-disabled={option.disabled || undefined}
              data-active={index === active}
              className="sel-option"
              // onMouseDown rather than onClick: the trigger keeps focus, so
              // the popup is never closed by a blur before the pick lands.
              onMouseDown={(event) => {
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
        </div>
      )}
    </div>
  )
}
